package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

const leviReleasesURL = "https://api.github.com/repos/LiteLDev/LeviLamina/releases"
const leviVersionsURL = "https://raw.githubusercontent.com/LiteLDev/LeviLamina/main/docs/main/contents/versions.md"
const leviMaxPages = 10

var leviTagVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)$`)
var leviExactBedrockVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)

type leviRelease struct {
	TagName     string `json:"tag_name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

type leviVersionRow struct {
	selector string
	server   string
	client   string
}

// levilamina treats release tags and the project's supported-version table as
// separate evidence. A tag without a precise table match has no inferred pair.
func (f *Fetcher) levilamina(ctx context.Context) (catalog.Bundle, error) {
	c := base("levilamina")
	c.Coverage = "published_releases"
	c.Compatibility.Status = "partial"
	sources := make([]catalog.Source, 0, leviMaxPages+1)
	seen := make(map[string]bool)
	var releases []leviRelease
	completed := false
	for page := 1; page <= leviMaxPages; page++ {
		address := fmt.Sprintf("%s?per_page=100&page=%d", leviReleasesURL, page)
		source, err := f.get(ctx, address, "application/json")
		if err != nil {
			return catalog.Bundle{}, err
		}
		sources = append(sources, source)
		var batch []leviRelease
		if err := json.Unmarshal(source.Body, &batch); err != nil || len(batch) > 100 {
			return catalog.Bundle{}, errors.New("invalid LeviLamina releases")
		}
		for _, release := range batch {
			if release.Draft {
				continue
			}
			if !validID(release.TagName) || seen[release.TagName] {
				return catalog.Bundle{}, errors.New("invalid or duplicate LeviLamina release tag")
			}
			wantURL := "https://github.com/LiteLDev/LeviLamina/releases/tag/" + url.PathEscape(release.TagName)
			if release.HTMLURL != wantURL {
				return catalog.Bundle{}, errors.New("invalid LeviLamina release URL")
			}
			if _, err := time.Parse(time.RFC3339Nano, release.PublishedAt); err != nil {
				return catalog.Bundle{}, errors.New("invalid LeviLamina release date")
			}
			seen[release.TagName] = true
			stable := !release.Prerelease && leviTagVersion.MatchString(release.TagName)
			c.LoaderVersions = append(c.LoaderVersions, catalog.LoaderVersion{
				ID: release.TagName, URL: release.HTMLURL, Stable: boolptr(stable), ReleasedAt: release.PublishedAt,
			})
			releases = append(releases, release)
		}
		if len(batch) < 100 {
			completed = true
			break
		}
	}
	if !completed || len(releases) == 0 {
		return catalog.Bundle{}, errors.New("incomplete or empty LeviLamina release directory")
	}
	source, err := f.get(ctx, leviVersionsURL, "text/plain")
	if err != nil {
		return catalog.Bundle{}, err
	}
	sources = append(sources, source)
	rows, err := parseLeviVersionRows(string(source.Body))
	if err != nil {
		return catalog.Bundle{}, err
	}
	gameSeen := make(map[string]bool)
	for _, release := range releases {
		version, exact := leviNumericTag(release.TagName)
		if !exact || release.Prerelease {
			continue
		}
		var match *leviVersionRow
		for i := range rows {
			if leviSelectorMatches(rows[i].selector, version) {
				if match != nil {
					return catalog.Bundle{}, errors.New("ambiguous LeviLamina supported-version rows")
				}
				match = &rows[i]
			}
		}
		if match == nil {
			continue
		}
		for _, entry := range []struct{ target, version string }{{"server", match.server}, {"client", match.client}} {
			if !leviExactBedrockVersion.MatchString(entry.version) {
				continue
			}
			if !gameSeen[entry.version] {
				c.GameVersions = append(c.GameVersions, catalog.GameVersion{ID: entry.version})
				gameSeen[entry.version] = true
			}
			c.Compatibility.Pairs = append(c.Compatibility.Pairs, catalog.Pair{
				GameVersion: entry.version, LoaderVersion: release.TagName,
				Target: entry.target, EvidenceURL: leviVersionsURL,
			})
		}
	}
	bundle := catalog.Bundle{Catalog: c, Sources: sources}
	if err := catalog.Validate(bundle); err != nil {
		return catalog.Bundle{}, fmt.Errorf("invalid LeviLamina catalog: %w", err)
	}
	return bundle, nil
}

func parseLeviVersionRows(body string) ([]leviVersionRow, error) {
	var rows []leviVersionRow
	inTable := false
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			if inTable && len(rows) > 0 {
				break
			}
			continue
		}
		parts := strings.Split(strings.Trim(line, "|"), "|")
		if len(parts) < 3 {
			continue
		}
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		if !inTable {
			if strings.EqualFold(parts[0], "LeviLamina") && strings.EqualFold(parts[1], "Server Version") && strings.EqualFold(parts[2], "Client Version") {
				inTable = true
			}
			continue
		}
		if strings.Trim(parts[0], "-: ") == "" {
			continue
		}
		if parts[0] == "" || parts[1] == "" || parts[2] == "" {
			return nil, errors.New("invalid LeviLamina supported-version row")
		}
		rows = append(rows, leviVersionRow{parts[0], parts[1], parts[2]})
	}
	if !inTable || len(rows) == 0 {
		return nil, errors.New("LeviLamina supported-version table missing")
	}
	return rows, nil
}

type leviVersion [3]int

func leviNumericTag(tag string) (leviVersion, bool) {
	match := leviTagVersion.FindStringSubmatch(tag)
	if match == nil {
		return leviVersion{}, false
	}
	var parsed leviVersion
	for i := range parsed {
		v, err := strconv.Atoi(match[i+1])
		if err != nil {
			return leviVersion{}, false
		}
		parsed[i] = v
	}
	return parsed, true
}

func leviSelectorMatches(selector string, version leviVersion) bool {
	selector = strings.ReplaceAll(strings.TrimSpace(selector), "\\", "")
	if strings.HasSuffix(selector, ".x") {
		parts := strings.Split(strings.TrimSuffix(selector, ".x"), ".")
		if len(parts) != 2 {
			return false
		}
		major, e1 := strconv.Atoi(parts[0])
		minor, e2 := strconv.Atoi(parts[1])
		return e1 == nil && e2 == nil && version[0] == major && version[1] == minor
	}
	if exact, ok := leviNumericTag(selector); ok {
		return exact == version
	}
	bounds := strings.Fields(selector)
	if len(bounds) != 2 {
		return false
	}
	for _, bound := range bounds {
		op := ""
		for _, candidate := range []string{">=", "<=", ">", "<"} {
			if strings.HasPrefix(bound, candidate) {
				op = candidate
				break
			}
		}
		if op == "" {
			return false
		}
		limit, ok := leviNumericTag(strings.TrimPrefix(bound, op))
		if !ok {
			return false
		}
		cmp := leviCompare(version, limit)
		if (op == ">=" && cmp < 0) || (op == "<=" && cmp > 0) || (op == ">" && cmp <= 0) || (op == "<" && cmp >= 0) {
			return false
		}
	}
	return true
}

func leviCompare(left, right leviVersion) int {
	for i := range left {
		if left[i] < right[i] {
			return -1
		}
		if left[i] > right[i] {
			return 1
		}
	}
	return 0
}
