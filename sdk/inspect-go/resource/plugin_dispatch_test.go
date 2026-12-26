package resource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func inspectNamedArchive(t *testing.T, name string, files map[string]string) Report {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, archive(t, files), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := Inspect(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestJavaProxyPluginDispatch(t *testing.T) {
	for _, tc := range []struct{ name, descriptor, body, loader string }{
		{"velocity", "velocity-plugin.json", "{\"id\":\"sample\",\"name\":\"Sample\",\"version\":\"1.0\",\"main\":\"sample.Main\"}", "velocity"},
		{"bungee", "bungee.yml", "name: Sample\nmain: sample.Main\nversion: '1.0'\n", "bungeecord"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := inspectNamedArchive(t, "sample.jar", map[string]string{tc.descriptor: tc.body})
			if report.Status != "complete" || len(report.Components) != 1 || report.Components[0].Loader != tc.loader {
				t.Fatalf("dispatch failed: %+v", report)
			}
		})
	}
}

func TestBedrockServerAndLeviDispatch(t *testing.T) {
	for _, tc := range []struct{ name, descriptor, body, loader, kind string }{
		{"nukkit", "nukkit.yml", "name: Sample\nmain: sample.Main\nversion: '1.0'\napi: ['1.0.0']\n", "nukkit", "plugin"},
		{"levilamina", "manifest.json", "{\"format\":\"bf45b1\",\"id\":\"sample\",\"version\":\"1.0.0\",\"dependencies\":{},\"mod\":{\"loader\":\"native\",\"entry\":\"Sample.dll\"}}", "levilamina", "mod"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename := "sample.jar"
			if tc.loader == "levilamina" {
				filename = "sample.mcmod"
			}
			report := inspectNamedArchive(t, filename, map[string]string{tc.descriptor: tc.body})
			if report.Status != "complete" || len(report.Components) != 1 || report.Components[0].GameID != "minecraft-bedrock" || report.Components[0].Loader != tc.loader || report.Components[0].Kind != tc.kind {
				t.Fatalf("dispatch failed: %+v", report)
			}
		})
	}
}

func TestMCAddonBundleReportsNestedPacks(t *testing.T) {
	pack := archive(t, map[string]string{"manifest.json": "{\"format_version\":2,\"header\":{\"uuid\":\"40cb1530-6c52-4109-b34a-d0426a6fbf73\",\"name\":\"Sample\",\"version\":[1,0,0]},\"modules\":[{\"uuid\":\"d92a0406-4e3d-48c8-a542-e6263a702025\",\"type\":\"resources\",\"version\":[1,0,0]}]}"})
	report := inspectNamedArchive(t, "sample.mcaddon", map[string]string{"sample.mcpack": string(pack)})
	if report.Status != "complete" || len(report.Components) != 1 || report.Components[0].GameID != "minecraft-bedrock" || report.Components[0].Kind != "resource_pack" || report.Components[0].DescriptorPath != "sample.mcpack!/manifest.json" {
		t.Fatalf("nested pack missing: %+v", report)
	}
}
