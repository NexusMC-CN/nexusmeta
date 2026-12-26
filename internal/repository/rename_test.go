package repository

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameContextCanceledKeepsSource(t *testing.T) {
	dir := t.TempDir()
	old, next := filepath.Join(dir, "old"), filepath.Join(dir, "next")
	if e := os.WriteFile(old, []byte("source"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := renameContext(ctx, old, next); !errors.Is(e, context.Canceled) {
		t.Fatalf("rename ignored cancellation: %v", e)
	}
	if b, e := os.ReadFile(old); e != nil || string(b) != "source" {
		t.Fatal("canceled rename changed source", e)
	}
	if _, e := os.Stat(next); !os.IsNotExist(e) {
		t.Fatal("canceled rename created destination", e)
	}
}

func TestRenameContextMissingSourceReturnsCause(t *testing.T) {
	dir := t.TempDir()
	e := renameContext(context.Background(), filepath.Join(dir, "missing"), filepath.Join(dir, "next"))
	if !os.IsNotExist(e) {
		t.Fatalf("missing source cause lost: %v", e)
	}
	var link *os.LinkError
	if !errors.As(e, &link) || link.Op != "rename" {
		t.Fatalf("rename operation cause lost: %T %v", e, e)
	}
}

func TestAtomicContextCanceledKeepsPriorEntry(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = s.atomic("v1/index.json", []byte("old")); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = s.atomicContext(ctx, "v1/index.json", []byte("new")); !errors.Is(e, context.Canceled) {
		t.Fatal("atomic index write ignored cancellation", e)
	}
	if b, e := os.ReadFile(filepath.Join(s.root, "v1", "index.json")); e != nil || string(b) != "old" {
		t.Fatal("canceled atomic write changed prior entry", e)
	}
}
