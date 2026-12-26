package resource

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func metadataFor(t *testing.T, c Component) map[string]json.RawMessage {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(fields["metadata"], &metadata); err != nil {
		t.Fatalf("component metadata missing or malformed: %s: %v", b, err)
	}
	return metadata
}

func TestJavaPackDescriptionIsMetadataNotTitle(t *testing.T) {
	for _, description := range []string{`"Plain description"`, `{"text":"Styled","color":"gold"}`, `[{"text":"First"},{"text":" second"}]`} {
		r := inspectFiles(t, map[string]string{
			"pack.mcmeta":                        `{"pack":{"pack_format":15,"description":` + description + `}}`,
			"data/example/function/a.mcfunction": "say hi",
		})
		if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "data_pack" {
			t.Fatalf("pack not recognized: %+v", r)
		}
		c := r.Components[0]
		if c.DisplayName != "" {
			t.Fatalf("description is not a title: %+v", c)
		}
		got := metadataFor(t, c)["description"]
		var actual, expected any
		if err := json.Unmarshal(got, &actual); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(description), &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("description changed: got %s, want %s", got, description)
		}
	}
}

func TestBedrockManifestExposesValidatedMetadata(t *testing.T) {
	r := inspectFiles(t, map[string]string{"manifest.json": `{
		"format_version":2,
		"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Example","description":"A pack","version":[1,2,3],"pack_scope":"world"},
		"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"resources","version":[1,2,3]}],
		"metadata":{"authors":["A","B"],"license":"MIT","url":"https://example.org/pack","product_type":"addon"},
		"capabilities":["raytraced","pbr"]
	}`})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "resource_pack" {
		t.Fatalf("pack not recognized: %+v", r)
	}
	metadata := metadataFor(t, r.Components[0])
	want := map[string]string{
		"description":  `"A pack"`,
		"pack_scope":   `"world"`,
		"authors":      `["A","B"]`,
		"license":      `"MIT"`,
		"url":          `"https://example.org/pack"`,
		"product_type": `"addon"`,
		"capabilities": `["raytraced","pbr"]`,
	}
	for key, value := range want {
		if string(metadata[key]) != value {
			t.Errorf("metadata %s = %s, want %s", key, metadata[key], value)
		}
	}
}

func TestBedrockWorldTemplateModuleIsRecognized(t *testing.T) {
	r := inspectFiles(t, map[string]string{"manifest.json": `{
		"format_version":2,
		"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"World Template","description":"Sample world","version":[1,0,0]},
		"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}]
	}`})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "world_template" || r.Components[0].Loader != "bedrock" {
		t.Fatalf("world template must be recognized without unknown module warning: %+v", r)
	}
	if got := string(metadataFor(t, r.Components[0])["description"]); got != `"Sample world"` {
		t.Fatalf("description = %s", got)
	}
}

func TestBedrockWorldTemplateWithoutLevelGroupsManifestDependencies(t *testing.T) {
	r := inspectFiles(t, map[string]string{"manifest.json": `{
		"format_version":2,
		"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"World Template","version":[1,0,0]},
		"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"world_template","version":[1,0,0]}],
		"dependencies":[{"uuid":"49052216-aa93-4670-b229-31d8426ca519","version":[1,0,0]}]
	}`})
	if r.Status != "complete" || len(r.Components) != 1 || r.Components[0].Kind != "world_template" {
		t.Fatalf("manifest-only template not recognized: %+v", r)
	}
	var dependencies map[string]json.RawMessage
	if err := json.Unmarshal(r.Components[0].Dependencies, &dependencies); err != nil {
		t.Fatalf("world template dependencies must be grouped: %v", err)
	}
	if string(dependencies["manifest"]) != `[{"uuid":"49052216-aa93-4670-b229-31d8426ca519","version":[1,0,0]}]` {
		t.Fatalf("manifest dependency lost: %+v", dependencies)
	}
}

func TestBedrockManifestRejectsMalformedMetadata(t *testing.T) {
	base := `{"format_version":2,"header":{"uuid":"40cb1530-6c52-4109-b34a-d0426a6fbf73","name":"Pack","version":[1,0,0]%s},"modules":[{"uuid":"d92a0406-4e3d-48c8-a542-e6263a702025","type":"resources","version":[1,0,0]}]%s}`
	tests := []struct{ name, header, top string }{
		{"description", `,"description":7`, ""},
		{"pack_scope", `,"pack_scope":"javascript:bad"`, ""},
		{"authors", "", `,"metadata":{"authors":"not an array"}`},
		{"author", "", `,"metadata":{"authors":["valid",5]}`},
		{"url", "", `,"metadata":{"url":"javascript:alert(1)"}`},
		{"capabilities", "", `,"capabilities":["raytraced",7]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := inspectFiles(t, map[string]string{"manifest.json": fmt.Sprintf(base, tt.header, tt.top)})
			if r.Status != "invalid" || len(r.Components) != 0 {
				t.Fatalf("malformed metadata accepted: %+v", r)
			}
		})
	}
}
