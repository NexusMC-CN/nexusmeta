package installation

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A plan contains decoded Go maps and untouched upstream JSON. Repeated
// resolution of the same upstream bytes must produce byte-identical reports.
func TestResolutionDeterministicJSONWithNestedProfileAndClassifiers(t *testing.T) {
	detail := strings.Replace(vanillaFixture, "\"classifiers\":{\"natives-windows\":", "\"classifiers\":{\"natives-arm64\":{\"url\":\"https://libraries.minecraft.net/arm64.jar\",\"sha1\":\"5555555555555555555555555555555555555555\",\"size\":41},\"natives-windows\":", 1)
	if detail == vanillaFixture {
		t.Fatal("fixture did not add a second classifier")
	}
	r := fixtureResolver(t, detail, nil)
	r.Clock = func() time.Time { return time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC) }
	o := Options{GameVersion: "1.20.1", OS: "windows", Arch: "x86_64"}
	var first []byte
	for attempt := 0; attempt < 24; attempt++ {
		plan, err := r.Resolve(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Profiles) != 1 || !bytes.Equal(plan.Profiles[0].Data, []byte(detail)) {
			t.Fatal("upstream profile bytes were not preserved")
		}
		if len(plan.Libraries) != 1 || len(plan.Libraries[0].Classifiers) != 2 || !bytes.Contains(plan.Profiles[0].Data, []byte("\"futureField\":{\"preserve\":true}")) {
			t.Fatal("nested profile or classifiers were lost")
		}
		encoded, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if attempt == 0 {
			first = encoded
			continue
		}
		if !bytes.Equal(encoded, first) {
			t.Fatalf("resolution %d changed the report JSON", attempt)
		}
	}
	// Go encoding/json sorts map keys. The RawMessage profile above retains
	// upstream ordering; only the decoded classifier map is asserted here.
	start := bytes.Index(first, []byte("\"classifiers\": {"))
	if start < 0 {
		t.Fatal("missing decoded classifier map")
	}
	arm := bytes.Index(first[start:], []byte("\"natives-arm64\""))
	windows := bytes.Index(first[start:], []byte("\"natives-windows\""))
	if arm < 0 || windows < 0 || arm >= windows {
		t.Fatal("decoded classifier map keys are not lexically ordered")
	}
}

// Classifier download diagnostics share one field. The order of distinct
// reasons must therefore follow classifier names, not Go map iteration.
func TestClassifierDiagnosticsFollowStableKeyOrder(t *testing.T) {
	raw := json.RawMessage("{\"name\":\"org.example:example:1\",\"downloads\":{\"classifiers\":{\"a-location\":{\"sha1\":\"1111111111111111111111111111111111111111\",\"size\":1},\"b-review\":{\"url\":\"http://example.invalid/b.jar\",\"sha1\":\"2222222222222222222222222222222222222222\",\"size\":2},\"c-integrity\":{\"url\":\"https://example.invalid/c.jar\"}}}}")
	want := []Diagnostic{
		{Code: "download_location_missing", Field: "libraries"},
		{Code: "download_url_requires_review", Field: "libraries"},
		{Code: "download_integrity_missing", Field: "libraries"},
	}
	for attempt := 0; attempt < 64; attempt++ {
		plan := Plan{Status: "described"}
		libraries, err := parseLibraries(&plan, []json.RawMessage{raw}, "libraries")
		if err != nil || len(libraries) != 1 || len(libraries[0].Classifiers) != 3 {
			t.Fatalf("invalid classifier fixture: %+v %v", libraries, err)
		}
		if !reflect.DeepEqual(plan.Diagnostics, want) {
			t.Fatalf("attempt %d produced order-dependent diagnostics: %+v", attempt, plan.Diagnostics)
		}
	}
}
