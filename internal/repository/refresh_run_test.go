package repository

import (
	"context"
	"errors"
	"nexusmc.local/nexusmeta/internal/catalog"
	"reflect"
	"testing"
	"time"
)

func TestCatalogRefreshRunTracksPartialOutcomeAndDocumentPublication(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	old, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("fabric", "1.20.1", oldAt), partialBundle("minecraft", "1.20.1", oldAt)}, oldAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	oldManifest, _, err := s.manifest(old.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if oldManifest.CatalogRefresh == nil || oldManifest.CatalogRefresh.Mode != "publish" || !reflect.DeepEqual(oldManifest.CatalogRefresh.SelectedProviders, []string{"fabric", "minecraft"}) {
		t.Fatalf("direct publication missing refresh record: %+v", oldManifest.CatalogRefresh)
	}
	newAt := time.Now().UTC().Truncate(time.Second)
	result, err := s.SynchronizePartial(context.Background(), []string{"minecraft", "fabric"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		if provider == "fabric" {
			return catalog.Bundle{}, errors.New("private fetch failure")
		}
		return partialBundle(provider, "1.21", newAt), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	manifest, _, err := s.manifest(result.Index.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	run := manifest.CatalogRefresh
	if run == nil || run.Mode != "sync-partial" || !reflect.DeepEqual(run.SelectedProviders, []string{"fabric", "minecraft"}) || !reflect.DeepEqual(run.FailedProviders, []string{"fabric"}) || run.StartedAt.IsZero() || run.CompletedAt.Before(run.StartedAt) || run.CompletedAt.After(manifest.CreatedAt) {
		t.Fatalf("mixed publication missing refresh run: %+v", run)
	}
	status := s.Status(time.Now().UTC())
	if !status.Partial || !status.Stale || status.CatalogRefresh == nil || !reflect.DeepEqual(*status.CatalogRefresh, *run) {
		t.Fatalf("status lost mixed refresh: %+v", status)
	}
	report, err := s.PublishDocuments(context.Background(), []Document{resourceDocument("after refresh")}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	reportManifest, _, err := s.manifest(report.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if reportManifest.CatalogRefresh == nil || !reflect.DeepEqual(*reportManifest.CatalogRefresh, *run) {
		t.Fatalf("document publication lost catalog refresh: %+v", reportManifest.CatalogRefresh)
	}
}

func TestFullSyncRefreshRunAndInvalidRecord(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	idx, err := s.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) {
		return []catalog.Bundle{partialBundle("minecraft", "1.21", at)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	manifest, _, err := s.manifest(idx.SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	run := manifest.CatalogRefresh
	if run == nil || run.Mode != "sync" || !reflect.DeepEqual(run.SelectedProviders, []string{"minecraft"}) || len(run.FailedProviders) != 0 {
		t.Fatalf("full sync refresh record: %+v", run)
	}
	invalid := *run
	invalid.FailedProviders = []string{"quilt"}
	if err := validateRefreshRun(Manifest{CreatedAt: manifest.CreatedAt, CatalogRefresh: &invalid, Providers: manifest.Providers}); err == nil {
		t.Fatal("unselected failure accepted")
	}
	invalid.SelectedProviders = []string{"fabric"}
	invalid.FailedProviders = nil
	invalid.Mode = "sync-partial"
	if err := validateRefreshRun(Manifest{CreatedAt: manifest.CreatedAt, CatalogRefresh: &invalid, Providers: manifest.Providers}); err == nil {
		t.Fatal("unselected refreshed provider accepted")
	}
}

func TestReportPublicationCannotMakeOldCatalogFresh(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldAt := time.Now().UTC().Add(-49 * time.Hour).Truncate(time.Second)
	_, err = s.Publish(context.Background(), []catalog.Bundle{partialBundle("minecraft", "1.20.1", oldAt)}, oldAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	current := oldAt.Add(48 * time.Hour)
	idx, err := s.PublishDocuments(context.Background(), []Document{resourceDocument("new report")}, current)
	if err != nil {
		t.Fatal(err)
	}
	status := s.Status(current.Add(time.Minute))
	if !status.Ready || status.Partial || !status.Stale || status.LastSuccess == nil || !status.LastSuccess.Equal(idx.PublishedAt) || status.AgeSeconds != 60 {
		t.Fatalf("report made old directory look fresh: %+v", status)
	}
}
