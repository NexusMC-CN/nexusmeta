package upstream

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"nexusmc.local/nexusmeta/internal/catalog"
)

const bedrockServerURL = "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links"

var bedrockServerVersion = regexp.MustCompile(`^bedrock-server-([0-9]+(?:\.[0-9]+){2,3})\.zip$`)

var bedrockServerTypes = map[string]struct {
	channel   string
	platform  string
	directory string
}{
	"serverBedrockWindows":        {"release", "windows", "bin-win"},
	"serverBedrockLinux":          {"release", "linux", "bin-linux"},
	"serverBedrockPreviewWindows": {"preview", "windows", "bin-win-preview"},
	"serverBedrockPreviewLinux":   {"preview", "linux", "bin-linux-preview"},
}

func bedrockDownloadVersion(rawURL, directory string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host != "www.minecraft.net" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.EscapedPath() != u.Path {
		return "", errors.New("invalid Bedrock server download URL")
	}
	const prefix = "/bedrockdedicatedserver/"
	path := prefix + directory + "/"
	if !strings.HasPrefix(u.Path, path) {
		return "", errors.New("Bedrock server download platform mismatch")
	}
	match := bedrockServerVersion.FindStringSubmatch(strings.TrimPrefix(u.Path, path))
	if match == nil {
		return "", errors.New("Bedrock server download version missing")
	}
	return match[1], nil
}

// bedrockServer records only the current dedicated-server links exposed by
// Minecraft's download service. It does not claim a client or history catalog.
func (f *Fetcher) bedrockServer(ctx context.Context) (catalog.Bundle, error) {
	s, err := f.get(ctx, bedrockServerURL, "application/json")
	if err != nil {
		return catalog.Bundle{}, err
	}
	var response struct {
		Result struct {
			Links []struct {
				DownloadType string `json:"downloadType"`
				DownloadURL  string `json:"downloadUrl"`
			} `json:"links"`
		} `json:"result"`
	}
	if err := decodeJSON(s.Body, &response); err != nil {
		return catalog.Bundle{}, err
	}
	if len(response.Result.Links) == 0 || len(response.Result.Links) > 32 {
		return catalog.Bundle{}, errors.New("invalid Bedrock server links count")
	}
	byVersion := map[string][]catalog.GameDownload{}
	seen := map[string]bool{}
	for _, link := range response.Result.Links {
		kind, ok := bedrockServerTypes[link.DownloadType]
		if !ok {
			if strings.HasPrefix(link.DownloadType, "serverBedrock") {
				return catalog.Bundle{}, errors.New("unknown Bedrock server download type")
			}
			continue
		}
		if seen[link.DownloadType] {
			return catalog.Bundle{}, errors.New("duplicate Bedrock server download type")
		}
		seen[link.DownloadType] = true
		version, err := bedrockDownloadVersion(link.DownloadURL, kind.directory)
		if err != nil {
			return catalog.Bundle{}, err
		}
		byVersion[version] = append(byVersion[version], catalog.GameDownload{Channel: kind.channel, Platform: kind.platform, URL: link.DownloadURL})
	}
	if len(byVersion) == 0 {
		return catalog.Bundle{}, errors.New("Bedrock server links absent")
	}
	c := base("bedrock-server")
	c.Coverage = "current_only"
	versions := make([]string, 0, len(byVersion))
	for version := range byVersion {
		versions = append(versions, version)
	}
	sort.Strings(versions)
	for _, version := range versions {
		downloads := byVersion[version]
		sort.Slice(downloads, func(i, j int) bool {
			if downloads[i].Channel != downloads[j].Channel {
				return downloads[i].Channel < downloads[j].Channel
			}
			return downloads[i].Platform < downloads[j].Platform
		})
		c.GameVersions = append(c.GameVersions, catalog.GameVersion{ID: version, Downloads: downloads})
	}
	return catalog.Bundle{Catalog: c, Sources: []catalog.Source{s}}, nil
}
