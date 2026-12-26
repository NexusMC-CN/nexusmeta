package resource

import (
	"archive/zip"
	"bytes"
	"context"
	"testing"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
)

func FuzzResourceDescriptor(f *testing.F) {
	formats := []string{"fabric", "quilt", "forge_toml", "forge_legacy", "bukkit", "paper", "java_pack", "bedrock"}
	names := []string{"fabric.mod.json", "quilt.mod.json", "META-INF/mods.toml", "mcmod.info", "plugin.yml", "paper-plugin.yml", "pack.mcmeta", "manifest.json"}
	seeds := []string{`{"schemaVersion":1,"id":"example","version":"1"}`, `{"schema_version":1,"quilt_loader":{"group":"test","id":"example","version":"1"}}`, "license='MIT'\n[[mods]]\nmodId='example'\nversion='1'", `[{"modid":"example","name":"Example"}]`, "name: Example\nversion: '1'\nmain: a.Main", "name: Example\nversion: '1'\nmain: a.Main", `{"pack":{"pack_format":15,"description":"Pack"}}`, bedrockFixture}
	for i, s := range seeds {
		f.Add(byte(i), []byte(s))
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create("README.txt")
	if err != nil {
		f.Fatal(err)
	}
	if _, err := w.Write([]byte("resource fixture")); err != nil {
		f.Fatal(err)
	}
	if err := z.Close(); err != nil {
		f.Fatal(err)
	}
	p, err := input.OpenBytes(context.Background(), b.Bytes())
	if err != nil {
		f.Fatal(err)
	}
	defer p.Close()
	f.Fuzz(func(t *testing.T, format byte, body []byte) {
		if len(body) > 8192 {
			t.Skip()
		}
		i := int(format) % len(formats)
		value, _, err := decode(formats[i], body)
		if err != nil {
			return
		}
		s := inspector{report: Report{}}
		_, _ = s.parse(context.Background(), p, names[i], names[i], formats[i], value, nil)
	})
}
