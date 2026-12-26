package repository

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

// Pre-provider-status snapshots remain readable. Publishing a new report must
// not turn their old catalog sources into a fresh directory.
func TestLegacyCatalogSourceAgeSurvivesNewReport(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldAt := time.Now().UTC().Add(-49 * time.Hour).Truncate(time.Second)
	original, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("minecraft", "1.20.1", oldAt)}, oldAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	manifest, _, err := s.manifest(original.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Providers = nil
	manifest.CatalogRefresh = nil
	mb := encode(manifest)
	legacyID := digest(mb)
	base := filepath.Join(s.root, "v1", "snapshots", legacyID)
	if err := writeFile(filepath.Join(base, "manifest.json"), mb); err != nil {
		t.Fatal(err)
	}
	for _, file := range manifest.Files {
		body, err := s.read("v1/snapshots/" + original.SnapshotID + "/" + file.Path)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeFile(filepath.Join(base, filepath.FromSlash(file.Path)), body); err != nil {
			t.Fatal(err)
		}
	}
	legacy := Index{SchemaVersion: 1, SnapshotID: legacyID, ManifestURL: "/v1/snapshots/" + legacyID + "/manifest.json", PublishedAt: original.PublishedAt}
	if err := s.atomic("v1/index.json", encode(legacy)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Latest(); err != nil {
		t.Fatal(err)
	}

	now := oldAt.Add(48 * time.Hour)
	report, err := s.PublishDocuments(context.Background(), []Document{resourceDocument("new report on legacy catalog")}, now)
	if err != nil {
		t.Fatal(err)
	}
	status := s.Status(now.Add(time.Minute))
	if !status.Ready || !status.Stale || status.Partial || status.LastSuccess == nil || !status.LastSuccess.Equal(report.PublishedAt) || status.AgeSeconds != 60 {
		t.Fatalf("legacy catalog source became fresh after report: %+v", status)
	}
}
