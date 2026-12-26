package upstream

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

const endstoneReleasesURL = "https://api.github.com/repos/EndstoneMC/endstone/releases"
const endstoneSupportedURL = "https://next.endstone.dev/docs/server/versions"
const endstonePageSize = 100
const endstoneMaxPages = 16

var endstoneTables = regexp.MustCompile(`(?is)<table\b[^>]*>(.*?)</table>`)
var endstoneRows = regexp.MustCompile(`(?is)<tr\b[^>]*>(.*?)</tr>`)
var endstoneHeaders = regexp.MustCompile(`(?is)<th\b[^>]*>(.*?)</th>`)
var endstoneCells = regexp.MustCompile(`(?is)<td\b[^>]*>(.*?)</td>`)
var endstoneTags = regexp.MustCompile(`(?is)<[^>]+>`)
var endstoneVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(?:\.\d+)?$`)
var endstoneBDSNote = regexp.MustCompile(`(?i)\badded support for BDS version\s+(\d+\.\d+\.\d+(?:\.\d+)?)\b`)

type endstoneRelease struct {
	TagName     string `json:"tag_name"`
	HTMLURL     string `json:"html_url"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

type endstoneReleaseWithSource struct {
	endstoneRelease
	sourceURL string
}

func endstoneText(fragment string) string {
	return strings.Join(strings.Fields(html.UnescapeString(endstoneTags.ReplaceAllString(fragment, ""))), " ")
}

// The published table is evidence for specific release/BDS pairs, not a
// complete or current list of either product's versions.
func parseEndstoneSupportedVersions(body []byte) (map[string]string, error) {
	for _, table := range endstoneTables.FindAllStringSubmatch(string(body), -1) {
		rows := endstoneRows.FindAllStringSubmatch(table[1], -1)
		if len(rows) < 2 {
			continue
		}
		headings := endstoneHeaders.FindAllStringSubmatch(rows[0][1], -1)
		if len(headings) < 3 || endstoneText(headings[0][1]) != "Endstone" || endstoneText(headings[2][1]) != "BDS" {
			continue
		}
		pairs := make(map[string]string, len(rows)-1)
		for _, row := range rows[1:] {
			cells := endstoneCells.FindAllStringSubmatch(row[1], -1)
			if len(cells) < 3 {
				return nil, errors.New("invalid Endstone supported version row")
			}
			version := endstoneText(cells[0][1])
			bds := endstoneText(cells[2][1])
			if !endstoneVersion.MatchString(version) || !endstoneVersion.MatchString(bds) || pairs[version] != "" {
				return nil, errors.New("ambiguous Endstone supported version row")
			}
			pairs[version] = bds
		}
		if len(pairs) == 0 {
			return nil, errors.New("empty Endstone supported version table")
		}
		return pairs, nil
	}
	return nil, errors.New("Endstone supported version table missing")
}

func endstoneDeclaredBDS(note string) (string, error) {
	matches := endstoneBDSNote.FindAllStringSubmatch(note, -1)
	if len(matches) == 0 {
		return "", nil
	}
	version := matches[0][1]
	for _, match := range matches[1:] {
		if match[1] != version {
			return "", errors.New("conflicting Endstone release note BDS versions")
		}
	}
	return version, nil
}

func (f *Fetcher) endstone(ctx context.Context) (catalog.Bundle, error) {
	sources := make([]catalog.Source, 0, 3)
	releases := make([]endstoneReleaseWithSource, 0, endstonePageSize)
	for page := 1; page <= endstoneMaxPages; page++ {
		address := fmt.Sprintf("%s?per_page=%d&page=%d", endstoneReleasesURL, endstonePageSize, page)
		source, err := f.get(ctx, address, "application/json")
		if err != nil {
			return catalog.Bundle{}, fmt.Errorf("Endstone releases page %d: %w", page, err)
		}
		sources = append(sources, source)
		var entries []endstoneRelease
		if err := decodeJSON(source.Body, &entries); err != nil {
			return catalog.Bundle{}, err
		}
		if len(entries) == 0 && page == 1 || len(entries) > endstonePageSize {
			return catalog.Bundle{}, errors.New("invalid Endstone releases page")
		}
		for _, entry := range entries {
			releases = append(releases, endstoneReleaseWithSource{entry, address})
		}
		if len(entries) < endstonePageSize {
			break
		}
		if page == endstoneMaxPages {
			return catalog.Bundle{}, errors.New("Endstone releases exceed page limit")
		}
	}

	docSource, err := f.get(ctx, endstoneSupportedURL, "text/html")
	if err != nil {
		return catalog.Bundle{}, fmt.Errorf("Endstone supported versions: %w", err)
	}
	sources = append(sources, docSource)
	documented, err := parseEndstoneSupportedVersions(docSource.Body)
	if err != nil {
		return catalog.Bundle{}, err
	}

	c := base("endstone")
	c.Coverage = "published_releases"
	c.Compatibility.Status = "partial"
	seenLoaders := map[string]bool{}
	seenGames := map[string]bool{}
	for _, item := range releases {
		entry := item.endstoneRelease
		if entry.Draft {
			continue
		}
		if !validID(entry.TagName) || seenLoaders[entry.TagName] {
			return catalog.Bundle{}, errors.New("invalid or duplicate Endstone release tag")
		}
		seenLoaders[entry.TagName] = true
		u, parseErr := url.Parse(entry.HTMLURL)
		if parseErr != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "/EndstoneMC/endstone/releases/tag/"+entry.TagName {
			return catalog.Bundle{}, errors.New("invalid Endstone release URL")
		}
		if entry.PublishedAt != "" {
			if _, err := time.Parse(time.RFC3339Nano, entry.PublishedAt); err != nil {
				return catalog.Bundle{}, errors.New("invalid Endstone published time")
			}
		}
		c.LoaderVersions = append(c.LoaderVersions, catalog.LoaderVersion{ID: entry.TagName, URL: entry.HTMLURL, Stable: boolptr(!entry.Prerelease), ReleasedAt: entry.PublishedAt})
		docBDS := documented[strings.TrimPrefix(entry.TagName, "v")]
		noteBDS, err := endstoneDeclaredBDS(entry.Body)
		if err != nil {
			return catalog.Bundle{}, err
		}
		if docBDS != "" && noteBDS != "" && docBDS != noteBDS {
			return catalog.Bundle{}, errors.New("Endstone support sources disagree")
		}
		bds := docBDS
		evidence := endstoneSupportedURL
		if bds == "" {
			bds = noteBDS
			evidence = item.sourceURL
		}
		if bds == "" {
			continue
		}
		if !seenGames[bds] {
			seenGames[bds] = true
			c.GameVersions = append(c.GameVersions, catalog.GameVersion{ID: bds})
		}
		c.Compatibility.Pairs = append(c.Compatibility.Pairs, catalog.Pair{GameVersion: bds, LoaderVersion: entry.TagName, Target: "server", EvidenceURL: evidence})
	}
	if len(c.LoaderVersions) == 0 {
		return catalog.Bundle{}, errors.New("no Endstone published releases")
	}
	bundle := catalog.Bundle{Catalog: c, Sources: sources}
	if err := catalog.Validate(bundle); err != nil {
		return catalog.Bundle{}, fmt.Errorf("invalid Endstone directory: %w", err)
	}
	return bundle, nil
}
