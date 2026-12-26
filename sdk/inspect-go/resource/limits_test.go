package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const bedrockFixture = `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Pack","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"resources","version":[1,0,0]}]}`

func TestFabricConstraintsDoNotConfuseIncompatibilities(t *testing.T) {
	r := inspectFiles(t, map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"example","version":"1","depends":{"minecraft":">=1.20"},"breaks":{"minecraft":"1.21"}}`})
	if !bytes.Contains(r.Components[0].Constraints["game_version"], []byte("1.20")) {
		t.Fatalf("required game constraint overwritten: %+v", r)
	}
}

func TestRejectWrongKnownFieldTypes(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1","environment":5}`},
		{"fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1","environment":""}`},
		{"manifest.json", strings.Replace(bedrockFixture, `"type":"resources",`, "", 1)},
		{"mcmod.info", `[{"modid":"example","name":"Legacy","version":12}]`},
	} {
		r := inspectFiles(t, map[string]string{tc.path: tc.body})
		if r.Status != "invalid" || len(r.Components) != 0 {
			t.Fatalf("bad type accepted: %+v", r)
		}
	}
}

func TestStrictDecodersDepthAndYAMLFeatures(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1","x":` + strings.Repeat("[", 60) + "0" + strings.Repeat("]", 60) + "}"},
		{"fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1"} {}`},
		{"fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1","x":"` + string([]byte{255}) + `"}`},
		{"plugin.yml", "? [complex, key]\n: value\nname: Example\nversion: '1'\nmain: a.Main"},
		{"plugin.yml", "name: !custom Example\nversion: '1'\nmain: a.Main"},
		{"plugin.yml", "name: Example\nversion: '1'\nmain: a.Main\nextra: " + strings.Repeat("[", 60) + "0" + strings.Repeat("]", 60)},
	} {
		r := inspectFiles(t, map[string]string{tc.path: tc.body})
		if r.Status != "invalid" || len(r.Components) != 0 {
			t.Fatalf("unsafe decoder feature accepted: %+v", r)
		}
	}
}

func TestNestedAndMetadataBudgets(t *testing.T) {
	inner := archive(t, map[string]string{"manifest.json": bedrockFixture})
	files := map[string]string{}
	for i := 0; i < MaxNestedPackages+1; i++ {
		files[fmt.Sprintf("pack%d.mcpack", i)] = string(inner)
	}
	assertLimit(t, files)
	files = map[string]string{}
	for i := 0; i < MaxDescriptors+1; i++ {
		files[fmt.Sprintf("pack%d/manifest.json", i)] = bedrockFixture
	}
	assertLimit(t, files)
	files = map[string]string{}
	for i := 0; i < 9; i++ {
		files[fmt.Sprintf("pack%d/manifest.json", i)] = strings.TrimSuffix(bedrockFixture, "}") + `,"padding":"` + strings.Repeat("x", (2<<20)-len(bedrockFixture)-100) + `"}`
	}
	assertLimit(t, files)
	files = map[string]string{"META-INF/mods.toml": "modLoader='javafml'\nloaderVersion='[47,)'\nlicense='MIT'\n[[mods]]\nmodId='example'\nversion='${file.jarVersion}'", "META-INF/MANIFEST.MF": strings.Repeat("x", (2<<20)+1)}
	filename := filepath.Join(t.TempDir(), "oversize.jar")
	if err := os.WriteFile(filename, archive(t, files), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(context.Background(), filename); err == nil {
		t.Fatal("oversize manifest must fail instead of silently unresolved substitution")
	}
}

func assertLimit(t *testing.T, files map[string]string) {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "budget.zip")
	if err := os.WriteFile(filename, archive(t, files), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(context.Background(), filename); !errors.Is(err, ErrLimit) {
		t.Fatalf("expected bounded resource error, got %v", err)
	}
}

func TestMixedBedrockAndUnrecognized(t *testing.T) {
	b := strings.Replace(bedrockFixture, `"modules":[`, `"modules":[{"uuid":"49052216-aa93-4670-b229-31d8426ca519","type":"data","version":[1,0,0]},`, 1)
	r := inspectFiles(t, map[string]string{"manifest.json": b})
	if len(r.Components) != 2 || r.Components[0].Kind != "behavior_pack" || r.Components[1].Kind != "resource_pack" || r.Status != "partial" {
		t.Fatalf("mixed modules not preserved: %+v", r)
	}
	r = inspectFiles(t, map[string]string{"README.txt": "not a supported package"})
	if r.Status != "unrecognized" || len(r.Components) != 0 {
		t.Fatalf("unknown package misidentified: %+v", r)
	}
	r = inspectFiles(t, map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"example","version":"1"}`, "quilt.mod.json": `{"schema_version":9}`})
	if r.Status != "partial" || len(r.Components) != 1 {
		t.Fatalf("independent descriptors lost: %+v", r)
	}
}

func TestPreservePackRangeAndQuiltExpressions(t *testing.T) {
	r := inspectFiles(t, map[string]string{"pack.mcmeta": `{"pack":{"min_format":[88,1],"max_format":88,"description":"All remaining 88 minors"}}`, "data/example/function/a.mcfunction": "say hi"})
	if string(r.Components[0].Constraints["max_format"]) != "88" || r.Status != "complete" {
		t.Fatalf("maximum minor widened or rejected: %+v", r)
	}
	r = inspectFiles(t, map[string]string{"quilt.mod.json": `{"schema_version":1,"quilt_loader":{"group":"test","id":"example","version":"1","depends":[["one",{"id":"two","versions":["1","2"],"optional":true,"unless":"skip"}]]}}`})
	var deps map[string]json.RawMessage
	if err := json.Unmarshal(r.Components[0].Dependencies, &deps); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(deps["depends"], []byte(`"optional":true`)) || !bytes.Contains(deps["depends"], []byte(`"unless":"skip"`)) {
		t.Fatalf("complex expression lost: %+v", r)
	}
}

func TestModPackContentIsExplicitlyEmbedded(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"META-INF/mods.toml":                    "modLoader='javafml'\nloaderVersion='[47,)'\nlicense='MIT'\n[[mods]]\nmodId='example'\nversion='1'\n[[dependencies.example]]\nmodId='forge'\nmandatory=true",
		"pack.mcmeta":                           `{"pack":{"pack_format":15,"description":"Mod resources"}}`,
		"data/example/function/test.mcfunction": "say hi",
		"assets/example/lang/en_us.json":        "{}",
	})
	if len(r.Components) != 3 {
		t.Fatalf("expected mod and two embedded roles: %+v", r)
	}
	for _, c := range r.Components {
		if c.Kind == "mod" {
			continue
		}
		b, _ := json.Marshal(c)
		if !bytes.Contains(b, []byte(`"scope":"embedded"`)) {
			t.Fatalf("standalone pack falsely inferred: %s", b)
		}
	}
}

func TestSerializedReportHasIndependentBudget(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 5; i++ {
		files[fmt.Sprintf("pack%d/manifest.json", i)] = strings.TrimSuffix(bedrockFixture, "}") + `,"padding":"` + strings.Repeat("x", 1<<20) + `"}`
	}
	assertLimit(t, files)
}

func TestForgeIdentityRequiresPositiveRequiredDependency(t *testing.T) {
	for _, tc := range []struct{ name, dep string }{
		{"legacy_optional_neoforge", "modId='neoforge'\nmandatory=false"},
		{"incompatible_neoforge", "modId='neoforge'\ntype='incompatible'"},
		{"optional_forge", "modId='forge'\nmandatory=false"},
		{"discouraged_forge", "modId='forge'\ntype='discouraged'"},
		{"conflicting_declaration", "modId='neoforge'\ntype='required'\nmandatory=false"},
		{"unproven_default", "modId='neoforge'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "modLoader='javafml'\nloaderVersion='[1,)'\nlicense='MIT'\n[[mods]]\nmodId='example'\nversion='1'\n[[dependencies.example]]\n" + tc.dep
			r := inspectFiles(t, map[string]string{"META-INF/mods.toml": body})
			if len(r.Components) != 1 || r.Components[0].Loader != "forge_or_neoforge" || r.Status != "partial" {
				t.Fatalf("non-positive evidence became loader identity: %+v", r)
			}
			found := false
			for _, d := range r.Diagnostics {
				if d.Code == "ambiguous_forge_loader" {
					found = true
				}
			}
			if !found || !bytes.Contains(r.Components[0].Dependencies, []byte("modId")) {
				t.Fatalf("ambiguity or original declaration lost: %+v", r)
			}
		})
	}
}

func TestDirectForgeDescriptorAndArchiveLocation(t *testing.T) {
	body := "modLoader='javafml'\nloaderVersion='[1,)'\nlicense='MIT'\n[[mods]]\nmodId='example'\nversion='1'\n[[dependencies.example]]\nmodId='forge'\nmandatory=true"
	for _, tc := range []struct{ name, loader string }{{"mods.toml", "forge"}, {"neoforge.mods.toml", "neoforge"}} {
		t.Run(tc.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(filename, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			r, err := Inspect(context.Background(), filename)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Components) != 1 || r.Components[0].Loader != tc.loader || r.Components[0].DescriptorPath != tc.name {
				t.Fatalf("direct descriptor not recognized: %+v", r)
			}
		})
	}
	for _, name := range []string{"mods.toml", "neoforge.mods.toml"} {
		r := inspectFiles(t, map[string]string{name: body})
		if r.Status != "unrecognized" || len(r.Components) != 0 {
			t.Fatalf("incorrect ZIP root metadata was accepted: %+v", r)
		}
	}
}
