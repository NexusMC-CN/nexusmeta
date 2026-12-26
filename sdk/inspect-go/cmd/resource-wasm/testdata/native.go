// This test utility exports original input bytes and native reports for Wasm parity.
package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/resource"
)

type fixture struct {
	Name   string          `json:"name"`
	Bytes  []byte          `json:"bytes"`
	Report resource.Report `json:"report"`
}

func archive(files map[string][]byte) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		w, e := z.Create(name)
		if e != nil {
			panic(e)
		}
		if _, e = w.Write(body); e != nil {
			panic(e)
		}
	}
	if e := z.Close(); e != nil {
		panic(e)
	}
	return b.Bytes()
}

func nbtName(b *bytes.Buffer, order binary.ByteOrder, value string) {
	_ = binary.Write(b, order, uint16(len(value)))
	b.WriteString(value)
}
func nbtString(b *bytes.Buffer, order binary.ByteOrder, key, value string) {
	b.WriteByte(8)
	nbtName(b, order, key)
	nbtName(b, order, value)
}
func javaWorld() []byte {
	var nbt bytes.Buffer
	nbt.WriteByte(10)
	nbtName(&nbt, binary.BigEndian, "")
	nbt.WriteByte(10)
	nbtName(&nbt, binary.BigEndian, "Data")
	nbtString(&nbt, binary.BigEndian, "LevelName", "Java Map")
	nbt.WriteByte(0)
	nbt.WriteByte(0)
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	_, _ = w.Write(nbt.Bytes())
	_ = w.Close()
	return compressed.Bytes()
}
func bedrockWorld() []byte {
	var nbt bytes.Buffer
	nbt.WriteByte(10)
	nbtName(&nbt, binary.LittleEndian, "")
	nbtString(&nbt, binary.LittleEndian, "LevelName", "Bedrock Map")
	nbt.WriteByte(0)
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(8))
	_ = binary.Write(&out, binary.LittleEndian, uint32(nbt.Len()))
	out.Write(nbt.Bytes())
	return out.Bytes()
}
func main() {
	raw := []fixture{
		{Name: "fabric.mod.json", Bytes: []byte(`{"schemaVersion":1,"id":"example","version":"1.0","depends":{"minecraft":">=1.20"}}`)},
		{Name: "quilt.mod.json", Bytes: []byte(`{"schema_version":1,"quilt_loader":{"id":"example","version":"1.0","group":"test"}}`)},
		{Name: "mods.toml", Bytes: []byte("modLoader=\"javafml\"\nloaderVersion=\"[47,)\"\n[[mods]]\nmodId=\"example\"\nversion=\"1.0\"")},
		{Name: "plugin.yml", Bytes: []byte("name: Example\nversion: '1.0'\nmain: test.Main\napi-version: '1.20'\n")},
		{Name: "paper-plugin.yml", Bytes: []byte("name: Example\nversion: '1.0'\nmain: test.Main\n")},
		{Name: "pack.mcmeta", Bytes: []byte(`{"pack":{"pack_format":15,"description":"Example"}}`)},
		{Name: "manifest.json", Bytes: []byte(`{"format_version":2,"header":{"name":"Example","uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","version":[1,0,0]},"modules":[{"type":"data","uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","version":[1,0,0]}]}`)},
	}
	mixed := archive(map[string][]byte{"fabric.mod.json": raw[0].Bytes, "plugin.yml": raw[3].Bytes, "pack.mcmeta": raw[5].Bytes})
	pack := archive(map[string][]byte{"manifest.json": raw[6].Bytes})
	raw = append(raw, fixture{Name: "mixed.jar", Bytes: mixed}, fixture{Name: "sample.mcpack", Bytes: pack}, fixture{Name: "sample.mcaddon", Bytes: archive(map[string][]byte{"nested.mcpack": pack})})
	world := archive(map[string][]byte{"level.dat": bedrockWorld(), "levelname.txt": []byte("Bedrock Map")})
	pmmpPHAR, e := os.ReadFile("resource/testdata/pmmp-devtools-1.17.2.phar")
	if e != nil {
		panic(e)
	}
	template := archive(map[string][]byte{
		"manifest.json": []byte(`{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Map template","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}]}`),
		"level.dat":     bedrockWorld(),
	})
	raw = append(raw,
		fixture{Name: "velocity.jar", Bytes: archive(map[string][]byte{"velocity-plugin.json": []byte(`{"id":"proxytool","main":"example.Proxy","version":"1.0"}`)})},
		fixture{Name: "nukkit.jar", Bytes: archive(map[string][]byte{"nukkit.yml": []byte("name: BedrockTool\nmain: example.Tool\nversion: '1.0'\napi: '1.0.0'\n")})},
		fixture{Name: "levi.mcmod", Bytes: archive(map[string][]byte{"manifest.json": []byte(`{"format":"bf45b1","id":"bedrock-tool","version":"1.0.0","mod":{"loader":"native","entry":"Tool.dll"}}`)})},
		fixture{Name: "endstone-sample-1.0.0-py3-none-any.whl", Bytes: archive(map[string][]byte{"endstone_sample-1.0.0.dist-info/METADATA": []byte("Name: endstone-sample\nVersion: 1.0.0\n\n"), "endstone_sample-1.0.0.dist-info/entry_points.txt": []byte("[endstone]\nsample = endstone_sample:Plugin\n")})},
		fixture{Name: "pmmp.phar", Bytes: pmmpPHAR},
		fixture{Name: "sample-shader.zip", Bytes: archive(map[string][]byte{
			"shaders/composite.fsh":      []byte("void main() {}"),
			"shaders/shaders.properties": []byte("iris.features.required=CUSTOM_IMAGES\nversion.1.20.1=HD_U_I6\n"),
		})},
		fixture{Name: "java-world.zip", Bytes: archive(map[string][]byte{"level.dat": javaWorld()})},
		fixture{Name: "bedrock-world.mcworld", Bytes: world},
		fixture{Name: "world-template.mctemplate", Bytes: template},
		fixture{Name: "worlds.mcaddon", Bytes: archive(map[string][]byte{"world.mcworld": world})},
	)
	dir, e := os.MkdirTemp("", "nexusmeta-native-fixtures-")
	if e != nil {
		panic(e)
	}
	defer os.RemoveAll(dir)
	for i := range raw {
		path := filepath.Join(dir, raw[i].Name)
		if e := os.WriteFile(path, raw[i].Bytes, 0600); e != nil {
			panic(e)
		}
		report, e := resource.Inspect(context.Background(), path)
		if e != nil {
			panic(e)
		}
		raw[i].Report = report
	}
	if e := json.NewEncoder(os.Stdout).Encode(raw); e != nil {
		panic(e)
	}
}
