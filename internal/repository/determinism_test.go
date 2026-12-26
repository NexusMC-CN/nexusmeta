package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"nexusmc.local/nexusmeta/internal/catalog"
	"nexusmc.local/nexusmeta/internal/installation"
	"testing"
	"time"
)

func deterministicPlanReport(t *testing.T, reverse bool) []byte {
	t.Helper()
	classifiers := make(map[string]installation.Download)
	entries := []struct{ key, url string }{
		{"natives-windows", "https://libraries.minecraft.net/windows.jar"},
		{"natives-linux", "https://libraries.minecraft.net/linux.jar"},
	}
	if reverse {
		entries[0], entries[1] = entries[1], entries[0]
	}
	for _, entry := range entries {
		classifiers[entry.key] = installation.Download{ID: entry.key, URL: entry.url}
	}
	plan := installation.Plan{
		SchemaVersion: 1, DocumentType: "installation_plan", GameID: "minecraft-java",
		GameVersion: "1.20.1", Loader: "vanilla", Side: "client", Status: "needs_resolution",
		Launch:    installation.Launch{Mode: "main_class", GameArguments: []json.RawMessage{}, JVMArguments: []json.RawMessage{}},
		Downloads: []installation.Download{},
		Libraries: []installation.Library{{Name: "org.example:example:1", Classifiers: classifiers, Raw: json.RawMessage(`{"name":"org.example:example:1","opaque":{"z":2,"a":1}}`)}},
		Profiles:  []installation.Profile{{Kind: "vanilla", Data: json.RawMessage(`{"id":"1.20.1","nested":{"z":{"beta":2,"alpha":1},"a":[1,2]}}`)}},
		Sources:   []installation.Source{}, Diagnostics: []installation.Diagnostic{},
	}
	result, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(result, '\n')
}

// The report is content addressed. Different Go map insertion orders must not
// create different public paths, while raw upstream profile content survives.
func TestNestedPlanReportRepeatedGenerationKeepsContentAddress(t *testing.T) {
	first := deterministicPlanReport(t, false)
	for i := 0; i < 16; i++ {
		if next := deterministicPlanReport(t, i%2 == 0); !bytes.Equal(next, first) {
			t.Fatalf("Go JSON report changed on generation %d", i)
		}
	}
	if !bytes.Contains(first, []byte(`"nested": {`)) || !bytes.Contains(first, []byte(`"beta": 2`)) {
		t.Fatal("nested upstream profile disappeared")
	}
	now := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := Document{Kind: "installations", Body: first}
	initial, err := store.PublishDocuments(context.Background(), []Document{doc}, now)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := store.PublishDocuments(context.Background(), []Document{{Kind: "installations", Body: deterministicPlanReport(t, true)}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.SnapshotID != initial.SnapshotID {
		t.Fatalf("same report and publication time created a different snapshot: %s != %s", repeated.SnapshotID, initial.SnapshotID)
	}
	manifest, _, err := store.manifest(repeated.SnapshotID)
	if err != nil || len(manifest.Files) != 1 || manifest.Files[0].SHA256 != digest(first) {
		t.Fatalf("report was duplicated or rehashed: %+v %v", manifest, err)
	}
	got, _, err := store.ReadPublic("/v1/snapshots/" + repeated.SnapshotID + "/" + manifest.Files[0].Path)
	if err != nil || !bytes.Equal(got, first) {
		t.Fatalf("published report bytes changed: %v", err)
	}
}

// With a fixed source fetch time and fixed publication time, publishing the
// same catalog twice must reuse its immutable snapshot and index bytes.
func TestCatalogSnapshotRepeatedGenerationStable(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	bundle := fixture()
	bundle.Sources[0].FetchedAt = now.Add(-time.Hour)
	first, err := store.Publish(context.Background(), []catalog.Bundle{bundle}, now)
	if err != nil {
		t.Fatal(err)
	}
	manifestBefore, err := store.read("v1/snapshots/" + first.SnapshotID + "/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	indexBefore, err := store.read("v1/index.json")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Publish(context.Background(), []catalog.Bundle{bundle}, now)
	if err != nil {
		t.Fatal(err)
	}
	manifestAfter, err := store.read("v1/snapshots/" + second.SnapshotID + "/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	indexAfter, err := store.read("v1/index.json")
	if err != nil {
		t.Fatal(err)
	}
	if first.SnapshotID != second.SnapshotID || !bytes.Equal(manifestBefore, manifestAfter) || !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("repeated catalog generation changed snapshot identity, manifest, or index")
	}
}
