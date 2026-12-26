//go:build windows

package repository

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

// The real Windows handle shares reads/writes but not deletion. It therefore
// prevents renaming the source until its owner closes it.
func holdWindowsRename(t *testing.T, path string) func() {
	t.Helper()
	name, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		t.Fatal(e)
	}
	h, e := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if e != nil {
		t.Fatal(e)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			if e := syscall.CloseHandle(h); e != nil {
				t.Error(e)
			}
		})
	}
	t.Cleanup(release)
	return release
}

func renameFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	old, next := filepath.Join(root, "stage"), filepath.Join(root, "snapshot")
	if e := os.Mkdir(old, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(old, "document.json"), []byte(`{"evidence":true}`), 0600); e != nil {
		t.Fatal(e)
	}
	return old, next
}

func TestRenameContextWindowsTransientDirectoryHandle(t *testing.T) {
	old, next := renameFixture(t)
	release := holdWindowsRename(t, old)
	if e := os.Rename(old, next); e == nil {
		t.Fatal("fixture did not block ordinary directory rename")
	}
	closed := make(chan struct{})
	timer := time.AfterFunc(40*time.Millisecond, func() {
		release()
		close(closed)
	})
	t.Cleanup(func() { timer.Stop() })
	if e := renameContext(context.Background(), old, next); e != nil {
		t.Fatal("transient Windows directory handle was not recovered", e)
	}
	<-closed
	if b, e := os.ReadFile(filepath.Join(next, "document.json")); e != nil || string(b) != `{"evidence":true}` {
		t.Fatal("renamed document changed", e)
	}
	if _, e := os.Stat(old); !os.IsNotExist(e) {
		t.Fatal("successful rename retained source", e)
	}
}

func TestRenameContextWindowsCancelDuringSharingViolation(t *testing.T) {
	old, next := renameFixture(t)
	holdWindowsRename(t, old)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	start := time.Now()
	if e := renameContext(ctx, old, next); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("held rename ignored context deadline", e)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("held rename did not stop promptly on context cancellation")
	}
	if _, e := os.Stat(old); e != nil {
		t.Fatal("canceled rename lost source", e)
	}
	if _, e := os.Stat(next); !os.IsNotExist(e) {
		t.Fatal("canceled rename switched destination", e)
	}
}

func TestRenameContextWindowsPersistentSharingViolationIsBounded(t *testing.T) {
	old, next := renameFixture(t)
	holdWindowsRename(t, old)
	start := time.Now()
	e := renameContext(context.Background(), old, next)
	var code syscall.Errno
	if !errors.As(e, &code) || (code != 5 && code != 32 && code != 33) {
		t.Fatalf("persistent sharing error cause lost: %T %v", e, e)
	}
	if elapsed := time.Since(start); elapsed < 600*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("persistent sharing retry budget not respected: %v", elapsed)
	}
	if _, e := os.Stat(old); e != nil {
		t.Fatal("persistent sharing failure lost source", e)
	}
	if _, e := os.Stat(next); !os.IsNotExist(e) {
		t.Fatal("persistent sharing failure switched destination", e)
	}
}

func TestAtomicContextWindowsCancelKeepsOldIndex(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = s.atomic("v1/index.json", []byte("old-index")); e != nil {
		t.Fatal(e)
	}
	holdWindowsRename(t, filepath.Join(s.root, "v1", "index.json"))
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if e = s.atomicContext(ctx, "v1/index.json", []byte("new-index")); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("index rename ignored context cancellation", e)
	}
	if b, e := os.ReadFile(filepath.Join(s.root, "v1", "index.json")); e != nil || string(b) != "old-index" {
		t.Fatal("canceled index rename changed prior entry", e)
	}
}

// Catch reporting a successful recovery while Windows still refuses replacing
// failure.json. The catalog index may commit, but the old failure must remain.
func TestCatalogRecoveryWindowsHeldFailureRecordRemainsStale(t *testing.T) {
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
	holdWindowsRename(t, filepath.Join(s.root, "failure.json"))
	if _, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, now.Add(2*time.Second)); e == nil {
		t.Fatal("held recovery marker write reported success")
	}
	latest, e := s.Latest()
	if e != nil || latest.SnapshotID == initial.SnapshotID {
		t.Fatal("fixture did not commit catalog before marker write", e)
	}
	if st := s.Status(now.Add(3 * time.Second)); !st.Ready || !st.Stale || st.LastFailure == nil {
		t.Fatalf("failed recovery marker write hid failure: %+v", st)
	}
}
