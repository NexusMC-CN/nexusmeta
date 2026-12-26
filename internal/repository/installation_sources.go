package repository

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

var sourceHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var sourceSHA1Pattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

type installationSource struct {
	Kind         string    `json:"kind"`
	URL          string    `json:"url"`
	SHA256       string    `json:"sha256"`
	SHA1         string    `json:"sha1"`
	SHA1Verified bool      `json:"sha1_verified"`
	FetchedAt    time.Time `json:"fetched_at"`
}

// Older installation reports may not carry source links. When links are
// supplied, verify the source list and every explicit profile/installer index.
func validateInstallationSources(rawSources, rawProfiles, rawInstaller json.RawMessage) error {
	if len(rawSources) == 0 && len(rawProfiles) == 0 && len(rawInstaller) == 0 {
		return nil
	}
	var sources []installationSource
	if len(rawSources) > 0 && json.Unmarshal(rawSources, &sources) != nil {
		return errors.New("invalid installation sources")
	}
	if len(sources) > 8 {
		return errors.New("too many installation sources")
	}
	for _, source := range sources {
		if source.Kind == "" {
			continue
		} // Legacy reports did not assign source roles.
		switch source.Kind {
		case "version_catalog", "version_detail", "loader_pair_catalog", "loader_profile":
			if source.URL == "" || source.FetchedAt.IsZero() || !sourceHashPattern.MatchString(source.SHA256) {
				return errors.New("invalid remote installation source")
			}
		case "installer":
			if source.URL != "" || source.FetchedAt.IsZero() || !sourceHashPattern.MatchString(source.SHA256) {
				return errors.New("invalid installer source")
			}
		default:
			return errors.New("invalid installation source kind")
		}
		if source.SHA1 != "" && !sourceSHA1Pattern.MatchString(source.SHA1) || source.SHA1Verified && source.SHA1 == "" {
			return errors.New("invalid source SHA1")
		}
	}
	var profiles []struct {
		Kind        string `json:"kind"`
		SourceIndex *int   `json:"source_index"`
	}
	if len(rawProfiles) > 0 && json.Unmarshal(rawProfiles, &profiles) != nil {
		return errors.New("invalid installation profiles")
	}
	for _, profile := range profiles {
		if profile.SourceIndex == nil {
			continue
		}
		expected := "installer"
		switch profile.Kind {
		case "vanilla":
			expected = "version_detail"
		case "fabric_client", "fabric_server", "quilt_client", "quilt_server":
			expected = "loader_profile"
		case "forge_version", "neoforge_version":
		default:
			return errors.New("invalid linked profile kind")
		}
		if !validSourceIndex(*profile.SourceIndex, sources, expected) {
			return errors.New("invalid profile source index")
		}
	}
	if len(rawInstaller) == 0 || string(rawInstaller) == "null" {
		return nil
	}
	var installer struct {
		InputSHA256 string `json:"input_sha256"`
		SourceIndex *int   `json:"source_index"`
	}
	if json.Unmarshal(rawInstaller, &installer) != nil {
		return errors.New("invalid installer source")
	}
	if installer.SourceIndex != nil {
		if !validSourceIndex(*installer.SourceIndex, sources, "installer") || sources[*installer.SourceIndex].SHA256 != installer.InputSHA256 {
			return errors.New("installer source hash mismatch")
		}
	}
	return nil
}

func validSourceIndex(index int, sources []installationSource, expected string) bool {
	return index >= 0 && index < len(sources) && sources[index].Kind == expected
}
