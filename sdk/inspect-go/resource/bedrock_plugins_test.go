package resource

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBedrockServerPluginMetadata(t *testing.T) {
	for _, tc := range []struct{ format, source, id, version string }{
		{"nukkit", "name: Economy\nmain: example.Economy\nversion: 1.2.0\napi: [1.0.0]\ndepend: [Vault]\n", "Economy", "1.2.0"},
		{"pmmp", "name: Economy\nmain: example\\Economy\nversion: 1.3.0\napi: [5.0.0]\nsoftdepend: [FormAPI]\n", "Economy", "1.3.0"},
	} {
		value, _, err := decode("bukkit", []byte(tc.source))
		if err != nil {
			t.Fatal(err)
		}
		parts, err := parseBedrockServerPlugin(tc.format, value)
		if err != nil || len(parts) != 1 {
			t.Fatalf("%s: %v %+v", tc.format, err, parts)
		}
		part := parts[0]
		if part.GameID != "minecraft-bedrock" || part.Kind != "plugin" || part.Loader != tc.format || part.ID != tc.id || part.Version != tc.version || part.Environment != "server" || !json.Valid(part.Dependencies) || part.Constraints["api_version"] == nil {
			t.Fatalf("%s: %+v", tc.format, part)
		}
	}
	for _, bad := range []string{"name: Bad\nmain: test.Main\nversion: '1'\n", "name: Bad\nmain: test.Main\nversion: '1'\napi: [true]\n"} {
		value, _, err := decode("bukkit", []byte(bad))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseBedrockServerPlugin("nukkit", value); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestLeviLaminaLipAndLegacyClassification(t *testing.T) {
	v, err := strictJSON([]byte(`{"format":"bf45b1","id":"LegacyMoney","version":"0.22.0","platform":"server","runtime":"win-x64","dependencies":{"LeviLamina":{"version":">=26.51.0","source":"github.com/LiteLDev/LeviLamina"}},"mod":{"loader":"native","entry":"LegacyMoney.dll"}}`))
	if err != nil {
		t.Fatal(err)
	}
	kind, err := leviManifestKind(v)
	if err != nil || kind != "lip" {
		t.Fatalf("classification %s %v", kind, err)
	}
	parts, err := parseLeviLamina(v)
	if err != nil || len(parts) != 1 {
		t.Fatalf("parse %v %+v", err, parts)
	}
	c := parts[0]
	if c.GameID != "minecraft-bedrock" || c.Kind != "mod" || c.Loader != "levilamina" || c.ID != "LegacyMoney" || c.Version != "0.22.0" || c.Constraints["runtime"] == nil || !strings.Contains(string(c.Dependencies), "LeviLamina") {
		t.Fatalf("bad mod %+v", c)
	}
	old, _ := strictJSON([]byte(`{"name":"Old","version":"1.0.0","entry":"Old.dll","type":"preload-native"}`))
	if kind, err := leviManifestKind(old); err != nil || kind != "legacy" {
		t.Fatalf("legacy %s %v", kind, err)
	}
	if _, err := parseLeviLamina(old); err == nil {
		t.Fatal("silently treated old Levi manifest as current lip")
	}
	if diag, ok := leviManifestConflict(true, true); !ok || diag.Code != "legacy_manifest_precedence" {
		t.Fatalf("conflict %+v %v", diag, ok)
	}
	withoutEntry, _ := strictJSON([]byte(`{"name":"Old","version":"1.0.0"}`))
	if kind, err := leviManifestKind(withoutEntry); err != nil || kind != "legacy" {
		t.Fatalf("legacy without entry %s %v", kind, err)
	}
	optionalDep, _ := strictJSON([]byte(`{"format":"bf45b1","id":"Optional","version":"1.2.3","dependencies":{"Other":{"source":["github.com/example/Other"]}},"mod":{"loader":"native","entry":"Optional.dll"}}`))
	if _, err := parseLeviLamina(optionalDep); err != nil {
		t.Fatalf("valid optional dependency rejected: %v", err)
	}
	badPlatform, _ := strictJSON([]byte(`{"format":"bf45b1","id":"Bad","version":"1.2.3","platform":"unknown","mod":{"loader":"native","entry":"Bad.dll"}}`))
	if _, err := parseLeviLamina(badPlatform); err == nil {
		t.Fatal("invalid lip platform accepted")
	}
}

func TestEndstoneWheelMetadataAndEntryPoints(t *testing.T) {
	metadata := []byte("Metadata-Version: 2.3\nName: endstone-test\nVersion: 0.11.0\nSummary: Sample plugin\nRequires-Dist: babel\n\n")
	entry := []byte("[endstone]\ntest = endstone_test:EndstoneTest\n")
	parts, err := parseEndstoneWheel(metadata, entry)
	if err != nil || len(parts) != 1 {
		t.Fatalf("wheel %v %+v", err, parts)
	}
	c := parts[0]
	if c.GameID != "minecraft-bedrock" || c.Kind != "plugin" || c.Loader != "endstone" || c.ID != "test" || c.Version != "0.11.0" || c.Constraints["entry_point"] == nil || !strings.Contains(string(c.Dependencies), "babel") {
		t.Fatalf("component %+v", c)
	}
	if _, err := parseEndstoneWheel(metadata, []byte("[other]\ntest = x:Plugin\n")); err == nil {
		t.Fatal("missing endstone entry accepted")
	}
	if _, err := parseEndstoneWheel([]byte("Name: other\nVersion: 1\n"), entry); err == nil {
		t.Fatal("unrelated wheel accepted")
	}
	myPlugin, err := parseEndstoneWheel([]byte("Name: endstone-my-plugin\nVersion: 1.2.3\n\n"), []byte("[endstone]\nmy-plugin = endstone_my_plugin:MyPlugin\n"))
	if err != nil || len(myPlugin) != 1 || myPlugin[0].ID != "my_plugin" {
		t.Fatalf("runtime name %+v %v", myPlugin, err)
	}
	if _, err := parseEndstoneWheel([]byte("Name: endstone-my-plugin\nVersion: 1.2.3\n\n"), []byte("[endstone]\nmy_plugin = endstone_my_plugin:MyPlugin\n")); err == nil {
		t.Fatal("mismatched entry name accepted")
	}
}
