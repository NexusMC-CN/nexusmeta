package resource

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func nbtName(t *testing.T, b *bytes.Buffer, order binary.ByteOrder, name string) {
	t.Helper()
	if err := binary.Write(b, order, uint16(len(name))); err != nil {
		t.Fatal(err)
	}
	b.WriteString(name)
}

func nbtString(t *testing.T, b *bytes.Buffer, order binary.ByteOrder, name, value string) {
	t.Helper()
	b.WriteByte(8)
	nbtName(t, b, order, name)
	nbtName(t, b, order, value)
}

func nbtInt(t *testing.T, b *bytes.Buffer, order binary.ByteOrder, name string, value int32) {
	t.Helper()
	b.WriteByte(3)
	nbtName(t, b, order, name)
	if err := binary.Write(b, order, value); err != nil {
		t.Fatal(err)
	}
}

func javaLevelDat(t *testing.T) []byte {
	t.Helper()
	var nbt bytes.Buffer
	nbt.WriteByte(10)
	nbtName(t, &nbt, binary.BigEndian, "")
	nbt.WriteByte(10)
	nbtName(t, &nbt, binary.BigEndian, "Data")
	nbtString(t, &nbt, binary.BigEndian, "LevelName", "Java World")
	nbtInt(t, &nbt, binary.BigEndian, "DataVersion", 3700)
	nbt.WriteByte(10)
	nbtName(t, &nbt, binary.BigEndian, "Version")
	nbtString(t, &nbt, binary.BigEndian, "Name", "1.20.4")
	nbt.WriteByte(0)
	nbt.WriteByte(0)
	nbt.WriteByte(0)
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write(nbt.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func bedrockLevelDat(t *testing.T) []byte {
	t.Helper()
	var nbt bytes.Buffer
	nbt.WriteByte(10)
	nbtName(t, &nbt, binary.LittleEndian, "")
	nbtString(t, &nbt, binary.LittleEndian, "LevelName", "Bedrock World")
	nbtInt(t, &nbt, binary.LittleEndian, "GameType", 1)
	nbt.WriteByte(0)
	var file bytes.Buffer
	if err := binary.Write(&file, binary.LittleEndian, uint32(10)); err != nil {
		t.Fatal(err)
	}
	if err := binary.Write(&file, binary.LittleEndian, uint32(nbt.Len())); err != nil {
		t.Fatal(err)
	}
	file.Write(nbt.Bytes())
	return file.Bytes()
}

func TestShaderPackDetectionUsesShaderPrograms(t *testing.T) {
	for _, name := range []string{"shaders/composite.fsh", "shaders/world0/composite.fsh", "Example Shader/shaders/composite.vsh"} {
		r := inspectFiles(t, map[string]string{name: "void main() {}"})
		if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "shader_pack" || r.Components[0].Loader != "shaderpack" || r.Components[0].GameID != "minecraft-java" {
			t.Fatalf("shader program %q not recognized: %+v", name, r)
		}
	}
	r := inspectFiles(t, map[string]string{"assets/example/shaders/core/rendertype_solid.fsh": "void main() {}"})
	if r.Status != "unrecognized" || len(r.Components) != 0 {
		t.Fatalf("resource assets misidentified as shader pack: %+v", r)
	}
	r = inspectFiles(t, map[string]string{"shaders/lib/helper.fsh": "void helper() {}", "shaders/include/common.vsh": "void helper() {}"})
	if r.Status != "unrecognized" || len(r.Components) != 0 {
		t.Fatalf("shader helper sources misidentified as programs: %+v", r)
	}
}

func TestMultipleWrappedShaderRootsAreDiagnosed(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"One/shaders/composite.fsh": "void main() {}",
		"Two/shaders/composite.fsh": "void main() {}",
	})
	if r.Status != "unrecognized" || len(r.Components) != 0 {
		t.Fatalf("ambiguous shader archive was guessed: %+v", r)
	}
	found := false
	for _, d := range r.Diagnostics {
		if d.Code == "ambiguous_shader_roots" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ambiguous shader roots lacked diagnosis: %+v", r.Diagnostics)
	}
}

func TestShaderPackWithPackDescriptionHasOneRole(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"pack.mcmeta":           `{"pack":{"pack_format":15,"description":"Shaders"}}`,
		"shaders/composite.fsh": "void main() {}",
	})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "shader_pack" {
		t.Fatalf("shader pack became an unrelated Java pack: %+v", r)
	}
	if string(r.Components[0].Metadata["description"]) != `"Shaders"` {
		t.Fatalf("pack description missing from shader: %+v", r.Components[0])
	}
}

func TestShaderPropertiesPreserveIrisAndOptifineDeclarations(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"shaders/composite.fsh":      "void main() {}",
		"shaders/shaders.properties": "iris.features.required=CUSTOM_IMAGES SHADOWS\niris.features.optional=ENTITY_TRANSLUCENT\nversion.1.20.1=HD_U_I6\n",
	})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "shader_pack" {
		t.Fatalf("shader properties changed package role: %+v", r)
	}
	metadata := r.Components[0].Metadata
	if string(metadata["iris_features_required"]) != `["CUSTOM_IMAGES","SHADOWS"]` || string(metadata["iris_features_optional"]) != `["ENTITY_TRANSLUCENT"]` || string(metadata["optifine_minimum_versions"]) != `{"1.20.1":"HD_U_I6"}` {
		t.Fatalf("shader declarations lost: %+v", metadata)
	}
	if r.Components[0].Constraints["game_version"] != nil {
		t.Fatalf("minimum OptiFine edition became game compatibility: %+v", r.Components[0].Constraints)
	}
	if len(r.Descriptors) != 2 || r.Descriptors[1].Format != "shader_properties" {
		t.Fatalf("shader property source missing: %+v", r.Descriptors)
	}
}

func TestComplexShaderPropertiesStayUnresolved(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"shaders/composite.fsh":      "void main() {}",
		"shaders/shaders.properties": "iris.features.required: CUSTOM_IMAGES\nversion.1.20.1=HD_U_I6\\\n continued\n",
	})
	if r.Status != "partial" || len(r.Components) != 1 || r.Components[0].Kind != "shader_pack" || r.Components[0].Metadata["iris_features_required"] != nil || r.Components[0].Metadata["optifine_minimum_versions"] != nil {
		t.Fatalf("complex property syntax was guessed: %+v", r)
	}
	found := false
	for _, d := range r.Diagnostics {
		if d.Code == "unsupported_shader_property_syntax" {
			found = true
		}
	}
	if !found {
		t.Fatalf("complex syntax not diagnosed: %+v", r.Diagnostics)
	}
}

func TestComplexShaderPropertyOverrideInvalidatesEarlierValue(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"shaders/composite.fsh":      "void main() {}",
		"shaders/shaders.properties": "version.1.20.1=HD_U_I6\nversion.1.20.1:HD_U_J1\niris.features.required=CUSTOM_IMAGES\niris.features.required: SHADOWS\nversion.1.20.1=HD_U_K1\n",
	})
	if r.Status != "partial" || len(r.Components) != 1 {
		t.Fatalf("complex override was not diagnosed: %+v", r)
	}
	metadata := r.Components[0].Metadata
	if metadata["optifine_minimum_versions"] != nil || metadata["iris_features_required"] != nil {
		t.Fatalf("ambiguous property override retained stale declaration: %+v", metadata)
	}
}

func TestEscapedShaderPropertyKeyInvalidatesExtractedDeclarations(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"shaders/composite.fsh":      "void main() {}",
		"shaders/shaders.properties": "version.1.20.1=HD_U_I6\niris.features.required=CUSTOM_IMAGES\nversion.1\\.20.1=HD_U_J1\niris\\.features.required=SHADOWS\n",
	})
	if r.Status != "partial" || len(r.Components) != 1 {
		t.Fatalf("escaped key was not diagnosed: %+v", r)
	}
	metadata := r.Components[0].Metadata
	if metadata["optifine_minimum_versions"] != nil || metadata["iris_features_required"] != nil {
		t.Fatalf("escaped override left potentially stale declarations: %+v", metadata)
	}
}

func TestJavaOverlayOnlyPackRetainsBothRoles(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"pack.mcmeta": `{"pack":{"pack_format":15,"description":"Overlay pack"},"overlays":{"entries":[{"directory":"new","formats":[15,18]}]}}`,
		"new/data/example/functions/example.mcfunction": "say hi",
		"new/assets/example/lang/en_us.json":            "{}",
	})
	if r.Status != "complete" || len(r.Components) != 2 || r.Components[0].Kind != "data_pack" || r.Components[1].Kind != "resource_pack" {
		t.Fatalf("overlay roles not identified: %+v", r)
	}
	if len(r.Components[0].Structure) != 1 || r.Components[0].Structure[0] != "new/data/" || len(r.Components[1].Structure) != 1 || r.Components[1].Structure[0] != "new/assets/" {
		t.Fatalf("overlay evidence missing: %+v", r.Components)
	}
}

func TestWorldLevelDatReportsEditionAndName(t *testing.T) {
	for _, tc := range []struct {
		name, gameID, displayName string
		level                     []byte
	}{
		{"Java", "minecraft-java", "Java World", javaLevelDat(t)},
		{"Bedrock", "minecraft-bedrock", "Bedrock World", bedrockLevelDat(t)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := inspectFiles(t, map[string]string{"level.dat": string(tc.level)})
			if r.Status != "complete" || len(r.Components) != 1 {
				t.Fatalf("world not recognized: %+v", r)
			}
			c := r.Components[0]
			if c.Kind != "world" || c.GameID != tc.gameID || c.DisplayName != tc.displayName || c.DescriptorPath != "level.dat" {
				t.Fatalf("world evidence lost: %+v", c)
			}
		})
	}
}

func TestBedrockWorldPreservesPackReferences(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"level.dat":                 string(bedrockLevelDat(t)),
		"levelname.txt":             "Bedrock World\n",
		"world_behavior_packs.json": `[{"pack_id":"40cb1530-6c52-4109-b34a-d0426a6fbf73","version":[1,2,3]}]`,
		"world_resource_packs.json": `[{"pack_id":"d92a0406-4e3d-48c8-a542-e6263a702025","version":[2,0,0]}]`,
	})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "world" {
		t.Fatalf("Bedrock world not recognized: %+v", r)
	}
	c := r.Components[0]
	if string(c.Metadata["level_name_file"]) != `"Bedrock World"` {
		t.Fatalf("world name evidence lost: %+v", c.Metadata)
	}
	var refs map[string]json.RawMessage
	if err := json.Unmarshal(c.Dependencies, &refs); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(refs["behavior_packs"], []byte("40cb1530-6c52-4109-b34a-d0426a6fbf73")) || !bytes.Contains(refs["resource_packs"], []byte("d92a0406-4e3d-48c8-a542-e6263a702025")) {
		t.Fatalf("pack references lost: %+v", refs)
	}
}

func TestWrappedWorldAndWorldInsideAddon(t *testing.T) {
	wrapped := inspectFiles(t, map[string]string{"Save/level.dat": string(javaLevelDat(t))})
	if wrapped.Status != "complete" || len(wrapped.Components) != 1 || wrapped.Components[0].DescriptorPath != "Save/level.dat" {
		t.Fatalf("wrapped Java world lost: %+v", wrapped)
	}
	inner := archive(t, map[string]string{"level.dat": string(bedrockLevelDat(t))})
	addon := inspectFiles(t, map[string]string{"map.mcworld": string(inner)})
	if addon.Status != "complete" || len(addon.Components) != 1 || addon.Components[0].Kind != "world" || addon.Components[0].DescriptorPath != "map.mcworld!/level.dat" {
		t.Fatalf("world inside addon lost: %+v", addon)
	}
}

func TestWorldTemplateUsesManifestIdentityAndLevelMetadata(t *testing.T) {
	manifest := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"World Template","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}]}`
	r := inspectFiles(t, map[string]string{"manifest.json": manifest, "level.dat": string(bedrockLevelDat(t))})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "world_template" || r.Components[0].ID != "40cb1530-6c52-4109-b34a-d0426a6fbf73" {
		t.Fatalf("template identity duplicated or lost: %+v", r)
	}
	if string(r.Components[0].Metadata["level_name"]) != `"Bedrock World"` {
		t.Fatalf("template world metadata lost: %+v", r.Components[0].Metadata)
	}
}

func TestWorldTemplateOnlyMergesMatchingRoot(t *testing.T) {
	manifest := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Other Template","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}]}`
	r := inspectFiles(t, map[string]string{"Pack/manifest.json": manifest, "level.dat": string(bedrockLevelDat(t))})
	if r.Status != "complete" || len(r.Components) != 2 {
		t.Fatalf("unrelated template absorbed world: %+v", r)
	}
	for _, c := range r.Components {
		if c.Kind == "world_template" && c.Metadata["level_name"] != nil {
			t.Fatalf("world metadata leaked into unrelated template: %+v", c)
		}
	}
}

func TestWorldTemplateKeepsManifestAndWorldPackDependencies(t *testing.T) {
	manifest := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"World Template","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}],"dependencies":[{"uuid":"49052216-aa93-4670-b229-31d8426ca519","version":[1,0,0]}]}`
	r := inspectFiles(t, map[string]string{
		"manifest.json":             manifest,
		"level.dat":                 string(bedrockLevelDat(t)),
		"world_resource_packs.json": `[{"pack_id":"d92a0406-4e3d-48c8-a542-e6263a702025","version":[2,0,0]}]`,
	})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "world_template" {
		t.Fatalf("template not recognized: %+v", r)
	}
	var deps map[string]json.RawMessage
	if err := json.Unmarshal(r.Components[0].Dependencies, &deps); err != nil {
		t.Fatalf("template dependency groups missing: %v", err)
	}
	if !bytes.Contains(deps["manifest"], []byte("49052216-aa93-4670-b229-31d8426ca519")) || !bytes.Contains(deps["resource_packs"], []byte("d92a0406-4e3d-48c8-a542-e6263a702025")) {
		t.Fatalf("template dependencies lost: %+v", deps)
	}
}

func TestWorldMetadataStaysOnTemplateWhenManifestHasOtherModules(t *testing.T) {
	manifest := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"World Template","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]},{"uuid":"49052216-aa93-4670-b229-31d8426ca519","type":"resources","version":[1,0,0]}]}`
	r := inspectFiles(t, map[string]string{"manifest.json": manifest, "level.dat": string(bedrockLevelDat(t))})
	if len(r.Components) != 2 {
		t.Fatalf("mixed manifest components missing: %+v", r)
	}
	for _, c := range r.Components {
		if c.Kind == "world_template" && string(c.Metadata["level_name"]) != `"Bedrock World"` {
			t.Fatalf("template lost world name: %+v", c)
		}
		if c.Kind == "resource_pack" && c.Metadata["level_name"] != nil {
			t.Fatalf("world metadata leaked into resource module: %+v", c)
		}
	}
}

func TestBedrockTemplateResolvesDeclaredNameAndDescription(t *testing.T) {
	manifest := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"pack.name","description":"pack.description","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}]}`
	r := inspectFiles(t, map[string]string{
		"manifest.json":        manifest,
		"texts/languages.json": `["en_US"]`,
		"texts/en_US.lang":     "pack.name=The Map\npack.description=A Bedrock world template\n",
	})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].DisplayName != "The Map" {
		t.Fatalf("template name key not resolved: %+v", r)
	}
	c := r.Components[0]
	if string(c.Metadata["name_key"]) != `"pack.name"` || string(c.Metadata["localized_description"]) != `"A Bedrock world template"` || string(c.Metadata["display_name_locale"]) != `"en_US"` {
		t.Fatalf("localized declaration lost: %+v", c.Metadata)
	}
}

func TestBedrockLocalizationUsesDeclaredLanguageOnly(t *testing.T) {
	manifest := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"custom.title","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}]}`
	r := inspectFiles(t, map[string]string{
		"manifest.json":        manifest,
		"texts/languages.json": `["zh_CN"]`,
		"texts/en_US.lang":     "custom.title=Stale English name\n",
		"texts/zh_CN.lang":     "custom.title=地图\n",
	})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].DisplayName != "地图" || string(r.Components[0].Metadata["display_name_locale"]) != `"zh_CN"` {
		t.Fatalf("unlisted language overrode declared translation: %+v", r)
	}
	r = inspectFiles(t, map[string]string{
		"manifest.json":        manifest,
		"texts/languages.json": `["zh_CN"]`,
		"texts/zh_CN.lang":     "other.key=Other\n",
	})
	if r.Status != "partial" || len(r.Components) != 1 {
		t.Fatalf("unresolved custom key was treated as a display name: %+v", r)
	}
}

func TestBedrockDescriptionLocaleDoesNotClaimUnresolvedName(t *testing.T) {
	manifest := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"custom.title","description":"pack.description","version":[1,0,0]},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}]}`
	r := inspectFiles(t, map[string]string{
		"manifest.json":        manifest,
		"texts/languages.json": `["en_US"]`,
		"texts/en_US.lang":     "pack.description=Only description translated\n",
	})
	if r.Status != "partial" || len(r.Components) != 1 {
		t.Fatalf("unresolved title not diagnosed: %+v", r)
	}
	metadata := r.Components[0].Metadata
	if metadata["display_name_locale"] != nil || string(metadata["description_locale"]) != `"en_US"` || string(metadata["localized_description"]) != `"Only description translated"` {
		t.Fatalf("localization provenance was overstated: %+v", metadata)
	}
}

func TestInvalidWorldPackReferencesKeepWorldButReportError(t *testing.T) {
	r := inspectFiles(t, map[string]string{
		"level.dat":                 string(bedrockLevelDat(t)),
		"world_behavior_packs.json": `[{"pack_id":"not-a-uuid","version":[1,0,0]}]`,
	})
	if r.Status != "partial" || len(r.Components) != 1 || r.Components[0].Kind != "world" {
		t.Fatalf("invalid references should not hide world: %+v", r)
	}
	found := false
	for _, d := range r.Diagnostics {
		if d.Code == "invalid_world_pack_reference" {
			found = true
		}
	}
	if !found {
		t.Fatalf("invalid references not diagnosed: %+v", r.Diagnostics)
	}
}
