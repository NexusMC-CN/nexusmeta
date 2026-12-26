package repository

import (
	"context"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

// Rehashing a manifest alone must not make a forged source record trusted.
func TestManifestRejectsForgedSourceMetadata(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*File)
	}{
		{"source digest", func(f *File) { f.Source.SHA256 = digest([]byte("other")) }},
		{"source URL", func(f *File) { f.Source.URL = "http://example.com/manifest.json" }},
		{"source time", func(f *File) { f.Source.FetchedAt = time.Time{} }},
		{"source type", func(f *File) { f.Source.ContentType = "text/html" }},
		{"source file MIME", func(f *File) { f.ContentType = "text/html" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			idx, err := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			m, _, err := s.manifest(idx.SnapshotID)
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for i := range m.Files {
				if m.Files[i].Source != nil {
					tc.mutate(&m.Files[i])
					found = true
					break
				}
			}
			if !found {
				t.Fatal("fixture lacks source file")
			}
			b := encode(m)
			id := digest(b)
			if err := writeFile(s.root+"/v1/snapshots/"+id+"/manifest.json", b); err != nil {
				t.Fatal(err)
			}
			for _, f := range m.Files {
				data, err := s.read("v1/snapshots/" + idx.SnapshotID + "/" + f.Path)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeFile(s.root+"/v1/snapshots/"+id+"/"+f.Path, data); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := s.ReadPublic("/v1/snapshots/" + id + "/manifest.json"); err == nil {
				t.Fatal("trusted a forged source metadata record")
			}
		})
	}
}
