package nexusmeta_test

import (
	"context"
	nexusmeta "github.com/NexusMC-CN/nexusmeta/sdk/go"
	"strings"
	"testing"
)

// Catches case-insensitive struct decoding changing an incomplete compatibility
// claim into a complete one, including aliases below slices and map values.
func TestCatalogRejectsControlledFieldAliases(t *testing.T) {
	base := `{"schemaVersion":1,"gameId":"minecraft-java","provider":"quilt","gameVersions":[{"id":"1.20.1","type":"release"},{"id":"1.19.4","type":"release"}],"loaderVersions":[{"id":"quilt-1"}],"compatibility":{"status":"partial","pairs":[]}}`
	for _, test := range []struct{ name, before, after string }{
		{"compatibility-status", `"status":"partial"`, `"status":"partial","Status":"known"`},
		{"compatibility-status-only-alias", `"status":"partial"`, `"Status":"known"`},
		{"compatibility-object", `"compatibility":{"status":"partial","pairs":[]}`, `"compatibility":{"status":"partial","pairs":[]},"Compatibility":{"status":"known","pairs":[]}`},
		{"game-version-id", `"id":"1.20.1"`, `"id":"wrong","ID":"1.20.1"`},
		{"loader-version-id", `"id":"quilt-1"`, `"id":"wrong","ID":"quilt-1"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := []byte(strings.Replace(base, test.before, test.after, 1))
			f := snapshotFixture("catalogs/quilt.json", body)
			f.manifest["files"].([]any)[0].(map[string]any)["provider"] = "quilt"
			f.publish(map[string][]byte{"catalogs/quilt.json": body})
			catalog, err := open(t, f).Catalog(context.Background(), "quilt")
			if err == nil {
				t.Fatalf("controlled field alias accepted, missing pair = %s", catalog.CheckPair("1.19.4", "quilt-1"))
			}
		})
	}
}

func TestCatalogKeepsGenuinelyUnknownFields(t *testing.T) {
	c := catalogBody("partial")
	c["future"] = map[string]any{"status": "partial", "Status": "known"}
	c["compatibility"].(map[string]any)["future"] = map[string]any{"status": "partial", "Status": "known"}
	body := encode(c)
	f := snapshotFixture("catalogs/quilt.json", body)
	f.manifest["files"].([]any)[0].(map[string]any)["provider"] = "quilt"
	f.publish(map[string][]byte{"catalogs/quilt.json": body})
	catalog, err := open(t, f).Catalog(context.Background(), "quilt")
	if err != nil {
		t.Fatal(err)
	}
	if got := catalog.CheckPair("1.19.4", "quilt-1"); got != nexusmeta.Unknown {
		t.Fatalf("unknown fields changed compatibility: %s", got)
	}
}

func TestCatalogHistoricalSourceProvenanceIsValidated(t *testing.T) {
	good := strings.Repeat("a", 64)
	for _, field := range []string{"gameVersions", "loaderVersions"} {
		c := catalogBody("partial")
		c[field].([]any)[0].(map[string]any)["historicalSourceSnapshotId"] = good
		body := encode(c)
		f := snapshotFixture("catalogs/quilt.json", body)
		f.manifest["files"].([]any)[0].(map[string]any)["provider"] = "quilt"
		f.publish(map[string][]byte{"catalogs/quilt.json": body})
		got, err := open(t, f).Catalog(context.Background(), "quilt")
		if err != nil {
			t.Fatal(err)
		}
		if field == "gameVersions" && got.GameVersions[0].HistoricalSourceSnapshotID != good {
			t.Fatal("historical game source dropped")
		}
		if field == "loaderVersions" && got.LoaderVersions[0].HistoricalSourceSnapshotID != good {
			t.Fatal("historical loader source dropped")
		}
		for _, bad := range []string{"bad", strings.Repeat("A", 64), strings.Repeat("f", 63)} {
			c := catalogBody("partial")
			c[field].([]any)[0].(map[string]any)["historicalSourceSnapshotId"] = bad
			body := encode(c)
			f := snapshotFixture("catalogs/quilt.json", body)
			f.manifest["files"].([]any)[0].(map[string]any)["provider"] = "quilt"
			f.publish(map[string][]byte{"catalogs/quilt.json": body})
			if _, err := open(t, f).Catalog(context.Background(), "quilt"); err == nil {
				t.Fatalf("accepted malformed %s source %q", field, bad)
			}
		}
	}
}

func catalogBody(status string) map[string]any {
	pairs := []any{}
	if status != "unknown" {
		pairs = append(pairs, map[string]any{"gameVersion": "1.20.1", "loaderVersion": "quilt-1", "evidenceUrl": "https://example.org/quilt"})
	}
	return map[string]any{"schemaVersion": 1, "gameId": "minecraft-java", "provider": "quilt", "gameVersions": []any{map[string]any{"id": "1.20.1", "type": "release"}, map[string]any{"id": "1.19.4", "type": "release"}}, "loaderVersions": []any{map[string]any{"id": "quilt-1", "stable": true}}, "compatibility": map[string]any{"status": status, "pairs": pairs}}
}

// Catches inventing support from independent game and loader version lists,
// and inventing negative evidence from an incomplete catalog.
func TestCatalogPairStates(t *testing.T) {
	for _, status := range []string{"known", "partial", "unknown"} {
		t.Run(status, func(t *testing.T) {
			f := snapshotFixture("catalogs/quilt.json", encode(catalogBody(status)))
			f.manifest["files"].([]any)[0].(map[string]any)["provider"] = "quilt"
			f.publish(map[string][]byte{"catalogs/quilt.json": encode(catalogBody(status))})
			c, e := open(t, f).Catalog(context.Background(), "quilt")
			if e != nil {
				t.Fatal(e)
			}
			want := nexusmeta.Unknown
			if status == "known" {
				want = nexusmeta.Unsupported
			}
			if got := c.CheckPair("1.19.4", "quilt-1"); got != want {
				t.Fatalf("missing pair: %s", got)
			}
			if status != "unknown" && c.CheckPair("1.20.1", "quilt-1") != nexusmeta.Supported {
				t.Fatal("explicit pair lost")
			}
		})
	}
}

func TestCatalogRejectsAmbiguousStructure(t *testing.T) {
	for _, kind := range []string{"provider", "game", "schema", "duplicate-game", "duplicate-loader", "missing-reference", "duplicate-pair", "unknown-pair", "bad-status", "manifest-provider"} {
		t.Run(kind, func(t *testing.T) {
			c := catalogBody("partial")
			pair := c["compatibility"].(map[string]any)["pairs"].([]any)[0].(map[string]any)
			switch kind {
			case "provider":
				c["provider"] = "fabric"
			case "game":
				c["gameId"] = "other-game"
			case "schema":
				c["schemaVersion"] = 2
			case "duplicate-game":
				c["gameVersions"] = append(c["gameVersions"].([]any), map[string]any{"id": "1.20.1"})
			case "duplicate-loader":
				c["loaderVersions"] = append(c["loaderVersions"].([]any), map[string]any{"id": "quilt-1"})
			case "missing-reference":
				pair["gameVersion"] = "1.18"
			case "duplicate-pair":
				c["compatibility"].(map[string]any)["pairs"] = []any{pair, pair}
			case "unknown-pair":
				c["compatibility"].(map[string]any)["status"] = "unknown"
			case "bad-status":
				c["compatibility"].(map[string]any)["status"] = "complete"
			}
			f := snapshotFixture("catalogs/quilt.json", encode(c))
			if kind != "manifest-provider" {
				f.manifest["files"].([]any)[0].(map[string]any)["provider"] = "quilt"
			}
			f.publish(map[string][]byte{"catalogs/quilt.json": encode(c)})
			if _, e := open(t, f).Catalog(context.Background(), "quilt"); e == nil {
				t.Fatal("invalid catalog accepted")
			}
		})
	}
}
