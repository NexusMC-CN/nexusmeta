package upstream

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"nexusmc.local/nexusmeta/internal/catalog"
)

type leviTransport map[string]struct{ body, contentType string }

func (f leviTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	entry, ok := f[req.URL.String()]
	if !ok {
		return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("not found")), Request: req}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{entry.contentType}}, Body: io.NopCloser(strings.NewReader(entry.body)), Request: req}, nil
}

func leviFixtures() leviTransport {
	return leviTransport{
		"https://api.github.com/repos/LiteLDev/LeviLamina/releases?per_page=100&page=1":             {`[{"tag_name":"v26.40.2","html_url":"https://github.com/LiteLDev/LeviLamina/releases/tag/v26.40.2","published_at":"2026-09-01T00:00:00Z","draft":false,"prerelease":false},{"tag_name":"v26.51.9","html_url":"https://github.com/LiteLDev/LeviLamina/releases/tag/v26.51.9","published_at":"2026-10-27T00:00:00Z","draft":false,"prerelease":false},{"tag_name":"v0.12.1","html_url":"https://github.com/LiteLDev/LeviLamina/releases/tag/v0.12.1","published_at":"2024-01-01T00:00:00Z","draft":false,"prerelease":false}]`, "application/json"},
		"https://raw.githubusercontent.com/LiteLDev/LeviLamina/main/docs/main/contents/versions.md": {"# Supported Versions\n\n| LeviLamina | Server Version | Client Version |\n| --- | --- | --- |\n| 26.51.x | 1.26.51.1 | 1.26.51.1 |\n| 26.40.x | 1.26.40.8 | 1.26.40.5 |\n| 0.12.x | 1.20.8x | No |\n", "text/plain"},
	}
}

func TestLeviLaminaExplicitServerAndClientPairs(t *testing.T) {
	b, err := (&Fetcher{Client: &http.Client{Transport: leviFixtures()}}).levilamina(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if b.Catalog.GameID != catalog.BedrockGameID || b.Catalog.Provider != "levilamina" || b.Catalog.Coverage != "published_releases" || b.Catalog.Compatibility.Status != "partial" {
		t.Fatalf("catalog identity: %+v", b.Catalog)
	}
	if len(b.Catalog.LoaderVersions) != 3 || len(b.Sources) != 2 || len(b.Catalog.Compatibility.Pairs) != 4 {
		t.Fatalf("lost releases or sources: %+v", b)
	}
	if b.Catalog.LoaderVersions[0].ReleasedAt != "2026-09-01T00:00:00Z" {
		t.Fatalf("release date missing: %+v", b.Catalog.LoaderVersions[0])
	}
	want := map[string]string{"v26.40.2/server": "1.26.40.8", "v26.40.2/client": "1.26.40.5", "v26.51.9/server": "1.26.51.1", "v26.51.9/client": "1.26.51.1"}
	for _, pair := range b.Catalog.Compatibility.Pairs {
		key := pair.LoaderVersion + "/" + pair.Target
		if want[key] != pair.GameVersion || pair.EvidenceURL != leviVersionsURL {
			t.Fatalf("unexpected pair: %+v", pair)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing pairs: %+v", want)
	}
	if err := catalog.Validate(b); err != nil {
		t.Fatalf("invalid catalog: %v", err)
	}
}

func TestLeviLaminaDocsFailureIsProviderFailure(t *testing.T) {
	f := leviFixtures()
	delete(f, "https://raw.githubusercontent.com/LiteLDev/LeviLamina/main/docs/main/contents/versions.md")
	if _, err := (&Fetcher{Client: &http.Client{Transport: f}}).levilamina(context.Background()); err == nil {
		t.Fatal("missing compatibility source silently accepted")
	}
}

func TestLeviLaminaRejectsDuplicateTags(t *testing.T) {
	f := leviFixtures()
	f["https://api.github.com/repos/LiteLDev/LeviLamina/releases?per_page=100&page=1"] = struct{ body, contentType string }{`[{"tag_name":"v26.40.2","html_url":"https://github.com/LiteLDev/LeviLamina/releases/tag/v26.40.2","published_at":"2026-09-01T00:00:00Z"},{"tag_name":"v26.40.2","html_url":"https://github.com/LiteLDev/LeviLamina/releases/tag/v26.40.2","published_at":"2026-09-02T00:00:00Z"}]`, "application/json"}
	if _, err := (&Fetcher{Client: &http.Client{Transport: f}}).levilamina(context.Background()); err == nil {
		t.Fatal("duplicate release identity accepted")
	}
}

func TestLeviLaminaVersionSelectorsUseExactNumericBounds(t *testing.T) {
	cases := []struct {
		selector string
		version  leviVersion
		want     bool
	}{
		{"26.40.x", leviVersion{26, 40, 2}, true},
		{"26.40.x", leviVersion{26, 401, 2}, false},
		{"\\>=1.7.6 <1.8.0", leviVersion{1, 7, 6}, true},
		{"\\>=1.7.6 <1.8.0", leviVersion{1, 7, 5}, false},
		{"\\>=1.7.6 <1.8.0", leviVersion{1, 8, 0}, false},
		{"\\>=1.7.0 \\<=1.7.5", leviVersion{1, 7, 5}, true},
	}
	for _, tc := range cases {
		if got := leviSelectorMatches(tc.selector, tc.version); got != tc.want {
			t.Errorf("selector %q version %v: got %v, want %v", tc.selector, tc.version, got, tc.want)
		}
	}
}
