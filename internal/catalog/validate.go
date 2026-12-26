package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid_catalog")

func validID(value string) bool {
	return value != "" && len(value) <= 256 && strings.TrimSpace(value) == value && value != "." && value != ".." && utf8.ValidString(value) && !strings.ContainsAny(value, "/\\") && !strings.ContainsFunc(value, unicode.IsControl)
}

func validURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && len(value) <= 4096 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && !strings.ContainsAny(value, "\r\n\x00")
}

func validHash(value string, length int) bool {
	if len(value) != length || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// Validate rejects ambiguous identities, dangling support claims and sources
// whose retained bytes do not match their advertised digest.
func Validate(b Bundle) error {
	c := b.Catalog
	if c.SchemaVersion != SchemaVersion {
		return ErrInvalid
	}
	bedrock := false
	switch c.Provider {
	case "minecraft", "fabric", "quilt", "forge", "neoforge":
		if c.GameID != GameID || c.Coverage != "" {
			return ErrInvalid
		}
	case "bedrock-server":
		bedrock = true
		if c.GameID != BedrockGameID || c.Coverage != "current_only" && c.Coverage != "observed_history" || len(c.GameVersions) == 0 || len(c.LoaderVersions) != 0 || c.Compatibility.Status != "unknown" {
			return ErrInvalid
		}
	case "endstone", "levilamina":
		bedrock = true
		if c.GameID != BedrockGameID || c.Coverage != "published_releases" || len(c.LoaderVersions) == 0 || c.Compatibility.Status != "partial" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	if len(c.GameVersions)+len(c.LoaderVersions) == 0 || len(c.GameVersions) > 100000 || len(c.LoaderVersions) > 100000 || len(c.Compatibility.Pairs) > 200000 {
		return ErrInvalid
	}
	if len(b.Sources) == 0 || len(b.Sources) > 32 {
		return ErrInvalid
	}
	sources := make(map[string]bool, len(b.Sources))
	var total int
	for _, s := range b.Sources {
		if !validURL(s.URL) || sources[s.URL] || s.FetchedAt.IsZero() || len(s.Body) == 0 || len(s.Body) > 16<<20 || !validHash(s.SHA256, 64) {
			return ErrInvalid
		}
		total += len(s.Body)
		if total > 128<<20 || len(s.ETag) > 1024 || len(s.LastModified) > 1024 || len(s.ContentType) > 256 || strings.ContainsAny(s.ContentType+s.ETag+s.LastModified, "\r\n\x00") {
			return ErrInvalid
		}
		sum := sha256.Sum256(s.Body)
		if hex.EncodeToString(sum[:]) != s.SHA256 {
			return ErrInvalid
		}
		sources[s.URL] = true
	}
	games := make(map[string]bool, len(c.GameVersions))
	gameTypes := make(map[string]string, len(c.GameVersions))
	historicalGames := make(map[string]bool, len(c.GameVersions))
	for _, g := range c.GameVersions {
		if !validID(g.ID) || games[g.ID] || (g.URL != "" && !validURL(g.URL)) || (g.SHA1 != "" && !validHash(g.SHA1, 40)) || (g.HistoricalSourceSnapshotID != "" && !validHash(g.HistoricalSourceSnapshotID, 64)) || (bedrock && g.Type != "") {
			return ErrInvalid
		}
		switch g.Type {
		case "", "release", "snapshot", "old_alpha", "old_beta":
		default:
			return ErrInvalid
		}
		for _, stamp := range []string{g.Time, g.ReleaseTime} {
			if stamp != "" {
				if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil {
					return ErrInvalid
				}
			}
		}
		games[g.ID] = true
		gameTypes[g.ID] = g.Type
		historicalGames[g.ID] = g.HistoricalSourceSnapshotID != ""
		if c.Provider == "bedrock-server" {
			if len(g.Downloads) == 0 || len(g.Downloads) > 4 {
				return ErrInvalid
			}
			seenDownloads := map[[2]string]bool{}
			for _, download := range g.Downloads {
				key := [2]string{download.Channel, download.Platform}
				if !validBedrockDownload(g.ID, download) || seenDownloads[key] {
					return ErrInvalid
				}
				seenDownloads[key] = true
			}
		} else if len(g.Downloads) != 0 {
			return ErrInvalid
		}
	}
	if c.Provider == "bedrock-server" && c.Coverage == "observed_history" && !hasHistoricalGame(c.GameVersions) {
		return ErrInvalid
	}
	if c.Provider == "bedrock-server" && c.Coverage == "current_only" && hasHistoricalGame(c.GameVersions) {
		return ErrInvalid
	}
	if c.Latest != nil {
		if c.Provider != "minecraft" || !validID(c.Latest.Release) || !validID(c.Latest.Snapshot) || gameTypes[c.Latest.Release] != "release" || gameTypes[c.Latest.Snapshot] != "snapshot" || historicalGames[c.Latest.Release] || historicalGames[c.Latest.Snapshot] {
			return ErrInvalid
		}
	}
	loaders := make(map[string]bool, len(c.LoaderVersions))
	for _, l := range c.LoaderVersions {
		if !validID(l.ID) || loaders[l.ID] || (l.URL != "" && !validURL(l.URL)) || len(l.Maven) > 1024 || strings.ContainsFunc(l.Maven, unicode.IsControl) || (l.HistoricalSourceSnapshotID != "" && !validHash(l.HistoricalSourceSnapshotID, 64)) || (l.ReleasedAt != "" && (!bedrock || !validTimestamp(l.ReleasedAt))) {
			return ErrInvalid
		}
		loaders[l.ID] = true
	}
	switch c.Compatibility.Status {
	case "known", "partial":
	case "unknown":
		if len(c.Compatibility.Pairs) != 0 {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	pairs := make(map[[3]string]bool, len(c.Compatibility.Pairs))
	for _, p := range c.Compatibility.Pairs {
		key := [3]string{p.GameVersion, p.LoaderVersion, p.Target}
		if !games[p.GameVersion] || !loaders[p.LoaderVersion] || !sources[p.EvidenceURL] || pairs[key] || (!bedrock && p.Target != "") || (bedrock && p.Target != "server" && p.Target != "client") || (c.Provider == "endstone" && p.Target != "server") {
			return ErrInvalid
		}
		pairs[key] = true
	}
	return nil
}

func validTimestamp(stamp string) bool {
	_, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil
}

func hasHistoricalGame(games []GameVersion) bool {
	for _, game := range games {
		if game.HistoricalSourceSnapshotID != "" {
			return true
		}
	}
	return false
}

func validBedrockDownload(version string, download GameDownload) bool {
	if download.Channel != "release" && download.Channel != "preview" || download.Platform != "windows" && download.Platform != "linux" || !validURL(download.URL) {
		return false
	}
	u, err := url.Parse(download.URL)
	if err != nil || u.Host != "www.minecraft.net" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.EscapedPath() != u.Path {
		return false
	}
	directory := "bin-win"
	if download.Platform == "linux" {
		directory = "bin-linux"
	}
	if download.Channel == "preview" {
		directory += "-preview"
	}
	return u.Path == "/bedrockdedicatedserver/"+directory+"/bedrock-server-"+version+".zip"
}
