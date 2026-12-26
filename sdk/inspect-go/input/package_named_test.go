package input_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/resource"
)

// Detects byte re-encoding, lost single-file semantics, and different parser dispatch.
func TestNamedBytesMatchesNativeDescriptors(t *testing.T) {
	cases := []struct{ name, body string }{
		{"fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1.0","depends":{"minecraft":">=1.20"}}`},
		{"quilt.mod.json", `{"schema_version":1,"quilt_loader":{"id":"example","version":"1.0","group":"test"}}`},
		{"mods.toml", "modLoader=\"javafml\"\nloaderVersion=\"[47,)\"\n[[mods]]\nmodId=\"example\"\nversion=\"1.0\""},
		{"plugin.yml", "name: Example\nversion: '1.0'\nmain: test.Main\n"},
		{"paper-plugin.yml", "name: Example\nversion: '1.0'\nmain: test.Main\n"},
		{"pack.mcmeta", `{"pack":{"pack_format":15,"description":"Example"}}`},
		{"manifest.json", `{"format_version":2,"header":{"name":"Example","uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","version":[1,0,0]},"modules":[{"type":"data","uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","version":[1,0,0]}]}`},
		{"readme.txt", "unrecognized data"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.body)
			file := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(file, raw, 0600); err != nil {
				t.Fatal(err)
			}
			native, err := resource.Inspect(context.Background(), file)
			if err != nil {
				t.Fatal(err)
			}
			p, err := input.OpenNamedBytes(context.Background(), tc.name, raw)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			actual, err := resource.InspectPackage(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(actual, native) {
				t.Fatalf("memory differs: %#v; native %#v", actual, native)
			}
			if actual.InputSize != int64(len(raw)) || actual.InputSHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) {
				t.Fatal("original bytes lost")
			}
			raw[0] = '!'
			got, err := p.Read(context.Background(), tc.name)
			if err != nil || !bytes.Equal(got, []byte(tc.body)) {
				t.Fatal("caller mutation changed package", err)
			}
			got[0] = '?'
			again, err := p.Read(context.Background(), tc.name)
			if err != nil || !bytes.Equal(again, []byte(tc.body)) {
				t.Fatal("read mutation changed package", err)
			}
		})
	}
}

func TestNamedBytesRejectsInvalidInputs(t *testing.T) {
	for _, name := range []string{"sample.jar", "sample.ZIP", "sample.mcpack", "sample.mcaddon", "sample.mcworld", "sample.mctemplate", "../fabric.mod.json", "C:\\fabric.mod.json", ""} {
		if _, err := input.OpenNamedBytes(context.Background(), name, []byte(`{}`)); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	if _, err := input.OpenNamedBytes(context.Background(), "fabric.mod.json", make([]byte, input.MaxMetadataSize+1)); err == nil {
		t.Fatal("accepted oversized descriptor")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := input.OpenNamedBytes(ctx, "fabric.mod.json", []byte(`{}`)); err != context.Canceled {
		t.Fatal(err)
	}
}

// Relative filename hints must identify the same descriptor as a native file path.
func TestNamedBytesRelativeDescriptorMatchesNative(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"metadata/fabric.mod.json", `{"schemaVersion":1,"id":"example","version":"1.0"}`},
		{"META-INF/mods.toml", "modLoader=\"javafml\"\nloaderVersion=\"[47,)\"\n[[mods]]\nmodId=\"example\"\nversion=\"1.0\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.body)
			file := filepath.Join(t.TempDir(), filepath.FromSlash(tc.name))
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, raw, 0600); err != nil {
				t.Fatal(err)
			}
			native, err := resource.Inspect(context.Background(), file)
			if err != nil {
				t.Fatal(err)
			}
			p, err := input.OpenNamedBytes(context.Background(), tc.name, raw)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			report, err := resource.InspectPackage(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Components) != 1 || report.Components[0].ID != "example" {
				t.Fatalf("descriptor not recognized: %#v", report)
			}
			if !reflect.DeepEqual(report, native) {
				t.Fatalf("memory differs: %#v; native %#v", report, native)
			}
		})
	}
}
