package input

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func zipped(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range names {
		f, e := w.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(`{"id":"example"}`)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestZIPReadsOnlyNamedMetadata(t *testing.T) {
	b := zipped(t, "fabric.mod.json", "assets/logo.png")
	p, e := OpenBytes(context.Background(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if len(p.Names()) != 2 || len(p.SHA256) != 64 || p.Size != int64(len(b)) {
		t.Fatal("missing evidence")
	}
	got, e := p.Read(context.Background(), "fabric.mod.json")
	if e != nil || !bytes.Contains(got, []byte("example")) {
		t.Fatal(e)
	}
	if _, e = p.Read(context.Background(), "../private"); e == nil {
		t.Fatal("read path escaped")
	}
}
func TestRejectsUnsafeAndDuplicatePaths(t *testing.T) {
	for _, names := range [][]string{{"../fabric.mod.json"}, {"/manifest.json"}, {"C:/manifest.json"}, {"a\\b"}, {"fabric.mod.json", "fabric.mod.json"}, {"CON"}, {"a/../b"}} {
		if p, e := OpenBytes(context.Background(), zipped(t, names...)); e == nil {
			p.Close()
			t.Fatalf("accepted %v", names)
		}
	}
}
func TestInputCancellationAndReadLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := OpenBytes(ctx, zipped(t, "x")); e == nil {
		t.Fatal("ignored cancellation")
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.Create("fabric.mod.json")
	_, _ = f.Write([]byte(strings.Repeat("a", (2<<20)+1)))
	_ = w.Close()
	p, e := OpenBytes(context.Background(), b.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if _, e = p.Read(context.Background(), "fabric.mod.json"); e == nil {
		t.Fatal("oversize metadata accepted")
	}
	if _, e = p.Read(ctx, "fabric.mod.json"); e == nil {
		t.Fatal("cancelled read accepted")
	}
}
func TestDirectoryAndDescriptor(t *testing.T) {
	root := t.TempDir()
	if e := os.WriteFile(filepath.Join(root, "pack.mcmeta"), []byte(`{"pack":{}}`), 0600); e != nil {
		t.Fatal(e)
	}
	p, e := Open(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if len(p.Names()) != 1 {
		t.Fatal(p.Names())
	}
	q, e := Open(context.Background(), filepath.Join(root, "pack.mcmeta"))
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	if !q.IsSingleFile() || p.IsSingleFile() {
		t.Fatal("wrong single descriptor mode")
	}
	if _, e = q.Read(context.Background(), "pack.mcmeta"); e != nil {
		t.Fatal(e)
	}
	// Symbolic links are rejected on platforms where the test can create one.
	if e = os.Symlink(filepath.Join(root, "pack.mcmeta"), filepath.Join(root, "link")); e == nil {
		if r, e := Open(context.Background(), root); e == nil {
			r.Close()
			t.Fatal("accepted symlink")
		}
	}
}
func TestZIPSpecialFilesRejected(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "manifest.json"}
	h.SetMode(os.ModeSymlink | 0777)
	f, _ := w.CreateHeader(h)
	_, _ = f.Write([]byte("secret"))
	_ = w.Close()
	if p, e := OpenBytes(context.Background(), b.Bytes()); e == nil {
		p.Close()
		t.Fatal("symlink accepted")
	}
}

func TestRejectsPortableCaseCollisionsAndChangedDirectoryFiles(t *testing.T) {
	if p, e := OpenBytes(context.Background(), zipped(t, "fabric.mod.json", "FABRIC.MOD.JSON")); e == nil {
		p.Close()
		t.Fatal("case collision accepted")
	}
	root := t.TempDir()
	filename := filepath.Join(root, "manifest.json")
	if e := os.WriteFile(filename, []byte("one"), 0600); e != nil {
		t.Fatal(e)
	}
	p, e := Open(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if e = os.WriteFile(filename, []byte("two"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = p.Read(context.Background(), "manifest.json"); e == nil {
		t.Fatal("changed evidence accepted")
	}
}
