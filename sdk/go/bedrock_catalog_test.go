package nexusmeta_test

import (
	"context"
	nexusmeta "github.com/NexusMC-CN/nexusmeta/sdk/go"
	"strings"
	"testing"
)

func readBedrockCatalog(t *testing.T, provider string, body map[string]any) (nexusmeta.Catalog, error) {
	t.Helper()
	path := "catalogs/" + provider + ".json"
	f := snapshotFixture(path, encode(body))
	f.manifest["files"].([]any)[0].(map[string]any)["provider"] = provider
	f.publish(map[string][]byte{path: encode(body)})
	return open(t, f).Catalog(context.Background(), provider)
}

func bedrockServerCatalog() map[string]any {
	return map[string]any{
		"schemaVersion": 1, "gameId": "minecraft-bedrock", "provider": "bedrock-server", "coverage": "current_only",
		"gameVersions": []any{map[string]any{"id": "1.26.61.1", "downloads": []any{
			map[string]any{"channel": "release", "platform": "windows", "url": "https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"},
			map[string]any{"channel": "release", "platform": "linux", "url": "https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.61.1.zip"},
		}}},
		"loaderVersions": []any{}, "compatibility": map[string]any{"status": "unknown", "pairs": []any{}},
	}
}

func bedrockLoaderCatalog(provider string) map[string]any {
	return map[string]any{
		"schemaVersion": 1, "gameId": "minecraft-bedrock", "provider": provider, "coverage": "published_releases",
		"gameVersions":   []any{map[string]any{"id": "1.26.60"}},
		"loaderVersions": []any{map[string]any{"id": "0.11.15", "releasedAt": "2026-10-28T00:00:00Z", "url": "https://github.com/EndstoneMC/endstone/releases/tag/v0.11.15"}},
		"compatibility":  map[string]any{"status": "partial", "pairs": []any{map[string]any{"gameVersion": "1.26.60", "loaderVersion": "0.11.15", "target": "server", "evidenceUrl": "https://github.com/EndstoneMC/endstone/releases/tag/v0.11.15"}}},
	}
}

func TestBedrockServerCatalogPreservesCurrentDownloads(t *testing.T) {
	c, err := readBedrockCatalog(t, "bedrock-server", bedrockServerCatalog())
	if err != nil {
		t.Fatal(err)
	}
	if c.Coverage != "current_only" || len(c.GameVersions) != 1 || len(c.GameVersions[0].Downloads) != 2 {
		t.Fatalf("current Bedrock downloads lost: %+v", c)
	}
	if c.GameVersions[0].Downloads[0].Channel != "release" || c.GameVersions[0].Downloads[0].Platform != "windows" {
		t.Fatalf("distribution target lost: %+v", c.GameVersions[0].Downloads)
	}
}

func TestBedrockLoaderChecksRequireTarget(t *testing.T) {
	for _, provider := range []string{"endstone", "levilamina"} {
		t.Run(provider, func(t *testing.T) {
			c, err := readBedrockCatalog(t, provider, bedrockLoaderCatalog(provider))
			if err != nil {
				t.Fatal(err)
			}
			if c.Coverage != "published_releases" || c.LoaderVersions[0].ReleasedAt != "2026-10-28T00:00:00Z" || c.Compatibility.Pairs[0].Target != "server" {
				t.Fatalf("Bedrock release evidence lost: %+v", c)
			}
			if got := c.CheckPair("1.26.60", "0.11.15"); got != nexusmeta.Unknown {
				t.Fatalf("targetless Bedrock pair reported %s", got)
			}
			if got := c.CheckPairForTarget("1.26.60", "0.11.15", "server"); got != nexusmeta.Supported {
				t.Fatalf("server pair reported %s", got)
			}
			if got := c.CheckPairForTarget("1.26.60", "0.11.15", "client"); got != nexusmeta.Unknown {
				t.Fatalf("unlisted client pair reported %s", got)
			}
		})
	}
}

func TestLeviLaminaKeepsDifferentClientAndServerVersions(t *testing.T) {
	c := bedrockLoaderCatalog("levilamina")
	c["gameVersions"] = []any{map[string]any{"id": "1.26.40.8"}, map[string]any{"id": "1.26.40.5"}}
	c["loaderVersions"] = []any{map[string]any{"id": "26.40.3", "releasedAt": "2026-10-01T00:00:00Z"}}
	c["compatibility"] = map[string]any{"status": "partial", "pairs": []any{
		map[string]any{"gameVersion": "1.26.40.8", "loaderVersion": "26.40.3", "target": "server", "evidenceUrl": "https://docs.levimc.org/LeviLamina/versions/"},
		map[string]any{"gameVersion": "1.26.40.5", "loaderVersion": "26.40.3", "target": "client", "evidenceUrl": "https://docs.levimc.org/LeviLamina/versions/"},
	}}
	got, err := readBedrockCatalog(t, "levilamina", c)
	if err != nil {
		t.Fatal(err)
	}
	if got.CheckPairForTarget("1.26.40.8", "26.40.3", "server") != nexusmeta.Supported || got.CheckPairForTarget("1.26.40.5", "26.40.3", "client") != nexusmeta.Supported {
		t.Fatal("explicit target-specific pairing lost")
	}
	if got.CheckPairForTarget("1.26.40.8", "26.40.3", "client") != nexusmeta.Unknown || got.CheckPair("1.26.40.8", "26.40.3") != nexusmeta.Unknown {
		t.Fatal("target-specific pairing leaked to another target")
	}
}

func TestBedrockCatalogRejectsAmbiguousDeclarations(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"wrong game":          func(c map[string]any) { c["gameId"] = "minecraft-java" },
		"missing coverage":    func(c map[string]any) { delete(c, "coverage") },
		"unknown coverage":    func(c map[string]any) { c["coverage"] = "complete" },
		"known compatibility": func(c map[string]any) { c["compatibility"].(map[string]any)["status"] = "known" },
		"Java version type":   func(c map[string]any) { c["gameVersions"].([]any)[0].(map[string]any)["type"] = "release" },
		"current-only historical marker": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["historicalSourceSnapshotId"] = strings.Repeat("a", 64)
		},
		"missing downloads": func(c map[string]any) { c["gameVersions"].([]any)[0].(map[string]any)["downloads"] = []any{} },
		"duplicate distribution": func(c map[string]any) {
			downloads := c["gameVersions"].([]any)[0].(map[string]any)["downloads"].([]any)
			c["gameVersions"].([]any)[0].(map[string]any)["downloads"] = append(downloads, downloads[0])
		},
		"invalid channel": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["downloads"].([]any)[0].(map[string]any)["channel"] = "stable"
		},
		"untrusted download": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["downloads"].([]any)[0].(map[string]any)["url"] = "https://example.com/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"
		},
		"wrong download version": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["downloads"].([]any)[0].(map[string]any)["url"] = "https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.60.1.zip"
		},
		"wrong download platform": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["downloads"].([]any)[0].(map[string]any)["url"] = "https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.61.1.zip"
		},
		"wrong download channel": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["downloads"].([]any)[0].(map[string]any)["channel"] = "preview"
		},
		"download query": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["downloads"].([]any)[0].(map[string]any)["url"] = "https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip?override=1"
		},
		"uppercase alias": func(c map[string]any) { c["Coverage"] = "current_only" },
	} {
		t.Run(name, func(t *testing.T) {
			c := bedrockServerCatalog()
			mutate(c)
			if _, err := readBedrockCatalog(t, "bedrock-server", c); err == nil {
				t.Fatal("accepted invalid Bedrock server catalog")
			}
		})
	}
	for name, mutate := range map[string]func(map[string]any){
		"known compatibility": func(c map[string]any) { c["compatibility"].(map[string]any)["status"] = "known" },
		"Java version type":   func(c map[string]any) { c["gameVersions"].([]any)[0].(map[string]any)["type"] = "release" },
		"missing target": func(c map[string]any) {
			delete(c["compatibility"].(map[string]any)["pairs"].([]any)[0].(map[string]any), "target")
		},
		"invalid target": func(c map[string]any) {
			c["compatibility"].(map[string]any)["pairs"].([]any)[0].(map[string]any)["target"] = "both"
		},
		"bad released time": func(c map[string]any) { c["loaderVersions"].([]any)[0].(map[string]any)["releasedAt"] = "yesterday" },
		"client Endstone pair": func(c map[string]any) {
			c["compatibility"].(map[string]any)["pairs"].([]any)[0].(map[string]any)["target"] = "client"
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := bedrockLoaderCatalog("endstone")
			mutate(c)
			if _, err := readBedrockCatalog(t, "endstone", c); err == nil {
				t.Fatal("accepted invalid Endstone catalog")
			}
		})
	}
}

func TestJavaPairCheckKeepsLegacySemantics(t *testing.T) {
	c := catalogBody("known")
	got, err := readBedrockCatalog(t, "quilt", c)
	if err != nil {
		t.Fatal(err)
	}
	if got.CheckPair("1.20.1", "quilt-1") != nexusmeta.Supported || got.CheckPair("1.19.4", "quilt-1") != nexusmeta.Unsupported {
		t.Fatal("Java pair semantics changed")
	}
	if got.CheckPairForTarget("1.20.1", "quilt-1", "server") != nexusmeta.Unknown {
		t.Fatal("Java pair falsely acquired a target claim")
	}
}

func TestBedrockObservedHistoryRetainsOrigin(t *testing.T) {
	c := bedrockServerCatalog()
	c["coverage"] = "observed_history"
	c["gameVersions"].([]any)[0].(map[string]any)["historicalSourceSnapshotId"] = strings.Repeat("a", 64)
	got, err := readBedrockCatalog(t, "bedrock-server", c)
	if err != nil {
		t.Fatal(err)
	}
	if got.GameVersions[0].HistoricalSourceSnapshotID != strings.Repeat("a", 64) {
		t.Fatal("observed history origin lost")
	}
}

func TestJavaLatestAndComplianceLevelRemainAvailable(t *testing.T) {
	c := catalogBody("partial")
	c["provider"] = "minecraft"
	c["latest"] = map[string]any{"release": "1.20.1", "snapshot": "23w14a"}
	games := c["gameVersions"].([]any)
	games[0].(map[string]any)["complianceLevel"] = 1
	games[1].(map[string]any)["id"] = "23w14a"
	games[1].(map[string]any)["type"] = "snapshot"
	games[1].(map[string]any)["complianceLevel"] = 0
	c["loaderVersions"] = []any{}
	c["compatibility"] = map[string]any{"status": "unknown", "pairs": []any{}}
	got, err := readBedrockCatalog(t, "minecraft", c)
	if err != nil {
		t.Fatal(err)
	}
	if got.Latest == nil || got.Latest.Release != "1.20.1" || got.Latest.Snapshot != "23w14a" || got.GameVersions[0].ComplianceLevel == nil || *got.GameVersions[0].ComplianceLevel != 1 || got.GameVersions[1].ComplianceLevel == nil || *got.GameVersions[1].ComplianceLevel != 0 {
		t.Fatalf("official Java fields lost: %+v", got)
	}
	for name, mutate := range map[string]func(map[string]any){
		"historical latest": func(c map[string]any) {
			c["gameVersions"].([]any)[0].(map[string]any)["historicalSourceSnapshotId"] = strings.Repeat("a", 64)
		},
		"wrong latest type": func(c map[string]any) { c["latest"].(map[string]any)["release"] = "23w14a" },
		"non-Mojang latest": func(c map[string]any) { c["provider"] = "quilt" },
	} {
		t.Run(name, func(t *testing.T) {
			other := catalogBody("partial")
			other["provider"] = "minecraft"
			other["latest"] = map[string]any{"release": "1.20.1", "snapshot": "23w14a"}
			other["gameVersions"].([]any)[1].(map[string]any)["id"] = "23w14a"
			other["gameVersions"].([]any)[1].(map[string]any)["type"] = "snapshot"
			other["loaderVersions"] = []any{}
			other["compatibility"] = map[string]any{"status": "unknown", "pairs": []any{}}
			mutate(other)
			provider := other["provider"].(string)
			if _, err := readBedrockCatalog(t, provider, other); err == nil {
				t.Fatal("accepted invalid Java latest")
			}
		})
	}
}

func TestManifestAcceptsAllEightCatalogProviderStates(t *testing.T) {
	providers := []any{}
	for _, name := range []string{"minecraft", "fabric", "quilt", "forge", "neoforge", "bedrock-server", "endstone", "levilamina"} {
		providers = append(providers, map[string]any{"provider": name, "state": "missing"})
	}
	f := snapshotFixture("catalogs/minecraft.json", []byte(`{}`))
	f.manifest["providers"] = providers
	f.publish(map[string][]byte{"catalogs/minecraft.json": []byte(`{}`)})
	if got := open(t, f).Manifest(); len(got.Providers) != 8 {
		t.Fatalf("provider states lost: %+v", got.Providers)
	}
}
