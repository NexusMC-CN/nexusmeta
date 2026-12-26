package resource

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func inspectFiles(t *testing.T, files map[string]string) Report {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sample.jar")
	if err := os.WriteFile(p, archive(t, files), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Inspect(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if r.SchemaVersion != 1 || r.DocumentType != "resource_report" || len(r.InputSHA256) != 64 || r.InputSize <= 0 {
		t.Fatalf("bad envelope: %#v", r)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(b, &envelope); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), filepath.Dir(p)) || envelope["schemaVersion"] != nil {
		t.Fatalf("leaked path or envelope casing: %s", b)
	}
	return r
}

func TestDescriptorFamilies(t *testing.T) {
	tests := []struct{ name, path, body, loader, kind, id, version string }{
		{"fabric", "fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1.0","name":"Example","environment":"client","depends":{"minecraft":[">=1.20","1.19.4"],"java":">=17"}}`, "fabric", "mod", "example", "1.0"},
		{"fabric_legacy", "fabric.mod.json", `{"id":"legacy","version":"0.2","name":"Old","requires":{"minecraft":"1.14"},"side":"server"}`, "fabric", "mod", "legacy", "0.2"},
		{"quilt", "quilt.mod.json", `{"schema_version":1,"quilt_loader":{"group":"test.example","id":"example","version":"1.2","metadata":{"name":"Quilt Example"},"depends":[{"id":"minecraft","versions":{"all":[">=1.19",{"any":["<1.21","1.22"]}]},"unless":"bypass"}]},"minecraft":{"environment":"dedicated_server"}}`, "quilt", "mod", "example", "1.2"},
		{"forge", "META-INF/mods.toml", "modLoader=\"javafml\"\nloaderVersion=\"[47,)\"\nlicense=\"MIT\"\n[[mods]]\nmodId=\"example\"\nversion=\"1.3\"\ndisplayName=\"Forge Example\"\n[[dependencies.example]]\nmodId=\"forge\"\nmandatory=true\nversionRange=\"[47,)\"\nordering=\"NONE\"\nside=\"BOTH\"", "forge", "mod", "example", "1.3"},
		{"neoforge", "META-INF/neoforge.mods.toml", "license=\"MIT\"\n[[mods]]\nmodId=\"example\"\nversion=\"1.4\"\n[[dependencies.example]]\nmodId=\"neoforge\"\ntype=\"required\"\nversionRange=\"[21,)\"", "neoforge", "mod", "example", "1.4"},
		{"neoforge_old", "META-INF/mods.toml", "modLoader=\"javafml\"\nloaderVersion=\"[1,)\"\nlicense=\"MIT\"\n[[mods]]\nmodId=\"example\"\nversion=\"1.4\"\n[[dependencies.example]]\nmodId=\"neoforge\"\ntype=\"required\"", "neoforge", "mod", "example", "1.4"},
		{"forge_legacy", "mcmod.info", `[{"modid":"example","name":"Legacy Forge","version":"1.5","mcversion":"1.12.2","requiredMods":["library"]}]`, "forge", "mod", "example", "1.5"},
		{"bukkit", "plugin.yml", "name: Example\nversion: 1.20\nmain: test.Main\napi-version: '1.20'\ndepend: [Vault]\nsoftdepend: [WorldEdit]\n", "bukkit", "plugin", "Example", "1.20"},
		{"paper", "paper-plugin.yml", "name: Example\nversion: '1.6'\nmain: test.Main\napi-version: '1.21'\ndependencies:\n  bootstrap:\n    Registry:\n      load: BEFORE\n      required: true\n      join-classpath: false\n", "paper", "plugin", "Example", "1.6"},
		{"bedrock_behavior", "manifest.json", `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Behavior","version":[1,2,3],"min_engine_version":[1,20,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"data","version":[1,2,3]}],"dependencies":[{"module_name":"@minecraft/server","version":"1.9.0"}]}`, "bedrock", "behavior_pack", "40cb1530-6c52-4109-b34a-d0426a6fbf73", "1.2.3"},
		{"bedrock_resource", "manifest.json", `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Resources","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"resources","version":[1,0,0]}]}`, "bedrock", "resource_pack", "40cb1530-6c52-4109-b34a-d0426a6fbf73", "1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := inspectFiles(t, map[string]string{tt.path: tt.body})
			if len(r.Components) != 1 {
				t.Fatalf("expected component: %+v", r)
			}
			c := r.Components[0]
			if c.Loader != tt.loader || c.Kind != tt.kind || c.ID != tt.id || c.Version != tt.version || c.DescriptorPath != tt.path || len(c.DescriptorSHA256) != 64 {
				t.Fatalf("bad component: %+v", c)
			}
			if len(r.Descriptors) != 1 || !json.Valid(r.Descriptors[0].Raw) {
				t.Fatalf("missing raw descriptor: %+v", r)
			}
		})
	}
}

func TestMultipleModsAndComplexDeclarations(t *testing.T) {
	r := inspectFiles(t, map[string]string{"META-INF/mods.toml": "modLoader='javafml'\nloaderVersion='[47,)'\nlicense='MIT'\n[[mods]]\nmodId='first'\nversion='${file.jarVersion}'\n[[mods]]\nmodId='second'\nversion='2'\n[[dependencies.first]]\nmodId='forge'\nmandatory=true\n[[dependencies.second]]\nmodId='other'\nmandatory=false\n", "META-INF/MANIFEST.MF": "Manifest-Version: 1.0\r\nImplementation-Version: 4.2.0\r\n\r\n", "quilt.mod.json": `{"schema_version":1,"quilt_loader":{"group":"test","id":"quilt_mod","version":"1","depends":[[{"id":"a","versions":{"any":["1","2"]}},"b"],{"id":"c","unless":{"id":"d","versions":">1"}}]}}`})
	if len(r.Components) != 3 {
		t.Fatalf("expected 3: %+v", r)
	}
	for _, c := range r.Components {
		if c.ID == "first" && c.Version != "4.2.0" {
			t.Fatalf("jar version not resolved: %+v", c)
		}
		if c.ID == "second" && !bytes.Contains(c.Dependencies, []byte("other")) {
			t.Fatalf("owner deps lost: %+v", c)
		}
		if c.Loader == "quilt" && (!bytes.Contains(c.Dependencies, []byte(`"any"`)) || !bytes.Contains(c.Dependencies, []byte(`"unless"`))) {
			t.Fatalf("quilt expression flattened: %+v", c)
		}
	}
}

func TestJavaPacksOldAndNewFormats(t *testing.T) {
	for _, body := range []string{`{"pack":{"pack_format":15,"supported_formats":{"min_inclusive":15,"max_inclusive":18},"description":{"text":"Pack"}}}`, `{"pack":{"min_format":[88],"max_format":88,"description":[{"text":"New"}]},"overlays":{"entries":[{"directory":"new","min_format":[88,1],"max_format":[88,2]}]}}`} {
		r := inspectFiles(t, map[string]string{"pack.mcmeta": body, "data/example/function/test.mcfunction": "say hi", "assets/example/lang/en_us.json": "{}"})
		if len(r.Components) != 2 || r.Components[0].Kind != "data_pack" || r.Components[1].Kind != "resource_pack" {
			t.Fatalf("dual role missing: %+v", r)
		}
		if len(r.Components[0].Constraints) == 0 {
			t.Fatal("format declaration lost")
		}
	}
	r := inspectFiles(t, map[string]string{"pack.mcmeta": `{"pack":{"pack_format":15,"description":"Unclear"}}`})
	if len(r.Components) != 1 || r.Components[0].Kind != "java_pack" || r.Status != "partial" {
		t.Fatalf("must preserve unknown role: %+v", r)
	}
}

func TestInvalidAndUnknownDescriptors(t *testing.T) {
	tests := []struct{ name, path, body, code string }{
		{"duplicate_json", "fabric.mod.json", `{"schemaVersion":1,"id":"one","id":"two","version":"1"}`, "invalid_descriptor"},
		{"unknown_schema", "fabric.mod.json", `{"schemaVersion":9,"id":"example","version":"1"}`, "unsupported_schema"},
		{"missing_id", "fabric.mod.json", `{"schemaVersion":1,"version":"1"}`, "invalid_descriptor"},
		{"bad_dep_type", "fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1","depends":{"minecraft":4}}`, "invalid_descriptor"},
		{"yaml_alias", "plugin.yml", "name: &x Example\nversion: '1'\nmain: *x\n", "invalid_descriptor"},
		{"yaml_duplicate", "plugin.yml", "name: Example\nname: Other\nversion: '1'\nmain: a.Main", "invalid_descriptor"},
		{"yaml_documents", "plugin.yml", "name: Example\nversion: '1'\nmain: a.Main\n---\nextra: data\n", "invalid_descriptor"},
		{"toml_duplicate", "META-INF/mods.toml", "license='MIT'\nlicense='Apache'", "invalid_descriptor"},
		{"bad_pack_range", "pack.mcmeta", `{"pack":{"description":"Bad","min_format":[88,0,1],"max_format":88}}`, "invalid_descriptor"},
		{"bedrock_preview", "manifest.json", `{"format_version":3,"header":{"uuid":"x"}}`, "unsupported_schema"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := inspectFiles(t, map[string]string{tt.path: tt.body})
			if len(r.Components) != 0 || r.Status != "invalid" {
				t.Fatalf("invalid descriptor accepted: %+v", r)
			}
			found := false
			for _, d := range r.Diagnostics {
				if d.Code == tt.code {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing %s: %+v", tt.code, r)
			}
		})
	}
}

func TestMCAddonAndCancellation(t *testing.T) {
	inner := archive(t, map[string]string{"manifest.json": `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Bundle","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"script","version":[1,0,0],"language":"javascript","entry":"scripts/main.js"}]}`})
	r := inspectFiles(t, map[string]string{"behavior.mcpack": string(inner)})
	if len(r.Components) != 1 || r.Components[0].DescriptorPath != "behavior.mcpack!/manifest.json" || r.Components[0].Kind != "behavior_pack" {
		t.Fatalf("nested pack missing: %+v", r)
	}
	p := filepath.Join(t.TempDir(), "test.zip")
	if err := os.WriteFile(p, inner, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Inspect(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("wanted cancel, got %v", err)
	}
}
