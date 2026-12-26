// Package upstream fetches fixed official version catalogs.
package upstream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nexusmc.local/nexusmeta/internal/catalog"
)

const maxBody = 16 << 20
const maxVersions = 100000
const maxPairs = 200000
const requestTimeout = 15 * time.Second

const minecraftURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"
const fabricURL = "https://meta.fabricmc.net/v2/versions"
const quiltURL = "https://meta.quiltmc.org/v3/versions"
const forgeURL = "https://files.minecraftforge.net/net/minecraftforge/forge/maven-metadata.json"
const neoURL = "https://maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml"

type Options struct {
	Providers    []string
	GameVersions []string
}
type Fetcher struct {
	Client *http.Client
	// Cache is a read-only map of previously verified official sources.
	Cache map[string]catalog.Source
}

func (f *Fetcher) Fetch(ctx context.Context, opt Options) ([]catalog.Bundle, error) {
	providers := opt.Providers
	if len(providers) == 0 {
		providers = []string{"minecraft", "fabric", "quilt", "forge", "neoforge"}
	}
	seen := map[string]bool{}
	for _, p := range providers {
		if seen[p] {
			return nil, fmt.Errorf("duplicate provider %q", p)
		}
		seen[p] = true
		switch p {
		case "minecraft", "fabric", "quilt", "forge", "neoforge", "bedrock-server", "endstone", "levilamina":
		default:
			return nil, fmt.Errorf("unknown provider %q", p)
		}
	}
	if len(opt.GameVersions) > 8 {
		return nil, errors.New("too many selected game versions")
	}
	selected := map[string]bool{}
	for _, v := range opt.GameVersions {
		if !validID(v) || selected[v] {
			return nil, errors.New("invalid or duplicate selected game version")
		}
		selected[v] = true
	}
	out := make([]catalog.Bundle, 0, len(providers))
	for _, p := range providers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var b catalog.Bundle
		var err error
		switch p {
		case "minecraft":
			b, err = f.minecraft(ctx)
		case "fabric":
			b, err = f.loader(ctx, "fabric", fabricURL, opt.GameVersions)
		case "quilt":
			b, err = f.loader(ctx, "quilt", quiltURL, opt.GameVersions)
		case "forge":
			b, err = f.forge(ctx)
		case "neoforge":
			b, err = f.neo(ctx)
		case "bedrock-server":
			b, err = f.bedrockServer(ctx)
		case "endstone":
			b, err = f.endstone(ctx)
		case "levilamina":
			b, err = f.levilamina(ctx)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		out = append(out, b)
	}
	return out, nil
}
func validID(s string) bool {
	if s == "" || len(s) > 256 || s == "." || s == ".." || strings.TrimSpace(s) != s || !utf8.ValidString(s) || strings.ContainsAny(s, "/\\?#%") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func base(p string) catalog.Catalog {
	gameID := catalog.GameID
	if p == "bedrock-server" || p == "endstone" || p == "levilamina" {
		gameID = catalog.BedrockGameID
	}
	return catalog.Catalog{SchemaVersion: catalog.SchemaVersion, GameID: gameID, Provider: p, Compatibility: catalog.Compatibility{Status: "unknown"}}
}
func boolptr(v bool) *bool { return &v }

func trustedCache(s catalog.Source, address, expected string) bool {
	if s.URL != address || len(s.Body) == 0 || len(s.Body) > maxBody || s.FetchedAt.IsZero() || len(s.SHA256) != 64 {
		return false
	}
	if s.ContentType != expected && !(expected == "application/xml" && s.ContentType == "text/xml") {
		return false
	}
	if len(s.ETag) > 1024 || len(s.LastModified) > 1024 || strings.ContainsAny(s.ETag+s.LastModified, "\r\n\x00") {
		return false
	}
	h := sha256.Sum256(s.Body)
	return s.SHA256 == hex.EncodeToString(h[:])
}

func (f *Fetcher) get(ctx context.Context, address, expected string) (catalog.Source, error) {
	u, e := url.Parse(address)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Host == "" {
		return catalog.Source{}, errors.New("invalid fixed upstream URL")
	}
	client := http.Client{Timeout: requestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if f != nil && f.Client != nil {
		client = *f.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		if client.Timeout == 0 || client.Timeout > requestTimeout {
			client.Timeout = requestTimeout
		}
	}
	var cached catalog.Source
	cacheOK := false
	if f != nil && f.Cache != nil {
		cached, cacheOK = f.Cache[address]
		cacheOK = cacheOK && trustedCache(cached, address, expected)
	}
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return catalog.Source{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return catalog.Source{}, errors.New("upstream request setup failed")
		}
		req.Header.Set("User-Agent", "NexusMeta/1.0 (+https://nexusmc.cn)")
		req.Header.Set("Accept", expected)
		if cacheOK {
			if cached.ETag != "" {
				req.Header.Set("If-None-Match", cached.ETag)
			}
			if cached.LastModified != "" {
				req.Header.Set("If-Modified-Since", cached.LastModified)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return catalog.Source{}, ctx.Err()
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return catalog.Source{}, context.DeadlineExceeded
			}
			last = errors.New("upstream request failed")
		} else {
			if resp.StatusCode == http.StatusNotModified {
				resp.Body.Close()
				if !cacheOK {
					return catalog.Source{}, errors.New("upstream returned 304 without trusted cached source")
				}
				cached.Body = append([]byte(nil), cached.Body...)
				cached.FetchedAt = time.Now().UTC()
				if v := resp.Header.Get("ETag"); v != "" {
					cached.ETag = v
				}
				if v := resp.Header.Get("Last-Modified"); v != "" {
					cached.LastModified = v
				}
				return cached, nil
			} else if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
				resp.Body.Close()
				last = fmt.Errorf("upstream HTTP %d", resp.StatusCode)
			} else if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				return catalog.Source{}, fmt.Errorf("upstream HTTP %d", resp.StatusCode)
			} else {
				media, _, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
				if parseErr != nil || (media != expected && !(expected == "application/xml" && media == "text/xml")) {
					resp.Body.Close()
					return catalog.Source{}, errors.New("unexpected upstream content type")
				}
				data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
				resp.Body.Close()
				if readErr != nil {
					return catalog.Source{}, errors.New("upstream body read failed")
				}
				if len(data) > maxBody {
					return catalog.Source{}, errors.New("upstream response too large")
				}
				h := sha256.Sum256(data)
				return catalog.Source{URL: address, ContentType: media, SHA256: hex.EncodeToString(h[:]), ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified"), FetchedAt: time.Now().UTC(), Body: data}, nil
			}
		}
		if attempt < 2 {
			delay := time.Duration(attempt+1) * 100 * time.Millisecond
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return catalog.Source{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return catalog.Source{}, last
}
func decodeJSON(body []byte, dst any) error {
	if err := json.Unmarshal(body, dst); err != nil {
		return errors.New("invalid upstream JSON")
	}
	return nil
}
func uniqueID(ids map[string]bool, id string) error {
	if !validID(id) || ids[id] {
		return errors.New("invalid or duplicate version")
	}
	ids[id] = true
	return nil
}

func (f *Fetcher) minecraft(ctx context.Context) (catalog.Bundle, error) {
	s, e := f.get(ctx, minecraftURL, "application/json")
	if e != nil {
		return catalog.Bundle{}, e
	}
	var raw struct {
		Latest   *catalog.Latest
		Versions []struct {
			ID, Type, URL, SHA1, Time, ReleaseTime string
			ComplianceLevel                        *uint32
		}
	}
	if e = decodeJSON(s.Body, &raw); e != nil {
		return catalog.Bundle{}, e
	}
	if raw.Latest == nil {
		return catalog.Bundle{}, errors.New("Minecraft latest pointers missing")
	}
	if len(raw.Versions) == 0 || len(raw.Versions) > maxVersions {
		return catalog.Bundle{}, errors.New("invalid Minecraft version count")
	}
	c := base("minecraft")
	c.Latest = raw.Latest
	ids := map[string]bool{}
	for _, v := range raw.Versions {
		if e = uniqueID(ids, v.ID); e != nil {
			return catalog.Bundle{}, e
		}
		if v.Type != "release" && v.Type != "snapshot" && v.Type != "old_beta" && v.Type != "old_alpha" {
			return catalog.Bundle{}, errors.New("invalid Minecraft version type")
		}
		u, pe := url.Parse(v.URL)
		if pe != nil || u.Scheme != "https" || u.User != nil {
			return catalog.Bundle{}, errors.New("invalid Minecraft detail URL")
		}
		c.GameVersions = append(c.GameVersions, catalog.GameVersion{ID: v.ID, Type: v.Type, Stable: boolptr(v.Type == "release"), ComplianceLevel: v.ComplianceLevel, URL: v.URL, SHA1: v.SHA1, Time: v.Time, ReleaseTime: v.ReleaseTime})
	}
	b := catalog.Bundle{Catalog: c, Sources: []catalog.Source{s}}
	if err := catalog.Validate(b); err != nil {
		return catalog.Bundle{}, fmt.Errorf("invalid Minecraft directory: %w", err)
	}
	return b, nil
}

type loaderEntry struct {
	Version, Maven string
	Stable         *bool
}
type loaderDirectory struct {
	Game []struct {
		Version string
		Stable  *bool
	}
	Loader []loaderEntry
}

func (f *Fetcher) loader(ctx context.Context, provider, address string, games []string) (catalog.Bundle, error) {
	s, e := f.get(ctx, address, "application/json")
	if e != nil {
		return catalog.Bundle{}, e
	}
	var raw loaderDirectory
	if e = decodeJSON(s.Body, &raw); e != nil {
		return catalog.Bundle{}, e
	}
	if len(raw.Game) == 0 || len(raw.Loader) == 0 || len(raw.Game) > maxVersions || len(raw.Loader) > maxVersions {
		return catalog.Bundle{}, errors.New("invalid loader directory count")
	}
	c := base(provider)
	gameIDs := map[string]bool{}
	loaderIDs := map[string]bool{}
	for _, g := range raw.Game {
		if e = uniqueID(gameIDs, g.Version); e != nil {
			return catalog.Bundle{}, e
		}
		c.GameVersions = append(c.GameVersions, catalog.GameVersion{ID: g.Version, Stable: g.Stable})
	}
	for _, l := range raw.Loader {
		if e = uniqueID(loaderIDs, l.Version); e != nil {
			return catalog.Bundle{}, e
		}
		c.LoaderVersions = append(c.LoaderVersions, catalog.LoaderVersion{ID: l.Version, Maven: l.Maven, Stable: l.Stable})
	}
	sources := []catalog.Source{s}
	if len(games) > 0 {
		c.Compatibility.Status = "partial"
	}
	for _, g := range games {
		if !gameIDs[g] {
			return catalog.Bundle{}, errors.New("selected game version absent from loader directory")
		}
		pairURL := address + "/loader/" + url.PathEscape(g)
		ps, pe := f.get(ctx, pairURL, "application/json")
		if pe != nil {
			return catalog.Bundle{}, pe
		}
		sources = append(sources, ps)
		var pairs []struct{ Loader loaderEntry }
		if pe = decodeJSON(ps.Body, &pairs); pe != nil {
			return catalog.Bundle{}, pe
		}
		pairIDs := map[string]bool{}
		for _, p := range pairs {
			if !loaderIDs[p.Loader.Version] || pairIDs[p.Loader.Version] {
				return catalog.Bundle{}, errors.New("invalid or duplicate loader pair")
			}
			pairIDs[p.Loader.Version] = true
			c.Compatibility.Pairs = append(c.Compatibility.Pairs, catalog.Pair{GameVersion: g, LoaderVersion: p.Loader.Version, EvidenceURL: pairURL})
		}
		if len(c.Compatibility.Pairs) > maxPairs {
			return catalog.Bundle{}, errors.New("too many loader pairs")
		}
	}
	return catalog.Bundle{Catalog: c, Sources: sources}, nil
}
func (f *Fetcher) forge(ctx context.Context) (catalog.Bundle, error) {
	s, e := f.get(ctx, forgeURL, "application/json")
	if e != nil {
		return catalog.Bundle{}, e
	}
	var raw map[string][]string
	if e = decodeJSON(s.Body, &raw); e != nil {
		return catalog.Bundle{}, e
	}
	if len(raw) == 0 || len(raw) > maxVersions {
		return catalog.Bundle{}, errors.New("invalid Forge game count")
	}
	c := base("forge")
	c.Compatibility.Status = "known"
	games := make([]string, 0, len(raw))
	for g := range raw {
		games = append(games, g)
	}
	sort.Strings(games)
	loaders := map[string]bool{}
	for _, g := range games {
		if !validID(g) || len(raw[g]) == 0 {
			return catalog.Bundle{}, errors.New("invalid Forge game entry")
		}
		c.GameVersions = append(c.GameVersions, catalog.GameVersion{ID: g})
		for _, build := range raw[g] {
			if !validID(build) || !strings.HasPrefix(build, g+"-") || loaders[build] {
				return catalog.Bundle{}, errors.New("invalid or duplicate Forge build")
			}
			loaders[build] = true
			c.LoaderVersions = append(c.LoaderVersions, catalog.LoaderVersion{ID: build, Maven: "net.minecraftforge:forge:" + build})
			c.Compatibility.Pairs = append(c.Compatibility.Pairs, catalog.Pair{GameVersion: g, LoaderVersion: build, EvidenceURL: forgeURL})
			if len(c.LoaderVersions) > maxVersions || len(c.Compatibility.Pairs) > maxPairs {
				return catalog.Bundle{}, errors.New("Forge directory too large")
			}
		}
	}
	return catalog.Bundle{Catalog: c, Sources: []catalog.Source{s}}, nil
}
func (f *Fetcher) neo(ctx context.Context) (catalog.Bundle, error) {
	s, e := f.get(ctx, neoURL, "application/xml")
	if e != nil {
		return catalog.Bundle{}, e
	}
	var raw struct {
		XMLName  xml.Name `xml:"metadata"`
		Group    string   `xml:"groupId"`
		Artifact string   `xml:"artifactId"`
		Versions []string `xml:"versioning>versions>version"`
	}
	if e = xml.Unmarshal(s.Body, &raw); e != nil {
		return catalog.Bundle{}, errors.New("invalid upstream XML")
	}
	if raw.XMLName.Local != "metadata" || raw.Group != "net.neoforged" || raw.Artifact != "neoforge" || len(raw.Versions) == 0 || len(raw.Versions) > maxVersions {
		return catalog.Bundle{}, errors.New("invalid NeoForge metadata")
	}
	c := base("neoforge")
	ids := map[string]bool{}
	for _, v := range raw.Versions {
		if e = uniqueID(ids, v); e != nil {
			return catalog.Bundle{}, e
		}
		c.LoaderVersions = append(c.LoaderVersions, catalog.LoaderVersion{ID: v, Maven: "net.neoforged:neoforge:" + v})
	}
	return catalog.Bundle{Catalog: c, Sources: []catalog.Source{s}}, nil
}
