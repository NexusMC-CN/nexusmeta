package installation

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const manifestURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"
const maxMetadata = 4 << 20

var errMetadata = errors.New("invalid_installation_metadata")
var errOptions = errors.New("invalid_installation_options")
var identPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+ -]{0,255}$`)
var detailPath = regexp.MustCompile(`^/v1/packages/[a-f0-9]{40}/[^/]+\.json$`)
var sha1Pattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

func identifier(s string) bool { return identPattern.MatchString(s) && !strings.Contains(s, "..") }

type Resolver struct {
	Client *http.Client
	Clock  func() time.Time
}
type session struct {
	client  *http.Client
	clock   func() time.Time
	sources []Source
	bytes   int
}

func (s *session) fetch(ctx context.Context, location string) ([]byte, error) {
	if len(s.sources) >= 8 {
		return nil, errMetadata
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if e != nil {
		return nil, errMetadata
	}
	req.Header.Set("User-Agent", "NexusMeta/0.1 (+https://github.com/NexusMC-CN)")
	req.Header.Set("Accept", "application/json")
	response, e := s.client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("installation_upstream_unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("installation_upstream_unavailable")
	}
	mime := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if mime != "application/json" && mime != "text/json" {
		return nil, errMetadata
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, maxMetadata+1))
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("installation_upstream_unavailable")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	s.bytes += len(body)
	if len(body) > maxMetadata || s.bytes > 12<<20 || !strictJSON(body) {
		return nil, errMetadata
	}
	h := sha256.Sum256(body)
	s.sources = append(s.sources, Source{URL: location, SHA256: hex.EncodeToString(h[:]), FetchedAt: s.clock().UTC()})
	return body, nil
}

func (r *Resolver) Resolve(ctx context.Context, o Options) (Plan, error) {
	if e := ctx.Err(); e != nil {
		return Plan{}, e
	}
	if o.Loader == "" {
		o.Loader = "vanilla"
	}
	if o.Side == "" {
		o.Side = "client"
	}
	if !identifier(o.GameVersion) || o.Side != "client" && o.Side != "server" || o.OS != "" && o.OS != "windows" && o.OS != "linux" && o.OS != "osx" || o.Arch != "" && o.Arch != "x86" && o.Arch != "x86_64" && o.Arch != "arm64" {
		return Plan{}, errOptions
	}
	switch o.Loader {
	case "vanilla":
		if o.LoaderVersion != "" || o.Installer != "" {
			return Plan{}, errOptions
		}
	case "fabric", "quilt":
		if !identifier(o.LoaderVersion) || o.Installer != "" {
			return Plan{}, errOptions
		}
	case "forge", "neoforge":
		if !identifier(o.LoaderVersion) || o.Installer == "" {
			return Plan{}, errOptions
		}
	default:
		return Plan{}, errOptions
	}
	if o.Loader == "forge" && !strings.HasPrefix(o.LoaderVersion, o.GameVersion+"-") {
		o.LoaderVersion = o.GameVersion + "-" + o.LoaderVersion
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	client := http.Client{Timeout: 15 * time.Second}
	if r != nil && r.Client != nil {
		client = *r.Client
		if client.Timeout <= 0 || client.Timeout > 15*time.Second {
			client.Timeout = 15 * time.Second
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("redirect_disallowed") }
	clock := time.Now
	if r != nil && r.Clock != nil {
		clock = r.Clock
	}
	s := &session{client: &client, clock: clock}
	manifest, e := s.fetch(ctx, manifestURL)
	if e != nil {
		return Plan{}, e
	}
	s.sources[len(s.sources)-1].Kind = "version_catalog"
	var m struct {
		Versions []struct{ ID, URL, SHA1 string } `json:"versions"`
	}
	if e = json.Unmarshal(manifest, &m); e != nil || len(m.Versions) == 0 {
		return Plan{}, errMetadata
	}
	location, expected := "", ""
	for _, v := range m.Versions {
		if v.ID == o.GameVersion {
			if location != "" {
				return Plan{}, errMetadata
			}
			location, expected = v.URL, v.SHA1
		}
	}
	u, e := url.Parse(location)
	if e != nil || u.Scheme != "https" || u.Host != "piston-meta.mojang.com" && u.Host != "launchermeta.mojang.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !detailPath.MatchString(u.Path) || !sha1Pattern.MatchString(expected) {
		return Plan{}, errMetadata
	}
	body, e := s.fetch(ctx, location)
	if e != nil {
		return Plan{}, e
	}
	s.sources[len(s.sources)-1].Kind = "version_detail"
	h := sha1.Sum(body)
	if hex.EncodeToString(h[:]) != expected {
		return Plan{}, errors.New("installation_source_hash_mismatch")
	}
	s.sources[len(s.sources)-1].SHA1 = expected
	s.sources[len(s.sources)-1].SHA1Verified = true
	base, e := parseProfile(body)
	if e != nil || base.ID != o.GameVersion || base.InheritsFrom != "" || base.JavaVersion.MajorVersion < 0 {
		return Plan{}, errMetadata
	}
	versionSourceIndex := len(s.sources) - 1
	p := Plan{SchemaVersion: 1, DocumentType: "installation_plan", GameID: "minecraft-java", GameVersion: o.GameVersion, Loader: o.Loader, LoaderVersion: o.LoaderVersion, Side: o.Side, Target: Target{OS: o.OS, Arch: o.Arch}, Status: "described", Downloads: []Download{}, Libraries: []Library{}, Profiles: []Profile{{Kind: "vanilla", Data: bytes.Clone(body), SourceIndex: &versionSourceIndex}}, Diagnostics: []Diagnostic{}, Launch: Launch{GameArguments: []json.RawMessage{}, JVMArguments: []json.RawMessage{}, DefaultUserJVMArguments: []json.RawMessage{}}}
	if o.OS == "" || o.Arch == "" {
		p.reason("target_unspecified", "target")
	}
	p.Java = JavaRequirement{MajorVersion: base.JavaVersion.MajorVersion, Component: base.JavaVersion.Component}
	if p.Java.MajorVersion == 0 {
		p.reason("java_requirement_missing", "java")
	}
	download, ok := base.Downloads[o.Side]
	if !ok {
		return Plan{}, errMetadata
	}
	d := asDownload(o.Side, download)
	if e = validateDownload(d); e != nil {
		return Plan{}, e
	}
	p.Downloads = append(p.Downloads, d)
	diagnoseDownload(&p, d, "downloads."+o.Side)
	if o.Side == "server" && o.OS == "windows" {
		if windows, exists := base.Downloads["windows_server"]; exists {
			d = asDownload("windows_server", windows)
			if e = validateDownload(d); e != nil {
				return Plan{}, e
			}
			p.Downloads = append(p.Downloads, d)
			diagnoseDownload(&p, d, "downloads.windows_server")
		}
	}
	if o.Side == "client" {
		if e = applyProfile(&p, base, false); e != nil {
			return Plan{}, e
		}
		p.Launch.Mode = "main_class"
		p.AssetIndex = bytes.Clone(base.AssetIndex)
		p.Logging = bytes.Clone(base.Logging)
	} else {
		p.Launch.Mode = "server_jar"
		p.reason("server_bootstrap_required", "launch")
	}
	switch o.Loader {
	case "fabric", "quilt":
		prefix := "https://meta.fabricmc.net/v2/versions/loader/"
		if o.Loader == "quilt" {
			prefix = "https://meta.quiltmc.org/v3/versions/loader/"
		}
		pairURL := prefix + url.PathEscape(o.GameVersion)
		pairs, e := s.fetch(ctx, pairURL)
		if e != nil {
			return Plan{}, e
		}
		s.sources[len(s.sources)-1].Kind = "loader_pair_catalog"
		var list []struct {
			Loader struct {
				Version string `json:"version"`
			} `json:"loader"`
		}
		if e = json.Unmarshal(pairs, &list); e != nil {
			return Plan{}, errMetadata
		}
		found := false
		for _, item := range list {
			if item.Loader.Version == o.LoaderVersion {
				found = true
			}
		}
		if !found {
			return Plan{}, errors.New("unsupported_game_loader_pair")
		}
		suffix := "/profile/json"
		if o.Side == "server" {
			suffix = "/server/json"
		}
		raw, e := s.fetch(ctx, pairURL+"/"+url.PathEscape(o.LoaderVersion)+suffix)
		if e != nil {
			return Plan{}, e
		}
		s.sources[len(s.sources)-1].Kind = "loader_profile"
		profileSourceIndex := len(s.sources) - 1
		overlay, e := parseProfile(raw)
		if e != nil || overlay.InheritsFrom != o.GameVersion || overlay.MainClass == "" {
			return Plan{}, errMetadata
		}
		if e = applyJavaRequirement(&p, overlay); e != nil {
			return Plan{}, e
		}
		if e = applyProfile(&p, overlay, true); e != nil {
			return Plan{}, e
		}
		p.Profiles = append(p.Profiles, Profile{Kind: o.Loader + "_" + o.Side, Data: bytes.Clone(raw), SourceIndex: &profileSourceIndex})
		p.Launch.Mode = "main_class"
		p.Launch.InheritsFrom = o.GameVersion
	case "forge", "neoforge":
		if e = resolveInstaller(ctx, &p, o); e != nil {
			return Plan{}, e
		}
		installerSourceIndex := len(s.sources)
		s.sources = append(s.sources, Source{Kind: "installer", SHA256: p.Installer.InputSHA256, FetchedAt: clock().UTC()})
		p.Installer.SourceIndex = &installerSourceIndex
		if len(p.Profiles) > 1 {
			p.Profiles[len(p.Profiles)-1].SourceIndex = &installerSourceIndex
		}
	}
	p.Sources = s.sources
	return p, nil
}
