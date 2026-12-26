package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

func partialBundle(provider, version string, fetchedAt time.Time) catalog.Bundle {
	body := []byte(fmt.Sprintf(`{"versions":[{"id":%q}]}`, version))
	hash := sha256.Sum256(body)
	return catalog.Bundle{
		Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.GameID, Provider: provider, GameVersions: []catalog.GameVersion{{ID: version}}, Compatibility: catalog.Compatibility{Status: "unknown"}},
		Sources: []catalog.Source{{URL: "https://example.com/" + provider + "/versions.json", ContentType: "application/json", SHA256: hex.EncodeToString(hash[:]), Body: body, FetchedAt: fetchedAt}},
	}
}

func TestPartialRefreshRetainsFailedProviderAndSourceTime(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldAt := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	old, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("minecraft", "1.20.1", oldAt), partialBundle("fabric", "1.20.1", oldAt)}, oldAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	newAt := time.Now().UTC().Truncate(time.Second)
	result, err := s.SynchronizePartial(context.Background(), []string{"minecraft", "fabric"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		if provider == "fabric" {
			return catalog.Bundle{}, errors.New("private failure")
		}
		return partialBundle(provider, "1.21", newAt), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Index.SnapshotID == old.SnapshotID || !reflect.DeepEqual(result.Updated, []string{"minecraft"}) || !reflect.DeepEqual(result.Retained, []string{"fabric"}) || !reflect.DeepEqual(result.Failed, []string{"fabric"}) {
		t.Fatalf("wrong partial result: %+v", result)
	}
	st := s.Status(newAt.Add(time.Minute))
	if !st.Ready || !st.Partial || !st.Stale || st.LastAttempt == nil || st.LastAttempt.Before(newAt) || len(st.Providers) != 2 {
		t.Fatalf("mixed state hidden: %+v", st)
	}
	states := map[string]ProviderStatus{}
	for _, p := range st.Providers {
		states[p.Provider] = p
	}
	if states["minecraft"].State != "refreshed" || !states["minecraft"].SourceFetchedAt.Equal(newAt) || states["fabric"].State != "retained" || states["fabric"].OriginSnapshotID != old.SnapshotID || !states["fabric"].SourceFetchedAt.Equal(oldAt) {
		t.Fatalf("source provenance missing: %+v", states)
	}
	exported := filepath.Join(t.TempDir(), "public")
	if err := s.Export(context.Background(), exported); err != nil {
		t.Fatal(err)
	}
	statusBytes, err := os.ReadFile(filepath.Join(exported, "v1", "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var exportedStatus Status
	if err := json.Unmarshal(statusBytes, &exportedStatus); err != nil {
		t.Fatal(err)
	}
	if !exportedStatus.Partial || !exportedStatus.Stale || len(exportedStatus.Providers) != 2 {
		t.Fatalf("static export hid mixed state: %+v", exportedStatus)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(exported, "v1", "snapshots", result.Index.SnapshotID, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var exportedManifest Manifest
	if err := json.Unmarshal(manifestBytes, &exportedManifest); err != nil {
		t.Fatal(err)
	}
	if len(exportedManifest.Providers) != 2 || exportedManifest.Providers[0].SourceFetchedAt == nil {
		t.Fatalf("static export lost source times: %+v", exportedManifest.Providers)
	}
	for _, p := range []string{"minecraft", "fabric"} {
		bytes, _, err := s.ReadPublic("/v1/snapshots/" + result.Index.SnapshotID + "/catalogs/" + p + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var got catalog.Catalog
		if err := json.Unmarshal(bytes, &got); err != nil {
			t.Fatal(err)
		}
		if p == "fabric" && got.GameVersions[0].ID != "1.20.1" || p == "minecraft" && got.GameVersions[0].ID != "1.21" {
			t.Fatalf("wrong catalog for %s: %+v", p, got)
		}
	}
	_, err = s.PublishDocuments(context.Background(), []Document{resourceDocument("after partial")}, newAt.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	after := s.Status(newAt.Add(3 * time.Minute))
	if !after.Partial || !after.Stale || len(after.Providers) != 2 || after.Providers[0].State != st.Providers[0].State {
		t.Fatalf("report publication reset partial state: %+v", after)
	}
}

func TestPartialRefreshAllFailedKeepsIndexAndRecordsAttempt(t *testing.T) {
	s, _ := Open(t.TempDir())
	oldAt := time.Now().UTC().Add(-time.Hour)
	old, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("minecraft", "1.20.1", oldAt)}, oldAt)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.SynchronizePartial(context.Background(), []string{"minecraft"}, func(context.Context, string) (catalog.Bundle, error) {
		return catalog.Bundle{}, errors.New("private failure")
	})
	if err == nil || len(result.Failed) != 1 {
		t.Fatalf("all failures looked successful: %+v %v", result, err)
	}
	latest, err := s.Latest()
	if err != nil || latest.SnapshotID != old.SnapshotID {
		t.Fatalf("all failures switched index: %+v %v", latest, err)
	}
	st := s.Status(time.Now().UTC())
	if !st.Stale || st.LastAttempt == nil || !st.LastAttempt.After(oldAt) || st.LastFailure == nil {
		t.Fatalf("failed attempt not reported: %+v", st)
	}
}

func TestPartialRefreshMissingAndUntouchedProviders(t *testing.T) {
	s, _ := Open(t.TempDir())
	oldAt := time.Now().UTC().Add(-time.Hour)
	old, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("fabric", "0.16", oldAt)}, oldAt)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.SynchronizePartial(context.Background(), []string{"minecraft", "quilt"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		if provider == "quilt" {
			return catalog.Bundle{}, errors.New("private failure")
		}
		return partialBundle(provider, "1.21", time.Now().UTC()), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Missing, []string{"quilt"}) || !reflect.DeepEqual(result.Failed, []string{"quilt"}) || len(result.Retained) != 0 {
		t.Fatalf("missing conflated with old provider: %+v", result)
	}
	st := s.Status(time.Now().UTC())
	states := map[string]ProviderStatus{}
	for _, p := range st.Providers {
		states[p.Provider] = p
	}
	if states["quilt"].State != "missing" || states["fabric"].State != "untouched" || states["fabric"].OriginSnapshotID != old.SnapshotID {
		t.Fatalf("provider states wrong: %+v", states)
	}
	manifest, _, err := s.ReadPublic("/v1/snapshots/" + result.Index.SnapshotID + "/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Providers []map[string]json.RawMessage `json:"providers"`
	}
	if err := json.Unmarshal(manifest, &wire); err != nil {
		t.Fatal(err)
	}
	for _, provider := range wire.Providers {
		if string(provider["provider"]) == `"quilt"` && provider["sourceFetchedAt"] != nil {
			t.Fatalf("missing provider falsely has source time: %s", manifest)
		}
	}
	if _, _, err := s.ReadPublic("/v1/snapshots/" + result.Index.SnapshotID + "/catalogs/fabric.json"); err != nil {
		t.Fatal(err)
	}
}

func TestPartialSourceOriginSurvivesReportAndLaterFailure(t *testing.T) {
	s, _ := Open(t.TempDir())
	oldAt := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	original, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("fabric", "0.16", oldAt)}, oldAt)
	if err != nil {
		t.Fatal(err)
	}
	reported, err := s.PublishDocuments(context.Background(), []Document{resourceDocument("first report")}, oldAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if reported.SnapshotID == original.SnapshotID {
		t.Fatal("report did not change snapshot")
	}
	result, err := s.SynchronizePartial(context.Background(), []string{"fabric", "minecraft"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		if provider == "fabric" {
			return catalog.Bundle{}, errors.New("failure")
		}
		return partialBundle(provider, "1.21", time.Now().UTC()), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Retained) != 1 || result.Retained[0] != "fabric" {
		t.Fatalf("wrong retained result: %+v", result)
	}
	providers := s.Status(time.Now().UTC()).Providers
	for _, status := range providers {
		if status.Provider == "fabric" && (status.OriginSnapshotID != original.SnapshotID || !status.SourceFetchedAt.Equal(oldAt)) {
			t.Fatalf("report snapshot replaced source origin: %+v", status)
		}
	}
}

func TestDefaultSyncBackfillsHistoryWithoutReplacingNewDeclaration(t *testing.T) {
	s, _ := Open(t.TempDir())
	oldAt := time.Now().UTC().Add(-time.Hour)
	old, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("minecraft", "1.20.1", oldAt)}, oldAt)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := s.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) {
		return []catalog.Bundle{partialBundle("minecraft", "1.21", time.Now().UTC())}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := s.ReadPublic("/v1/snapshots/" + latest.SnapshotID + "/catalogs/minecraft.json")
	if err != nil {
		t.Fatal(err)
	}
	var got catalog.Catalog
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.GameVersions) != 2 || got.GameVersions[0].ID != "1.21" || got.GameVersions[0].HistoricalSourceSnapshotID != "" || got.GameVersions[1].ID != "1.20.1" || got.GameVersions[1].HistoricalSourceSnapshotID != old.SnapshotID {
		t.Fatalf("history not distinguished from current: %+v", got.GameVersions)
	}
	status := s.Status(time.Now().UTC())
	if !status.Ready || !status.Partial || !status.Stale || len(status.Providers) != 1 || !status.Providers[0].Historical {
		t.Fatalf("history falsely fresh: %+v", status)
	}
}

func TestDefaultSyncRejectsInvalidCurrentBeforeHistoryBackfill(t *testing.T) {
	s, _ := Open(t.TempDir())
	old, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("minecraft", "1.20.1", time.Now().UTC().Add(-time.Hour))}, time.Now().UTC().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	bad := partialBundle("minecraft", "1.21", time.Now().UTC())
	bad.Catalog.Compatibility.Status = "known"
	bad.Catalog.Compatibility.Pairs = []catalog.Pair{{GameVersion: "1.20.1", LoaderVersion: "missing", EvidenceURL: bad.Sources[0].URL}}
	if _, err = s.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) { return []catalog.Bundle{bad}, nil }); err == nil {
		t.Fatal("bad current directory accepted after old version backfill")
	}
	latest, err := s.Latest()
	if err != nil || latest.SnapshotID != old.SnapshotID {
		t.Fatalf("invalid directory replaced old snapshot: %+v %v", latest, err)
	}
}

func TestPartialRefreshContinuesAfterOneProviderTimeout(t *testing.T) {
	s, _ := Open(t.TempDir())
	result, err := s.SynchronizePartial(context.Background(), []string{"fabric", "minecraft"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		if provider == "fabric" {
			return catalog.Bundle{}, context.DeadlineExceeded
		}
		return partialBundle(provider, "1.21", time.Now().UTC()), nil
	})
	if err != nil || len(result.Updated) != 1 || result.Updated[0] != "minecraft" || len(result.Failed) != 1 || result.Failed[0] != "fabric" {
		t.Fatalf("provider-local timeout aborted batch: %+v %v", result, err)
	}
}

func TestPartialRefreshTreatsInvalidCurrentAsFailedProvider(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.Publish(context.Background(), []catalog.Bundle{partialBundle("fabric", "0.16", time.Now().UTC().Add(-time.Hour))}, time.Now().UTC().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.SynchronizePartial(context.Background(), []string{"fabric", "minecraft"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		if provider == "fabric" {
			invalid := partialBundle(provider, "0.16", time.Now().UTC())
			invalid.Catalog.GameVersions[0].URL = "https://new.example/#invalid"
			return invalid, nil
		}
		return partialBundle(provider, "1.21", time.Now().UTC()), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Updated, []string{"minecraft"}) || !reflect.DeepEqual(result.Retained, []string{"fabric"}) || !reflect.DeepEqual(result.Failed, []string{"fabric"}) {
		t.Fatalf("invalid new provider was accepted: %+v", result)
	}
	for _, provider := range s.Status(time.Now().UTC()).Providers {
		if provider.Provider == "fabric" && (provider.State != "retained" || provider.OriginSnapshotID != old.SnapshotID) {
			t.Fatalf("invalid new catalog disguised as fresh: %+v", provider)
		}
	}
}

func TestPartialRefreshKeepsEarlierMissingProviderWhenUnselected(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SynchronizePartial(context.Background(), []string{"minecraft", "quilt"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		if provider == "quilt" {
			return catalog.Bundle{}, errors.New("unavailable")
		}
		return partialBundle(provider, "1.21", time.Now().UTC()), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.SynchronizePartial(context.Background(), []string{"minecraft"}, func(_ context.Context, provider string) (catalog.Bundle, error) {
		return partialBundle(provider, "1.22", time.Now().UTC()), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Missing) != 0 || len(result.Failed) != 0 {
		t.Fatalf("invented new failure: %+v", result)
	}
	status := s.Status(time.Now().UTC())
	if !status.Partial || !status.Stale {
		t.Fatalf("prior missing provider forgotten: %+v", status)
	}
	for _, provider := range status.Providers {
		if provider.Provider == "quilt" {
			if provider.State != "missing" || provider.SourceFetchedAt != nil {
				t.Fatalf("missing state changed: %+v", provider)
			}
			manifest, _, err := s.ReadPublic("/v1/snapshots/" + result.Index.SnapshotID + "/manifest.json")
			if err != nil {
				t.Fatal(err)
			}
			var wire struct {
				Providers []map[string]json.RawMessage `json:"providers"`
			}
			if err := json.Unmarshal(manifest, &wire); err != nil {
				t.Fatal(err)
			}
			for _, item := range wire.Providers {
				if string(item["provider"]) == `"quilt"` {
					if item["sourceFetchedAt"] != nil {
						t.Fatalf("missing source gained timestamp: %s", manifest)
					}
					return
				}
			}
			t.Fatal("missing provider disappeared from wire manifest")
		}
	}
	t.Fatal("missing provider disappeared from manifest")
}
