package nexusmeta

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type GameVersion struct {
	ID                         string         `json:"id"`
	HistoricalSourceSnapshotID string         `json:"historicalSourceSnapshotId,omitempty"`
	Type                       string         `json:"type,omitempty"`
	Stable                     *bool          `json:"stable,omitempty"`
	ComplianceLevel            *uint32        `json:"complianceLevel,omitempty"`
	URL                        string         `json:"url,omitempty"`
	SHA1                       string         `json:"sha1,omitempty"`
	Time                       string         `json:"time,omitempty"`
	ReleaseTime                string         `json:"releaseTime,omitempty"`
	Downloads                  []GameDownload `json:"downloads,omitempty"`
}

type GameDownload struct {
	Channel  string `json:"channel"`
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

// Latest is Mojang's explicit Java release and snapshot pointer.
type Latest struct {
	Release  string `json:"release"`
	Snapshot string `json:"snapshot"`
}

type LoaderVersion struct {
	ID                         string `json:"id"`
	HistoricalSourceSnapshotID string `json:"historicalSourceSnapshotId,omitempty"`
	Maven                      string `json:"maven,omitempty"`
	URL                        string `json:"url,omitempty"`
	Stable                     *bool  `json:"stable,omitempty"`
	ReleasedAt                 string `json:"releasedAt,omitempty"`
}
type Pair struct {
	GameVersion   string `json:"gameVersion"`
	LoaderVersion string `json:"loaderVersion"`
	EvidenceURL   string `json:"evidenceUrl"`
	Target        string `json:"target,omitempty"`
}
type Compatibility struct {
	Status string `json:"status"`
	Pairs  []Pair `json:"pairs"`
}
type Catalog struct {
	SchemaVersion  int             `json:"schemaVersion"`
	GameID         string          `json:"gameId"`
	Provider       string          `json:"provider"`
	Coverage       string          `json:"coverage,omitempty"`
	Latest         *Latest         `json:"latest,omitempty"`
	GameVersions   []GameVersion   `json:"gameVersions"`
	LoaderVersions []LoaderVersion `json:"loaderVersions"`
	Compatibility  Compatibility   `json:"compatibility"`
}
type PairStatus string

var bedrockVersionID = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){2,3}$`)

const (
	Supported   PairStatus = "supported"
	Unsupported PairStatus = "unsupported"
	Unknown     PairStatus = "unknown"
)

// CheckPair consults explicit pairs only. A missing pair is negative evidence
// only when the source declares its compatibility list complete (known).
func (c Catalog) CheckPair(gameVersion, loaderVersion string) PairStatus {
	if c.GameID != "minecraft-java" {
		return Unknown
	}
	for _, p := range c.Compatibility.Pairs {
		if p.GameVersion == gameVersion && p.LoaderVersion == loaderVersion {
			return Supported
		}
	}
	if c.Compatibility.Status == "known" {
		return Unsupported
	}
	return Unknown
}

// CheckPairForTarget requires the server/client dimension for Bedrock claims.
// Java catalogs have no target dimension; use CheckPair for those catalogs.
func (c Catalog) CheckPairForTarget(gameVersion, loaderVersion, target string) PairStatus {
	if c.GameID == "minecraft-java" {
		if target == "" {
			return c.CheckPair(gameVersion, loaderVersion)
		}
		return Unknown
	}
	if c.GameID != "minecraft-bedrock" || target != "server" && target != "client" {
		return Unknown
	}
	for _, p := range c.Compatibility.Pairs {
		if p.GameVersion == gameVersion && p.LoaderVersion == loaderVersion && p.Target == target {
			return Supported
		}
	}
	if c.Compatibility.Status == "known" {
		return Unsupported
	}
	return Unknown
}

func providerID(p string) bool {
	switch p {
	case "minecraft", "fabric", "quilt", "forge", "neoforge", "bedrock-server", "endstone", "levilamina":
		return true
	}
	return false
}
func (s *Snapshot) Catalog(ctx context.Context, provider string) (Catalog, error) {
	var c Catalog
	if !providerID(provider) {
		return c, ErrInvalid
	}
	p := "catalogs/" + provider + ".json"
	f, ok := s.byPath[p]
	if !ok {
		return c, ErrNotListed
	}
	if f.Provider != provider {
		return c, ErrInvalid
	}
	b, e := s.Read(ctx, p)
	if e != nil {
		return c, e
	}
	if e = decode(b, &c); e != nil {
		return Catalog{}, e
	}
	if !header(b, "schemaVersion", 1, "", "") || c.SchemaVersion != 1 || c.Provider != provider {
		return Catalog{}, ErrInvalid
	}
	if e = validateCatalog(c); e != nil {
		return Catalog{}, e
	}
	return c, nil
}
func validID(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && strings.TrimSpace(s) == s && s != "." && s != ".." && !strings.ContainsAny(s, "/\\") && !strings.ContainsFunc(s, unicode.IsControl)
}
func evidenceURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && len(s) <= 4096 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && !strings.ContainsAny(s, "\r\n\x00")
}
func validateCatalog(c Catalog) error {
	bedrock := false
	switch c.Provider {
	case "minecraft", "fabric", "quilt", "forge", "neoforge":
		if c.GameID != "minecraft-java" || c.Coverage != "" {
			return ErrInvalid
		}
	case "bedrock-server":
		bedrock = true
		if c.GameID != "minecraft-bedrock" || c.Coverage != "current_only" && c.Coverage != "observed_history" || len(c.GameVersions) == 0 || len(c.LoaderVersions) != 0 || c.Compatibility.Status != "unknown" {
			return ErrInvalid
		}
	case "endstone", "levilamina":
		bedrock = true
		if c.GameID != "minecraft-bedrock" || c.Coverage != "published_releases" || len(c.LoaderVersions) == 0 || c.Compatibility.Status != "partial" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	if len(c.GameVersions)+len(c.LoaderVersions) == 0 || len(c.GameVersions) > 100000 || len(c.LoaderVersions) > 100000 || len(c.Compatibility.Pairs) > 200000 {
		return ErrInvalid
	}
	games, loaders := map[string]bool{}, map[string]bool{}
	gameTypes := map[string]string{}
	historicalGames := map[string]bool{}
	for _, g := range c.GameVersions {
		if !validID(g.ID) || games[g.ID] || (g.URL != "" && !evidenceURL(g.URL)) || (g.HistoricalSourceSnapshotID != "" && !digestID(g.HistoricalSourceSnapshotID)) {
			return ErrInvalid
		}
		if bedrock && g.Type != "" || c.Provider == "bedrock-server" && c.Coverage == "current_only" && g.HistoricalSourceSnapshotID != "" {
			return ErrInvalid
		}
		if g.SHA1 != "" {
			if len(g.SHA1) != 40 || !digestID(g.SHA1+strings.Repeat("0", 24)) {
				return ErrInvalid
			}
		}
		switch g.Type {
		case "", "release", "snapshot", "old_alpha", "old_beta":
		default:
			return ErrInvalid
		}
		for _, stamp := range []string{g.Time, g.ReleaseTime} {
			if stamp != "" {
				if _, e := time.Parse(time.RFC3339Nano, stamp); e != nil {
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
			for _, d := range g.Downloads {
				key := [2]string{d.Channel, d.Platform}
				if !validBedrockDownload(g.ID, d) || seenDownloads[key] {
					return ErrInvalid
				}
				seenDownloads[key] = true
			}
		} else if len(g.Downloads) != 0 {
			return ErrInvalid
		}
	}
	if c.Provider == "bedrock-server" && c.Coverage == "observed_history" {
		found := false
		for _, g := range c.GameVersions {
			found = found || g.HistoricalSourceSnapshotID != ""
		}
		if !found {
			return ErrInvalid
		}
	}
	if c.Latest != nil {
		if c.Provider != "minecraft" || !validID(c.Latest.Release) || !validID(c.Latest.Snapshot) || gameTypes[c.Latest.Release] != "release" || gameTypes[c.Latest.Snapshot] != "snapshot" || historicalGames[c.Latest.Release] || historicalGames[c.Latest.Snapshot] {
			return ErrInvalid
		}
	}
	for _, l := range c.LoaderVersions {
		if !validID(l.ID) || loaders[l.ID] || (l.URL != "" && !evidenceURL(l.URL)) || len(l.Maven) > 1024 || strings.ContainsFunc(l.Maven, unicode.IsControl) || (l.HistoricalSourceSnapshotID != "" && !digestID(l.HistoricalSourceSnapshotID)) || (l.ReleasedAt != "" && (!bedrock || !validTimestamp(l.ReleasedAt))) {
			return ErrInvalid
		}
		loaders[l.ID] = true
	}
	switch c.Compatibility.Status {
	case "known", "partial":
	case "unknown":
		if len(c.Compatibility.Pairs) > 0 {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	seen := map[[3]string]bool{}
	for _, p := range c.Compatibility.Pairs {
		key := [3]string{p.GameVersion, p.LoaderVersion, p.Target}
		if !games[p.GameVersion] || !loaders[p.LoaderVersion] || !evidenceURL(p.EvidenceURL) || seen[key] || (!bedrock && p.Target != "") || (bedrock && p.Target != "server" && p.Target != "client") || (c.Provider == "endstone" && p.Target != "server") {
			return ErrInvalid
		}
		seen[key] = true
	}
	return nil
}

func validBedrockDownload(version string, d GameDownload) bool {
	if !bedrockVersionID.MatchString(version) || !evidenceURL(d.URL) {
		return false
	}
	directory := ""
	switch [2]string{d.Channel, d.Platform} {
	case [2]string{"release", "windows"}:
		directory = "bin-win"
	case [2]string{"release", "linux"}:
		directory = "bin-linux"
	case [2]string{"preview", "windows"}:
		directory = "bin-win-preview"
	case [2]string{"preview", "linux"}:
		directory = "bin-linux-preview"
	default:
		return false
	}
	u, err := url.Parse(d.URL)
	if err != nil || u.Host != "www.minecraft.net" || u.RawQuery != "" || u.ForceQuery || u.RawFragment != "" || u.Opaque != "" || u.EscapedPath() != u.Path {
		return false
	}
	return u.Path == "/bedrockdedicatedserver/"+directory+"/bedrock-server-"+version+".zip"
}

func validTimestamp(stamp string) bool {
	_, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil
}
