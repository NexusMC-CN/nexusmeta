package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

// Catch treating a report's newer snapshot timestamp as recovery from a catalog failure.
func TestReportPublicationDoesNotRecoverCatalogFailure(t *testing.T) {
	root := t.TempDir()
	s, e := Open(root)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Add(-time.Hour)
	if _, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, now); e != nil {
		t.Fatal(e)
	}
	failedAt := now.Add(time.Minute)
	if e = s.RecordFailure(failedAt, "sync_failed"); e != nil {
		t.Fatal(e)
	}
	idx, e := s.PublishDocuments(context.Background(), []Document{resourceDocument("after failure")}, now.Add(2*time.Minute))
	if e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(root)
	if e != nil {
		t.Fatal(e)
	}
	st := reopened.Status(now.Add(3 * time.Minute))
	if !st.Ready || !st.Stale || st.LastFailure == nil || st.LastFailure.Code != "sync_failed" || !st.LastFailure.At.Equal(failedAt) {
		t.Fatalf("report publication hid catalog failure: %+v", st)
	}
	if st.LastSuccess == nil || !st.LastSuccess.Equal(idx.PublishedAt) || st.AgeSeconds != 60 {
		t.Fatalf("snapshot timestamp semantics changed: %+v", st)
	}
}

// Catch recovering only in a wrapper, coupling recovery to the current report ID,
// requiring the old recovery snapshot forever, or carrying recovery across a new failure.
func TestCatalogSuccessRecoversFailureAcrossReportsAndRestart(t *testing.T) {
	for _, synchronize := range []bool{false, true} {
		t.Run(fmt.Sprint(synchronize), func(t *testing.T) {
			root := t.TempDir()
			s, e := Open(root)
			if e != nil {
				t.Fatal(e)
			}
			now := time.Now().UTC().Add(-time.Hour)
			if _, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, now); e != nil {
				t.Fatal(e)
			}
			if e = s.RecordFailure(now.Add(time.Minute), "sync_failed"); e != nil {
				t.Fatal(e)
			}
			var recovered Index
			if synchronize {
				recovered, e = s.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) {
					return []catalog.Bundle{fixture()}, nil
				})
			} else {
				recovered, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, now.Add(2*time.Minute))
			}
			if e != nil {
				t.Fatal(e)
			}
			if st := s.Status(recovered.PublishedAt); !st.Ready || st.Stale || st.LastFailure == nil {
				t.Fatalf("successful catalog did not recover failure: %+v", st)
			}
			if _, e = s.PublishDocuments(context.Background(), []Document{resourceDocument("after recovery")}, recovered.PublishedAt.Add(time.Minute)); e != nil {
				t.Fatal(e)
			}
			if e = os.Remove(filepath.Join(root, "v1", "snapshots", recovered.SnapshotID, "manifest.json")); e != nil {
				t.Fatal(e)
			}
			reopened, e := Open(root)
			if e != nil {
				t.Fatal(e)
			}
			if st := reopened.Status(recovered.PublishedAt.Add(2 * time.Minute)); st.Stale || !st.Ready {
				t.Fatalf("report/restart/old snapshot loss undid recovery: %+v", st)
			}
			// A clock moving backward cannot make a newly recorded failure look recovered.
			if e = reopened.RecordFailure(now, "sync_failed"); e != nil {
				t.Fatal(e)
			}
			if st := reopened.Status(recovered.PublishedAt.Add(2 * time.Minute)); !st.Stale || st.LastFailure == nil || !st.LastFailure.At.Equal(now) {
				t.Fatalf("new failure inherited old recovery: %+v", st)
			}
		})
	}
}

// Catch inferring old-record recovery from timestamps or losing at/code when a
// recovery marker has an invalid JSON type or noncanonical snapshot identity.
func TestLegacyAndInvalidRecoveryMarkersRemainStale(t *testing.T) {
	for name, marker := range map[string]string{
		"legacy": "", "empty": `""`, "null": `null`, "boolean": `true`, "number": `17`,
		"array": `[]`, "object": `{}`, "short": `"abc"`, "uppercase": `"` + strings.Repeat("A", 64) + `"`,
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			s, e := Open(root)
			if e != nil {
				t.Fatal(e)
			}
			now := time.Now().UTC().Add(-time.Hour)
			if _, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, now.Add(time.Minute)); e != nil {
				t.Fatal(e)
			}
			record := fmt.Sprintf(`{"at":%q,"code":"sync_failed"`, now.Format(time.RFC3339Nano))
			if marker != "" {
				record += `,"recovered_by_snapshot":` + marker
			}
			record += "}"
			if e = os.WriteFile(filepath.Join(root, "failure.json"), []byte(record), 0600); e != nil {
				t.Fatal(e)
			}
			reopened, e := Open(root)
			if e != nil {
				t.Fatal(e)
			}
			st := reopened.Status(now.Add(2 * time.Minute))
			if !st.Ready || !st.Stale || st.LastFailure == nil || st.LastFailure.Code != "sync_failed" || !st.LastFailure.At.Equal(now) {
				t.Fatalf("old or invalid marker hid failure: %+v", st)
			}
		})
	}
}

// Catch marking recovery before a failed or canceled catalog publication commits.
func TestFailedCatalogPublicationDoesNotRecoverFailure(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint(canceled), func(t *testing.T) {
			s, e := Open(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			now := time.Now().UTC()
			idx, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, now)
			if e != nil {
				t.Fatal(e)
			}
			if e = s.RecordFailure(now.Add(time.Second), "sync_failed"); e != nil {
				t.Fatal(e)
			}
			ctx := context.Background()
			bundles := []catalog.Bundle{fixture()}
			if canceled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			} else {
				bundles[0].Catalog.SchemaVersion = 99
			}
			if _, e = s.Publish(ctx, bundles, now.Add(2*time.Second)); e == nil {
				t.Fatal("failed catalog publication reported success")
			}
			latest, e := s.Latest()
			if e != nil || latest.SnapshotID != idx.SnapshotID || !s.Status(now.Add(3*time.Second)).Stale {
				t.Fatal("failed catalog changed index or recovered failure", e)
			}
		})
	}
}

type cancelAfterIndexChange struct {
	context.Context
	cancel   context.CancelFunc
	path     string
	previous []byte
}

func (c *cancelAfterIndexChange) Err() error {
	if b, e := os.ReadFile(c.path); e == nil && !bytes.Equal(b, c.previous) {
		c.cancel()
	}
	return c.Context.Err()
}

// This real index boundary catches doing recovery before index commit or ignoring
// cancellation once the new catalog is visible but its recovery is not recorded.
func TestCancellationAfterCatalogIndexCommitDoesNotRecoverFailure(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	initial, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, now)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RecordFailure(now.Add(time.Second), "sync_failed"); e != nil {
		t.Fatal(e)
	}
	indexPath := filepath.Join(s.root, "v1", "index.json")
	previous, e := os.ReadFile(indexPath)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	boundary := &cancelAfterIndexChange{Context: ctx, cancel: cancel, path: indexPath, previous: previous}
	if _, e = s.Publish(boundary, []catalog.Bundle{fixture()}, now.Add(2*time.Second)); !errors.Is(e, context.Canceled) {
		t.Fatal("post-commit recovery ignored cancellation", e)
	}
	latest, e := s.Latest()
	if e != nil || latest.SnapshotID == initial.SnapshotID {
		t.Fatal("fixture did not reach committed catalog index", e)
	}
	if st := s.Status(now.Add(3 * time.Second)); !st.Ready || !st.Stale || st.LastFailure == nil {
		t.Fatalf("canceled recovery hid directory failure: %+v", st)
	}
}

// A corrupt/unreadable private status source must not turn a fresh snapshot healthy.
func TestUnreadableFailureRecordRemainsStale(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	if _, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, now); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(s.root, "failure.json"), 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, now.Add(time.Second)); e == nil {
		t.Fatal("unreadable recovery source reported successful publication")
	}
	if st := s.Status(now.Add(2 * time.Second)); !st.Ready || !st.Stale {
		t.Fatalf("unreadable failure source looked healthy: %+v", st)
	}
	// The status JSON remains readable; failure details are unavailable here.
	if b, _, e := s.ReadPublic("/v1/status.json"); e != nil || !json.Valid(b) {
		t.Fatal("private failure read error broke public status", e)
	}
}
