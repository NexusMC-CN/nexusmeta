package upstream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

type fixtureTransport struct {
	mu        sync.Mutex
	calls     map[string]int
	responses map[string]fixture
}
type fixture struct {
	status            int
	contentType, body string
}

func (f *fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.calls[r.URL.Host+r.URL.Path]++
	v, ok := f.responses[r.URL.Host+r.URL.Path]
	f.mu.Unlock()
	if !ok {
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("secret response")), Request: r}, nil
	}
	return &http.Response{StatusCode: v.status, Header: http.Header{"Content-Type": []string{v.contentType}, "Etag": []string{"\"fixture\""}}, Body: io.NopCloser(strings.NewReader(v.body)), Request: r}, nil
}
func newFixtures() *fixtureTransport {
	return &fixtureTransport{calls: map[string]int{}, responses: map[string]fixture{
		"piston-meta.mojang.com/mc/game/version_manifest_v2.json":                {200, "application/json", `{"latest":{"release":"1.20.1","snapshot":"23w14a"},"versions":[{"id":"1.20.1","type":"release","url":"https://piston-meta.mojang.com/v1.json","time":"2023-06-01T00:00:00Z","releaseTime":"2023-06-01T00:00:00Z","sha1":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},{"id":"23w14a","type":"snapshot","url":"https://piston-meta.mojang.com/snapshot.json"}]}`},
		"meta.fabricmc.net/v2/versions":                                          {200, "application/json", `{"game":[{"version":"1.20.1","stable":true}],"loader":[{"version":"0.15.0","stable":true,"maven":"net.fabricmc:fabric-loader:0.15.0"}]}`},
		"meta.fabricmc.net/v2/versions/loader/1.20.1":                            {200, "application/json", `[{"loader":{"version":"0.15.0","maven":"net.fabricmc:fabric-loader:0.15.0","stable":true},"intermediary":{"version":"1.20.1"}}]`},
		"meta.quiltmc.org/v3/versions":                                           {200, "application/json", `{"game":[{"version":"1.20.1","stable":true}],"loader":[{"version":"0.20.0-beta.9","maven":"org.quiltmc:quilt-loader:0.20.0-beta.9"}]}`},
		"meta.quiltmc.org/v3/versions/loader/1.20.1":                             {200, "application/json", `[{"loader":{"version":"0.20.0-beta.9","maven":"org.quiltmc:quilt-loader:0.20.0-beta.9"},"hashed":{"version":"1.20.1"}}]`},
		"files.minecraftforge.net/net/minecraftforge/forge/maven-metadata.json":  {200, "application/json", `{"1.20.1":["1.20.1-47.4.0"],"1.20.2":["1.20.2-48.0.0"]}`},
		"maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml": {200, "text/xml", `<?xml version="1.0"?><metadata><groupId>net.neoforged</groupId><artifactId>neoforge</artifactId><versioning><versions><version>20.6.1</version><version>26.1.0.0-alpha.1+snapshot-1</version></versions></versioning></metadata>`},
	}}
}

func TestMinecraftProjectsOfficialLatestAndComplianceLevels(t *testing.T) {
	f := newFixtures()
	f.responses["piston-meta.mojang.com/mc/game/version_manifest_v2.json"] = fixture{200, "application/json", `{"latest":{"release":"1.21.8","snapshot":"25w44a"},"versions":[{"id":"1.21.8","type":"release","url":"https://piston-meta.mojang.com/1.21.8.json","complianceLevel":1},{"id":"25w44a","type":"snapshot","url":"https://piston-meta.mojang.com/25w44a.json","complianceLevel":0},{"id":"old_alpha a1.0.16","type":"old_alpha","url":"https://piston-meta.mojang.com/old.json"}]}`}
	bundles, err := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), Options{Providers: []string{"minecraft"}})
	if err != nil {
		t.Fatal(err)
	}
	b := bundles[0]
	if b.Catalog.Latest == nil || b.Catalog.Latest.Release != "1.21.8" || b.Catalog.Latest.Snapshot != "25w44a" {
		t.Fatalf("latest: %+v", b.Catalog.Latest)
	}
	if b.Catalog.GameVersions[0].ComplianceLevel == nil || *b.Catalog.GameVersions[0].ComplianceLevel != 1 || b.Catalog.GameVersions[1].ComplianceLevel == nil || *b.Catalog.GameVersions[1].ComplianceLevel != 0 || b.Catalog.GameVersions[2].ComplianceLevel != nil {
		t.Fatalf("compliance levels: %+v", b.Catalog.GameVersions)
	}
	if err := catalog.Validate(b); err != nil {
		t.Fatal(err)
	}
}

func TestMinecraftRejectsUnresolvedOrMismatchedLatest(t *testing.T) {
	for name, latest := range map[string]string{
		"absent release":             `{"release":"1.20.1","snapshot":"25w44a"}`,
		"snapshot as latest release": `{"release":"25w44a","snapshot":"25w44a"}`,
		"release as latest snapshot": `{"release":"1.21.8","snapshot":"1.21.8"}`,
		"missing snapshot":           `{"release":"1.21.8"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixtures()
			f.responses["piston-meta.mojang.com/mc/game/version_manifest_v2.json"] = fixture{200, "application/json", `{"latest":` + latest + `,"versions":[{"id":"1.21.8","type":"release","url":"https://piston-meta.mojang.com/release.json"},{"id":"25w44a","type":"snapshot","url":"https://piston-meta.mojang.com/snapshot.json"}]}`}
			if _, err := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), Options{Providers: []string{"minecraft"}}); err == nil {
				t.Fatal("accepted invalid Mojang latest")
			}
		})
	}
}

func TestMinecraftRejectsMissingOfficialLatest(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"missing", `{"versions":[{"id":"1.20.1","type":"release","url":"https://piston-meta.mojang.com/v1.json"}]}`},
		{"null", `{"latest":null,"versions":[{"id":"1.20.1","type":"release","url":"https://piston-meta.mojang.com/v1.json"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixtures()
			f.responses["piston-meta.mojang.com/mc/game/version_manifest_v2.json"] = fixture{200, "application/json", tc.body}
			if _, err := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), Options{Providers: []string{"minecraft"}}); err == nil {
				t.Fatal("accepted Mojang directory without latest pointers")
			}
		})
	}
}
func TestFiveCatalogsKeepEvidenceAndRawSources(t *testing.T) {
	f := newFixtures()
	got, err := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), Options{GameVersions: []string{"1.20.1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("catalogs=%d", len(got))
	}
	by := map[string]int{}
	for i, b := range got {
		by[b.Catalog.Provider] = i
		if len(b.Sources) == 0 {
			t.Fatalf("%s missing sources", b.Catalog.Provider)
		}
		for _, s := range b.Sources {
			h := sha256.Sum256(s.Body)
			if s.SHA256 != hex.EncodeToString(h[:]) || s.ETag != "\"fixture\"" || s.FetchedAt.IsZero() {
				t.Fatalf("source metadata: %+v", s)
			}
		}
	}
	if g := got[by["minecraft"]].Catalog.GameVersions; len(g) != 2 || g[0].ID != "1.20.1" || g[0].Type != "release" || g[1].ID != "23w14a" || g[1].Type != "snapshot" {
		t.Fatalf("minecraft: %+v", g)
	}
	for _, p := range []string{"fabric", "quilt"} {
		c := got[by[p]].Catalog
		if c.Compatibility.Status != "partial" || len(c.Compatibility.Pairs) != 1 || c.Compatibility.Pairs[0].GameVersion != "1.20.1" || !strings.Contains(c.Compatibility.Pairs[0].EvidenceURL, "/loader/1.20.1") {
			t.Fatalf("%s: %+v", p, c)
		}
		if len(got[by[p]].Sources) != 2 {
			t.Fatalf("%s sources", p)
		}
	}
	forge := got[by["forge"]].Catalog
	if forge.Compatibility.Status != "known" || len(forge.Compatibility.Pairs) != 2 || forge.Compatibility.Pairs[0].LoaderVersion != "1.20.1-47.4.0" {
		t.Fatalf("forge: %+v", forge)
	}
	neo := got[by["neoforge"]]
	if neo.Catalog.Compatibility.Status != "unknown" || len(neo.Catalog.Compatibility.Pairs) != 0 || len(neo.Catalog.GameVersions) != 0 || len(neo.Catalog.LoaderVersions) != 2 || !strings.Contains(string(neo.Sources[0].Body), "+snapshot-1") {
		t.Fatalf("neoforge: %+v", neo)
	}
}
func TestUnqueriedFabricPairsRemainUnknown(t *testing.T) {
	f := newFixtures()
	b, e := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), Options{Providers: []string{"fabric"}})
	if e != nil {
		t.Fatal(e)
	}
	if b[0].Catalog.Compatibility.Status != "unknown" || len(b[0].Catalog.Compatibility.Pairs) != 0 || len(b[0].Sources) != 1 {
		t.Fatalf("%+v", b[0])
	}
}

func TestOfficialHistoricNamesWithInternalSpaces(t *testing.T) {
	f := newFixtures()
	f.responses["piston-meta.mojang.com/mc/game/version_manifest_v2.json"] = fixture{200, "application/json", `{"latest":{"release":"1.20.1","snapshot":"1.14.2 Pre-Release 4"},"versions":[{"id":"1.14.2 Pre-Release 4","type":"snapshot","url":"https://piston-meta.mojang.com/historic.json"},{"id":"1.20.1","type":"release","url":"https://piston-meta.mojang.com/v1.json"}]}`}
	f.responses["meta.fabricmc.net/v2/versions"] = fixture{200, "application/json", `{"game":[{"version":"1.14.2 Pre-Release 4","stable":false}],"loader":[{"version":"0.15.0","stable":true}]}`}
	for _, p := range []string{"minecraft", "fabric"} {
		bundles, err := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), Options{Providers: []string{p}})
		if err != nil || len(bundles) != 1 || bundles[0].Catalog.GameVersions[0].ID != "1.14.2 Pre-Release 4" {
			t.Fatalf("%s: bundles=%+v error=%v", p, bundles, err)
		}
	}
}
func TestBadInputsAndUpstreamFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*fixtureTransport)
		opt    Options
	}{
		{"unknown provider", nil, Options{Providers: []string{"bogus"}}},
		{"too many games", nil, Options{Providers: []string{"fabric"}, GameVersions: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}}},
		{"bad json", func(f *fixtureTransport) {
			f.responses["meta.fabricmc.net/v2/versions"] = fixture{200, "application/json", "<html>secret response</html>"}
		}, Options{Providers: []string{"fabric"}}},
		{"empty directory", func(f *fixtureTransport) {
			f.responses["meta.fabricmc.net/v2/versions"] = fixture{200, "application/json", `{"game":[],"loader":[]}`}
		}, Options{Providers: []string{"fabric"}}},
		{"duplicate version", func(f *fixtureTransport) {
			f.responses["meta.fabricmc.net/v2/versions"] = fixture{200, "application/json", `{"game":[{"version":"1.20.1"},{"version":"1.20.1"}],"loader":[{"version":"0.15"}]}`}
		}, Options{Providers: []string{"fabric"}}},
		{"bad content type", func(f *fixtureTransport) {
			f.responses["meta.fabricmc.net/v2/versions"] = fixture{200, "text/html", `{"game":[],"loader":[]}`}
		}, Options{Providers: []string{"fabric"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixtures()
			if tc.mutate != nil {
				tc.mutate(f)
			}
			_, e := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), tc.opt)
			if e == nil || strings.Contains(e.Error(), "secret response") {
				t.Fatalf("error=%v", e)
			}
		})
	}
}
func TestResponseLimitAndCancellation(t *testing.T) {
	f := newFixtures()
	f.responses["meta.fabricmc.net/v2/versions"] = fixture{200, "application/json", strings.Repeat("x", 16<<20+1)}
	_, e := (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(context.Background(), Options{Providers: []string{"fabric"}})
	if e == nil {
		t.Fatal("oversized response accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, e = (&Fetcher{Client: &http.Client{Transport: f}}).Fetch(ctx, Options{Providers: []string{"fabric"}})
	if !errors.Is(e, context.Canceled) {
		t.Fatalf("cancel=%v", e)
	}
}

type waitTransport struct{}

func (waitTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}
func TestDeadlineStopsRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, e := (&Fetcher{Client: &http.Client{Transport: waitTransport{}}}).Fetch(ctx, Options{Providers: []string{"minecraft"}})
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("deadline=%v", e)
	}
}

type retryTransport struct {
	calls      int
	alwaysFail bool
}

type conditionalTransport struct {
	status                 int
	seenETag, seenModified string
	body                   string
	newETag                string
}

func (c *conditionalTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.seenETag = r.Header.Get("If-None-Match")
	c.seenModified = r.Header.Get("If-Modified-Since")
	h := http.Header{"Content-Type": []string{"application/json"}}
	if c.newETag != "" {
		h.Set("ETag", c.newETag)
	}
	return &http.Response{StatusCode: c.status, Header: h, Body: io.NopCloser(strings.NewReader(c.body)), Request: r}, nil
}
func cachedMinecraft() catalog.Source {
	body := []byte(`{"latest":{"release":"1.20.1","snapshot":"23w14a"},"versions":[{"id":"1.20.1","type":"release","url":"https://piston-meta.mojang.com/v1.json"},{"id":"23w14a","type":"snapshot","url":"https://piston-meta.mojang.com/snapshot.json"}]}`)
	hash := sha256.Sum256(body)
	return catalog.Source{URL: minecraftURL, ContentType: "application/json", SHA256: hex.EncodeToString(hash[:]), ETag: `"prior"`, LastModified: "Wed, 21 Oct 2015 07:28:00 GMT", FetchedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), Body: body}
}
func TestNotModifiedReusesTrustedCacheWithoutMutatingCaller(t *testing.T) {
	source := cachedMinecraft()
	tr := &conditionalTransport{status: 304}
	f := &Fetcher{Client: &http.Client{Transport: tr}, Cache: map[string]catalog.Source{minecraftURL: source}}
	got, err := f.Fetch(context.Background(), Options{Providers: []string{"minecraft"}})
	if err != nil || len(got) != 1 || got[0].Catalog.GameVersions[0].ID != "1.20.1" {
		t.Fatalf("bundles=%v error=%v", got, err)
	}
	updated := got[0].Sources[0]
	if err := catalog.Validate(got[0]); err != nil {
		t.Fatalf("reused catalog invalid: %v", err)
	}
	if tr.seenETag != `"prior"` || tr.seenModified != "Wed, 21 Oct 2015 07:28:00 GMT" || updated.ETag != `"prior"` || !updated.FetchedAt.After(source.FetchedAt) || f.Cache[minecraftURL].FetchedAt != source.FetchedAt {
		t.Fatalf("conditional cache: seen=%q/%q updated=%+v", tr.seenETag, tr.seenModified, updated)
	}
	updated.Body[0] = 'X'
	if f.Cache[minecraftURL].Body[0] != '{' {
		t.Fatal("caller cache body mutated")
	}
}
func TestNotModifiedUpdatesETagWhenServerSuppliesOne(t *testing.T) {
	source := cachedMinecraft()
	tr := &conditionalTransport{status: 304, newETag: `"current"`}
	got, err := (&Fetcher{Client: &http.Client{Transport: tr}, Cache: map[string]catalog.Source{minecraftURL: source}}).Fetch(context.Background(), Options{Providers: []string{"minecraft"}})
	if err != nil || got[0].Sources[0].ETag != `"current"` || tr.seenETag != `"prior"` {
		t.Fatalf("updated source=%+v error=%v request etag=%q", got, err, tr.seenETag)
	}
}
func TestNotModifiedRejectsMissingOrCorruptCache(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cache map[string]catalog.Source
	}{
		{"missing", nil},
		{"wrong URL", map[string]catalog.Source{minecraftURL: func() catalog.Source {
			s := cachedMinecraft()
			s.URL = "https://other.example.invalid/version.json"
			return s
		}()}},
		{"wrong digest", map[string]catalog.Source{minecraftURL: func() catalog.Source { s := cachedMinecraft(); s.SHA256 = strings.Repeat("0", 64); return s }()}},
		{"empty body", map[string]catalog.Source{minecraftURL: func() catalog.Source { s := cachedMinecraft(); s.Body = nil; return s }()}},
		{"bad validator", map[string]catalog.Source{minecraftURL: func() catalog.Source { s := cachedMinecraft(); s.ETag = "bad\nheader"; return s }()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &conditionalTransport{status: 304, body: "secret response"}
			_, err := (&Fetcher{Client: &http.Client{Transport: tr}, Cache: tc.cache}).Fetch(context.Background(), Options{Providers: []string{"minecraft"}})
			if err == nil || strings.Contains(err.Error(), "secret response") {
				t.Fatalf("error=%v", err)
			}
			if tc.name != "missing" && tr.seenETag != "" {
				t.Fatalf("untrusted cache sent validator: %q", tr.seenETag)
			}
		})
	}
}

func (r *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls++
	if r.alwaysFail || r.calls < 3 {
		return &http.Response{StatusCode: 503, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader("secret response")), Request: req}, nil
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"latest":{"release":"1.20.1","snapshot":"23w14a"},"versions":[{"id":"1.20.1","type":"release","url":"https://piston-meta.mojang.com/v1.json"},{"id":"23w14a","type":"snapshot","url":"https://piston-meta.mojang.com/snapshot.json"}]}`)), Request: req}, nil
}
func TestRetryStopsAfterThreeAndNeverLeaksBody(t *testing.T) {
	r := &retryTransport{}
	b, e := (&Fetcher{Client: &http.Client{Transport: r}}).Fetch(context.Background(), Options{Providers: []string{"minecraft"}})
	if e != nil || len(b) != 1 || r.calls != 3 {
		t.Fatalf("result=%v error=%v calls=%d", b, e, r.calls)
	}
	r = &retryTransport{alwaysFail: true}
	_, e = (&Fetcher{Client: &http.Client{Transport: r}}).Fetch(context.Background(), Options{Providers: []string{"minecraft"}})
	if e == nil || r.calls != 3 || strings.Contains(e.Error(), "secret response") {
		t.Fatalf("error=%v calls=%d", e, r.calls)
	}
}
