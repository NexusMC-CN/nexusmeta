package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

func TestInertOfficialTextSources(t *testing.T) {
	for _, tc := range []struct{ mime, body string }{
		{"text/html", "<!doctype html><html><body><table><tr><td>1.26.0</td></tr></table></body></html>"},
		{"text/plain", "# Supported Versions\n\n| Loader | Bedrock |\n| --- | --- |\n"},
	} {
		t.Run(tc.mime, func(t *testing.T) {
			kind, err := sourceType([]byte(tc.body), tc.mime)
			if err != nil || kind != "text/plain" {
				t.Fatalf("text source was not made inert: %q %v", kind, err)
			}
		})
	}
	for _, body := range []string{"<html>\x00</html>", "<html>\xff</html>", strings.Repeat("a", 16<<20+1)} {
		if _, err := sourceType([]byte(body), "text/html"); err == nil {
			t.Fatal("invalid text source accepted")
		}
	}
	if _, err := sourceType([]byte(`{"not":"html"}`), "text/html"); err == nil {
		t.Fatal("JSON falsely accepted as HTML source")
	}
}

func TestPublishedEndstoneHTMLSourceIsServedAsPlainText(t *testing.T) {
	now := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	sourceURL := "https://next.endstone.dev/docs/server/versions"
	content := []byte("<!doctype html><html><body>Endstone versions</body></html>")
	bundle := catalog.Bundle{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.BedrockGameID, Provider: "endstone", Coverage: "published_releases", GameVersions: []catalog.GameVersion{{ID: "1.26.60"}}, LoaderVersions: []catalog.LoaderVersion{{ID: "v0.11.15"}}, Compatibility: catalog.Compatibility{Status: "partial", Pairs: []catalog.Pair{{GameVersion: "1.26.60", LoaderVersion: "v0.11.15", Target: "server", EvidenceURL: sourceURL}}}}, Sources: []catalog.Source{{URL: sourceURL, ContentType: "text/html", SHA256: fmt.Sprintf("%x", sha256.Sum256(content)), Body: content, FetchedAt: now}}}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := s.Publish(t.Context(), []catalog.Bundle{bundle}, now)
	if err != nil {
		t.Fatal(err)
	}
	got, mime, err := s.ReadPublic("/v1/snapshots/" + idx.SnapshotID + "/sources/endstone/0.txt")
	if err != nil || mime != "text/plain" || string(got) != string(content) {
		t.Fatalf("raw source not safely retained: %q %q %v", mime, got, err)
	}
	manifestBody, _, err := s.ReadPublic(idx.ManifestURL)
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		t.Fatal(err)
	}
	for _, file := range manifest.Files {
		if file.Path == "sources/endstone/0.txt" {
			if file.Source == nil || file.Source.URL != sourceURL || file.Source.ContentType != "text/html" {
				t.Fatalf("HTML source provenance lost: %+v", file)
			}
			return
		}
	}
	t.Fatal("source missing from manifest")
}

func TestBedrockObservedHistoryHasProvenance(t *testing.T) {
	now := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	makeBundle := func(version string) catalog.Bundle {
		body := []byte(`{"result":{"links":[]}}`)
		return catalog.Bundle{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.BedrockGameID, Provider: "bedrock-server", Coverage: "current_only", GameVersions: []catalog.GameVersion{{ID: version, Downloads: []catalog.GameDownload{{Channel: "release", Platform: "linux", URL: "https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-" + version + ".zip"}}}}, Compatibility: catalog.Compatibility{Status: "unknown"}}, Sources: []catalog.Source{{URL: "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links", ContentType: "application/json", Body: body, SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), FetchedAt: now}}}
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.Publish(t.Context(), []catalog.Bundle{makeBundle("1.26.50.1")}, now)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := s.Publish(t.Context(), []catalog.Bundle{makeBundle("1.26.60.5")}, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := s.ReadPublic("/v1/snapshots/" + latest.SnapshotID + "/catalogs/bedrock-server.json")
	if err != nil {
		t.Fatal(err)
	}
	var current catalog.Catalog
	if err := json.Unmarshal(body, &current); err != nil {
		t.Fatal(err)
	}
	if current.Coverage != "observed_history" || len(current.GameVersions) != 2 || current.GameVersions[1].HistoricalSourceSnapshotID != old.SnapshotID {
		t.Fatalf("historical Bedrock observation not distinguished: %+v", current)
	}
}

func TestJavaAndBedrockProvidersShareOneVerifiedSnapshot(t *testing.T) {
	now := time.Now().UTC()
	bundles := make([]catalog.Bundle, 0, 8)
	for _, provider := range []string{"minecraft", "fabric", "quilt", "forge", "neoforge"} {
		bundles = append(bundles, partialBundle(provider, "1.21", now))
	}
	makeSource := func(provider string) catalog.Source {
		body := []byte(`{"version":"1.26"}`)
		return catalog.Source{URL: "https://example.com/" + provider + "/releases.json", ContentType: "application/json", Body: body, SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), FetchedAt: now}
	}
	bundles = append(bundles, catalog.Bundle{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.BedrockGameID, Provider: "bedrock-server", Coverage: "current_only", GameVersions: []catalog.GameVersion{{ID: "1.26.60.5", Downloads: []catalog.GameDownload{{Channel: "release", Platform: "linux", URL: "https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.60.5.zip"}}}}, Compatibility: catalog.Compatibility{Status: "unknown"}}, Sources: []catalog.Source{makeSource("bedrock-server")}})
	for _, provider := range []string{"endstone", "levilamina"} {
		bundles = append(bundles, catalog.Bundle{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.BedrockGameID, Provider: provider, Coverage: "published_releases", LoaderVersions: []catalog.LoaderVersion{{ID: "v1.0.0", URL: "https://github.com/example/" + provider + "/releases/tag/v1.0.0", ReleasedAt: now.Format(time.RFC3339)}}, Compatibility: catalog.Compatibility{Status: "partial"}}, Sources: []catalog.Source{makeSource(provider)}})
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := s.Publish(t.Context(), bundles, now)
	if err != nil {
		t.Fatal(err)
	}
	manifestBody, _, err := s.ReadPublic(idx.ManifestURL)
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Providers) != 8 || manifest.CatalogRefresh == nil || len(manifest.CatalogRefresh.SelectedProviders) != 8 {
		t.Fatalf("mixed edition publication lost providers: %+v", manifest)
	}
	status := s.Status(now)
	if !status.Ready || status.Partial || status.Stale {
		t.Fatalf("all-refreshed snapshot mislabeled: %+v", status)
	}
}

func TestPartialBedrockRefreshRetainsUnselectedJavaCatalog(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.Publish(t.Context(), []catalog.Bundle{partialBundle("minecraft", "1.21", now.Add(-time.Hour))}, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"result":{"links":[]}}`)
	bedrock := catalog.Bundle{
		Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.BedrockGameID, Provider: "bedrock-server", Coverage: "current_only", GameVersions: []catalog.GameVersion{{ID: "1.26.60.5", Downloads: []catalog.GameDownload{{Channel: "release", Platform: "linux", URL: "https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.60.5.zip"}}}}, Compatibility: catalog.Compatibility{Status: "unknown"}},
		Sources: []catalog.Source{{URL: "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links", ContentType: "application/json", Body: body, SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), FetchedAt: now}},
	}
	result, err := s.SynchronizePartial(t.Context(), []string{"bedrock-server"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		return bedrock, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Updated) != 1 || result.Updated[0] != "bedrock-server" || len(result.Failed) != 0 {
		t.Fatalf("wrong selected refresh result: %+v", result)
	}
	manifestBody, _, err := s.ReadPublic(result.Index.ManifestURL)
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		t.Fatal(err)
	}
	states := map[string]ProviderStatus{}
	for _, status := range manifest.Providers {
		states[status.Provider] = status
	}
	if len(states) != 2 || states["minecraft"].State != "untouched" || states["minecraft"].OriginSnapshotID != old.SnapshotID || states["bedrock-server"].State != "refreshed" || manifest.CatalogRefresh == nil || len(manifest.CatalogRefresh.SelectedProviders) != 1 || manifest.CatalogRefresh.SelectedProviders[0] != "bedrock-server" {
		t.Fatalf("mixed edition provenance missing: %+v", manifest)
	}
	status := s.Status(now)
	if !status.Ready || !status.Partial || !status.Stale {
		t.Fatalf("mixed edition state hidden: %+v", status)
	}
	for _, provider := range []string{"minecraft", "bedrock-server"} {
		if _, _, err := s.ReadPublic("/v1/snapshots/" + result.Index.SnapshotID + "/catalogs/" + provider + ".json"); err != nil {
			t.Fatalf("%s catalog absent: %v", provider, err)
		}
	}
}
