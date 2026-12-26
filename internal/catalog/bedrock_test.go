package catalog

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"
)

func bedrockSource(url string) Source {
	body := []byte(`{"verified":true}`)
	return Source{URL: url, ContentType: "application/json", SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), Body: body, FetchedAt: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}
}

func TestBedrockCatalogRequiresExplicitScopedDownloads(t *testing.T) {
	source := bedrockSource("https://net-secondary.web.minecraft-services.net/api/v1.0/download/links")
	base := Bundle{Catalog: Catalog{SchemaVersion: SchemaVersion, GameID: BedrockGameID, Provider: "bedrock-server", Coverage: "current_only", GameVersions: []GameVersion{{ID: "1.26.60.5", Downloads: []GameDownload{{Channel: "release", Platform: "windows", URL: "https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.60.5.zip"}, {Channel: "release", Platform: "linux", URL: "https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.60.5.zip"}}}}, Compatibility: Compatibility{Status: "unknown"}}, Sources: []Source{source}}
	if err := Validate(base); err != nil {
		t.Fatalf("valid Bedrock server directory rejected: %v", err)
	}
	tests := []struct {
		name string
		edit func(*Bundle)
	}{
		{"Java ID", func(b *Bundle) { b.Catalog.GameID = GameID }},
		{"Java provider", func(b *Bundle) { b.Catalog.Provider = "minecraft" }},
		{"unspecified coverage", func(b *Bundle) { b.Catalog.Coverage = "" }},
		{"duplicate channel platform", func(b *Bundle) {
			b.Catalog.GameVersions[0].Downloads = append(b.Catalog.GameVersions[0].Downloads, b.Catalog.GameVersions[0].Downloads[0])
		}},
		{"unsupported platform", func(b *Bundle) { b.Catalog.GameVersions[0].Downloads[0].Platform = "android" }},
		{"unsafe URL", func(b *Bundle) { b.Catalog.GameVersions[0].Downloads[0].URL = "http://example.com/server.zip" }},
		{"trailing empty query", func(b *Bundle) { b.Catalog.GameVersions[0].Downloads[0].URL += "?" }},
		{"missing downloads", func(b *Bundle) { b.Catalog.GameVersions[0].Downloads = nil }},
		{"inferred compatibility", func(b *Bundle) { b.Catalog.Compatibility.Status = "known" }},
		{"invented Bedrock type", func(b *Bundle) { b.Catalog.GameVersions[0].Type = "snapshot" }},
		{"wrong version URL", func(b *Bundle) {
			b.Catalog.GameVersions[0].Downloads[0].URL = "https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.50.1.zip"
		}},
		{"wrong platform URL", func(b *Bundle) {
			b.Catalog.GameVersions[0].Downloads[0].URL = "https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.60.5.zip"
		}},
		{"untrusted download host", func(b *Bundle) {
			b.Catalog.GameVersions[0].Downloads[0].URL = "https://example.com/bedrock-server-1.26.60.5.zip"
		}},
		{"current-only marked historical", func(b *Bundle) {
			b.Catalog.GameVersions[0].HistoricalSourceSnapshotID = fmt.Sprintf("%x", sha256.Sum256([]byte("old")))
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := base
			b.Catalog.GameVersions = append([]GameVersion(nil), base.Catalog.GameVersions...)
			b.Catalog.GameVersions[0].Downloads = append([]GameDownload(nil), base.Catalog.GameVersions[0].Downloads...)
			tc.edit(&b)
			if err := Validate(b); err == nil {
				t.Fatal("invalid Bedrock directory accepted")
			}
		})
	}
}

func TestBedrockCompatibilityPairsAreTargetSpecific(t *testing.T) {
	source := bedrockSource("https://docs.levimc.org/LeviLamina/versions/")
	b := Bundle{Catalog: Catalog{SchemaVersion: SchemaVersion, GameID: BedrockGameID, Provider: "levilamina", Coverage: "published_releases", GameVersions: []GameVersion{{ID: "1.26.51.1"}}, LoaderVersions: []LoaderVersion{{ID: "v26.51.9", URL: "https://github.com/LiteLDev/LeviLamina/releases/tag/v26.51.9", ReleasedAt: "2026-10-31T00:00:00Z"}}, Compatibility: Compatibility{Status: "partial", Pairs: []Pair{{GameVersion: "1.26.51.1", LoaderVersion: "v26.51.9", Target: "server", EvidenceURL: source.URL}, {GameVersion: "1.26.51.1", LoaderVersion: "v26.51.9", Target: "client", EvidenceURL: source.URL}}}}, Sources: []Source{source}}
	if err := Validate(b); err != nil {
		t.Fatalf("distinct target pairs rejected: %v", err)
	}
	b.Catalog.Compatibility.Pairs[1].Target = "server"
	if err := Validate(b); err == nil {
		t.Fatal("duplicate target pair accepted")
	}
	b.Catalog.Compatibility.Pairs[1].Target = "proxy"
	if err := Validate(b); err == nil {
		t.Fatal("unsupported Bedrock target accepted")
	}
	b.Catalog.Compatibility.Pairs[1].Target = "client"
	b.Catalog.Compatibility.Status = "known"
	if err := Validate(b); err == nil {
		t.Fatal("complete Bedrock compatibility claim accepted")
	}
}
