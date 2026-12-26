package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"nexusmc.local/nexusmeta/internal/catalog"
)

type endstoneRoundTrip func(*http.Request) (*http.Response, error)

func (fn endstoneRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestParseEndstoneSupportedVersions(t *testing.T) {
	doc := []byte("<html><table><thead><tr><th>Endstone</th><th>Released</th><th>BDS</th></tr></thead><tbody>" +
		"<tr><td data-label=\"Endstone\">0.11.14</td><td>2026-10-12</td><td data-label=\"BDS\">1.26.52</td></tr>" +
		"<tr><td>0.11.13</td><td>2026-10-06</td><td>1.26.52</td></tr></tbody></table></html>")
	got, err := parseEndstoneSupportedVersions(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["0.11.14"] != "1.26.52" || got["0.11.13"] != "1.26.52" {
		t.Fatalf("supported versions: %+v", got)
	}
}

func TestParseEndstoneSupportedVersionsRejectsAmbiguity(t *testing.T) {
	for _, doc := range []string{
		"<html><table><tr><td>0.11.14</td><td>1.26.52</td></tr></table></html>",
		"<table><thead><tr><th>Endstone</th><th>Released</th><th>BDS</th></tr></thead><tbody><tr><td>0.11.14</td><td>x</td><td>1.26.52</td></tr><tr><td>0.11.14</td><td>y</td><td>1.26.60</td></tr></tbody></table>",
	} {
		if _, err := parseEndstoneSupportedVersions([]byte(doc)); err == nil {
			t.Fatalf("ambiguous or unrecognized Endstone table accepted: %s", doc)
		}
	}
}

func TestEndstonePairsOnlyExplicitSupportEvidence(t *testing.T) {
	f := newFixtures()
	const releases = "api.github.com/repos/EndstoneMC/endstone/releases"
	f.responses[releases] = fixture{200, "application/json", "[{\"tag_name\":\"v0.11.15\",\"html_url\":\"https://github.com/EndstoneMC/endstone/releases/tag/v0.11.15\",\"prerelease\":false,\"body\":\"Added support for BDS version 1.26.60.\",\"published_at\":\"2026-10-28T00:00:00Z\"},{\"tag_name\":\"v0.11.14\",\"html_url\":\"https://github.com/EndstoneMC/endstone/releases/tag/v0.11.14\",\"prerelease\":false,\"body\":\"Python support update.\"},{\"tag_name\":\"v0.11.0\",\"html_url\":\"https://github.com/EndstoneMC/endstone/releases/tag/v0.11.0\",\"prerelease\":false,\"body\":\"No exact BDS declaration.\"}]"}
	f.responses["next.endstone.dev/docs/server/versions"] = fixture{200, "text/html", "<table><thead><tr><th>Endstone</th><th>Released</th><th>BDS</th></tr></thead><tbody><tr><td>0.11.14</td><td>2026-10-12</td><td>1.26.52</td></tr></tbody></table>"}
	b, err := (&Fetcher{Client: &http.Client{Transport: f}}).endstone(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if b.Catalog.GameID != "minecraft-bedrock" || b.Catalog.Provider != "endstone" || len(b.Catalog.LoaderVersions) != 3 || len(b.Catalog.Compatibility.Pairs) != 2 || b.Catalog.Compatibility.Status != "partial" {
		t.Fatalf("catalog: %+v", b.Catalog)
	}
	if b.Catalog.Compatibility.Pairs[0].LoaderVersion != "v0.11.15" || b.Catalog.Compatibility.Pairs[0].GameVersion != "1.26.60" || b.Catalog.Compatibility.Pairs[0].EvidenceURL != "https://api.github.com/repos/EndstoneMC/endstone/releases?per_page=100&page=1" {
		t.Fatalf("release note pair: %+v", b.Catalog.Compatibility.Pairs[0])
	}
	if b.Catalog.Compatibility.Pairs[1].LoaderVersion != "v0.11.14" || b.Catalog.Compatibility.Pairs[1].GameVersion != "1.26.52" || b.Catalog.Compatibility.Pairs[1].EvidenceURL != "https://next.endstone.dev/docs/server/versions" {
		t.Fatalf("docs pair: %+v", b.Catalog.Compatibility.Pairs[1])
	}
	if err := catalog.Validate(b); err != nil {
		t.Fatal(err)
	}
}

func TestEndstoneRejectsConflictingSupportEvidence(t *testing.T) {
	f := newFixtures()
	f.responses["api.github.com/repos/EndstoneMC/endstone/releases"] = fixture{200, "application/json", "[{\"tag_name\":\"v0.11.15\",\"html_url\":\"https://github.com/EndstoneMC/endstone/releases/tag/v0.11.15\",\"body\":\"Added support for BDS version 1.26.60.\"}]"}
	f.responses["next.endstone.dev/docs/server/versions"] = fixture{200, "text/html", "<table><thead><tr><th>Endstone</th><th>Released</th><th>BDS</th></tr></thead><tbody><tr><td>0.11.15</td><td>2026-10-28</td><td>1.26.52</td></tr></tbody></table>"}
	if _, err := (&Fetcher{Client: &http.Client{Transport: f}}).endstone(context.Background()); err == nil {
		t.Fatal("contradictory Endstone evidence accepted")
	}
}

func TestEndstonePaginatesOfficialReleases(t *testing.T) {
	calledSecondPage := false
	transport := endstoneRoundTrip(func(request *http.Request) (*http.Response, error) {
		var body []byte
		contentType := "application/json"
		switch request.URL.Host + request.URL.Path {
		case "api.github.com/repos/EndstoneMC/endstone/releases":
			page := request.URL.Query().Get("page")
			count, start := 100, 0
			if page == "2" {
				calledSecondPage = true
				count, start = 1, 100
			} else if page != "1" {
				t.Fatalf("unexpected Endstone releases page: %s", page)
			}
			entries := make([]map[string]any, count)
			for i := range entries {
				tag := fmt.Sprintf("v0.11.%d", start+i)
				entries[i] = map[string]any{"tag_name": tag, "html_url": "https://github.com/EndstoneMC/endstone/releases/tag/" + tag}
			}
			body, _ = json.Marshal(entries)
		case "next.endstone.dev/docs/server/versions":
			contentType = "text/html"
			body = []byte("<table><thead><tr><th>Endstone</th><th>Released</th><th>BDS</th></tr></thead><tbody><tr><td>0.11.100</td><td>x</td><td>1.26.60</td></tr></tbody></table>")
		default:
			t.Fatalf("unexpected Endstone URL: %s", request.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(string(body))), Request: request}, nil
	})
	b, err := (&Fetcher{Client: &http.Client{Transport: transport}}).endstone(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !calledSecondPage || len(b.Catalog.LoaderVersions) != 101 || len(b.Sources) != 3 || len(b.Catalog.Compatibility.Pairs) != 1 {
		t.Fatalf("pagination or provenance lost: sources=%d loaders=%d pairs=%d page2=%v", len(b.Sources), len(b.Catalog.LoaderVersions), len(b.Catalog.Compatibility.Pairs), calledSecondPage)
	}
}
