package resource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitServerDescriptorPrecedence(t *testing.T) {
	for _, tc := range []struct{ name, descriptor, body, loader string }{
		{"nukkit", "nukkit.yml", "name: Example\nmain: test.Main\nversion: '1.0'\napi: ['1.0.0']\n", "nukkit"},
		{"bungee", "bungee.yml", "name: Example\nmain: test.Main\nversion: '1.0'\n", "bungeecord"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := inspectNamedArchive(t, "sample.jar", map[string]string{tc.descriptor: tc.body, "plugin.yml": tc.body})
			if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Loader != tc.loader {
				t.Fatalf("explicit descriptor was not preferred: %+v", r)
			}
		})
	}
}

func TestAmbiguousBarePluginYML(t *testing.T) {
	r := inspectNamedArchive(t, "sample.jar", map[string]string{"plugin.yml": "name: Example\nmain: test.Main\nversion: '1.0'\napi: ['1.0.0']\n"})
	if r.Status != "invalid" || len(r.Components) != 0 {
		t.Fatalf("Nukkit-like plugin.yml mislabeled as Bukkit: %+v", r)
	}
}

func TestAmbiguousJavaProxyFallback(t *testing.T) {
	r := inspectNamedArchive(t, "sample.jar", map[string]string{"plugin.yml": "name: Example\nmain: test.Main\nversion: '1.0'\n"})
	if r.Status != "partial" || len(r.Components) != 1 || r.Components[0].Loader != "unknown" || string(r.Components[0].Constraints["candidate_loaders"]) == "" {
		t.Fatalf("bare plugin.yml assigned a proxy without evidence: %+v", r)
	}
}

func TestNukkitStringAPI(t *testing.T) {
	r := inspectNamedArchive(t, "sample.jar", map[string]string{"nukkit.yml": "name: Example\nmain: test.Main\nversion: '1.0'\napi: '1.0.0'\n"})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Loader != "nukkit" {
		t.Fatalf("Nukkit string API rejected: %+v", r)
	}
}

func TestEndstoneWheelDispatch(t *testing.T) {
	r := inspectNamedArchive(t, "endstone-sample-1.0.0-py3-none-any.whl", map[string]string{
		"endstone_sample-1.0.0.dist-info/METADATA":         "Metadata-Version: 2.3\nName: endstone-sample\nVersion: 1.0.0\n\n",
		"endstone_sample-1.0.0.dist-info/entry_points.txt": "[endstone]\nsample = endstone_sample:Plugin\n",
	})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Loader != "endstone" || len(r.Descriptors) != 2 {
		t.Fatalf("wheel metadata missing: %+v", r)
	}
}

func TestOrdinaryWheelIsNotEndstone(t *testing.T) {
	r := inspectNamedArchive(t, "ordinary-1.0.0-py3-none-any.whl", map[string]string{
		"ordinary-1.0.0.dist-info/METADATA": "Metadata-Version: 2.3\nName: ordinary\nVersion: 1.0.0\n\n",
	})
	if r.Status != "unrecognized" || len(r.Components) != 0 {
		t.Fatalf("ordinary wheel mislabeled as invalid Endstone package: %+v", r)
	}
}

func TestLeviManifestPrecedenceScoped(t *testing.T) {
	levi := inspectNamedArchive(t, "sample.mcmod", map[string]string{
		"manifest.json": "{\"format\":\"bf45b1\",\"id\":\"sample\",\"version\":\"1.0.0\",\"mod\":{\"loader\":\"native\",\"entry\":\"Sample.dll\"}}",
		"tooth.json":    "{}",
	})
	if levi.Status != "invalid" || len(levi.Components) != 0 || len(levi.Diagnostics) < 2 {
		t.Fatalf("legacy tooth precedence not explicit: %+v", levi)
	}
	bedrock := inspectNamedArchive(t, "sample.mcpack", map[string]string{
		"manifest.json": "{\"format_version\":2,\"header\":{\"uuid\":\"40cb1530-6c52-4109-b34a-d0426a6fbf73\",\"name\":\"Sample\",\"version\":[1,0,0]},\"modules\":[{\"uuid\":\"d92a0406-4e3d-48c8-a542-e6263a702025\",\"type\":\"resources\",\"version\":[1,0,0]}]}",
		"tooth.json":    "{}",
	})
	if bedrock.Status != "complete" || len(bedrock.Components) != 1 || bedrock.Components[0].Kind != "resource_pack" {
		t.Fatalf("unrelated tooth masked Bedrock manifest: %+v", bedrock)
	}
}

func TestPMMPRealPHARDispatch(t *testing.T) {
	file := filepath.Join("testdata", "pmmp-devtools-1.17.2.phar")
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	r, err := Inspect(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].GameID != "minecraft-bedrock" || r.Components[0].Loader != "pmmp" || r.Components[0].ID != "DevTools" {
		t.Fatalf("official PMMP PHAR not recognized: %+v", r)
	}
}
