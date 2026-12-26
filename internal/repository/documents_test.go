package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"nexusmc.local/nexusmeta/internal/catalog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func resourceDocument(label string) Document {
	return Document{Kind: "resources", Body: json.RawMessage(fmt.Sprintf(`{"schema_version":1,"document_type":"resource_report","label":%q}`, label))}
}

func publicDocumentPath(idx Index, doc Document) string {
	return fmt.Sprintf("/v1/snapshots/%s/%s/%x.json", idx.SnapshotID, doc.Kind, sha256.Sum256(doc.Body))
}

// Catch requiring a catalog first, reformatting report bytes, or storing duplicates.
func TestPublishDocumentsWithoutCatalogAndDeduplicate(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	doc := resourceDocument("first")
	plan := Document{Kind: "installations", Body: json.RawMessage("{\n  \"schema_version\":1,\"document_type\":\"installation_plan\"\n}\n")}
	now := time.Date(2026, 10, 18, 12, 0, 0, 0, time.FixedZone("test", 8*60*60))
	idx, e := s.PublishDocuments(context.Background(), []Document{doc, plan, doc}, now)
	if e != nil {
		t.Fatal(e)
	}
	if !idx.PublishedAt.Equal(now) || idx.PublishedAt.Location() != time.UTC || idx.SchemaVersion != 1 {
		t.Fatalf("invalid index: %+v", idx)
	}
	m, _, e := s.manifest(idx.SnapshotID)
	if e != nil || len(m.Files) != 2 {
		t.Fatalf("expected two unique documents: %+v %v", m, e)
	}
	for _, d := range []Document{doc, plan} {
		b, ct, e := s.ReadPublic(publicDocumentPath(idx, d))
		if e != nil || ct != "application/json" || !bytes.Equal(b, d.Body) {
			t.Fatalf("report bytes or type changed: %q %s %v", b, ct, e)
		}
	}
	next := resourceDocument("second")
	idx, e = s.PublishDocuments(context.Background(), []Document{next, doc}, now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	m, _, e = s.manifest(idx.SnapshotID)
	if e != nil || len(m.Files) != 3 {
		t.Fatalf("expected retained and deduplicated documents: %+v %v", m, e)
	}
	dest := filepath.Join(t.TempDir(), "static")
	if e = s.Export(context.Background(), dest); e != nil {
		t.Fatal(e)
	}
	for _, d := range []Document{doc, plan, next} {
		p := publicDocumentPath(idx, d)
		b, e := os.ReadFile(filepath.Join(dest, filepath.FromSlash(strings.TrimPrefix(p, "/"))))
		if e != nil || !bytes.Equal(b, d.Body) {
			t.Fatalf("static report bytes changed: %s %v", p, e)
		}
	}
}

// Catch discarding catalog/source bytes on report publication or mixing old providers into sync.
func TestPublishDocumentsPreservesCatalogAndSyncPreservesReports(t *testing.T) {
	s, _ := Open(t.TempDir())
	minecraft := fixture()
	fabric := fixture()
	fabric.Catalog.Provider = "fabric"
	initial, e := s.Publish(context.Background(), []catalog.Bundle{minecraft, fabric}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	oldCatalog, _, _ := s.ReadPublic("/v1/snapshots/" + initial.SnapshotID + "/catalogs/minecraft.json")
	doc := resourceDocument("retained")
	reported, e := s.PublishDocuments(context.Background(), []Document{doc}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	gotCatalog, _, e := s.ReadPublic("/v1/snapshots/" + reported.SnapshotID + "/catalogs/minecraft.json")
	if e != nil || !bytes.Equal(gotCatalog, oldCatalog) {
		t.Fatal("catalog changed during report publication", e)
	}
	sources, e := s.CurrentSources()
	if e != nil || len(sources) != 2 || !bytes.Equal(sources[0].Body, minecraft.Sources[0].Body) {
		t.Fatal("sources not retained", e)
	}
	minecraft.Catalog.GameVersions[0].ID = "1.22"
	synced, e := s.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) {
		return []catalog.Bundle{minecraft}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if b, _, e := s.ReadPublic(publicDocumentPath(synced, doc)); e != nil || !bytes.Equal(b, doc.Body) {
		t.Fatal("sync lost report", e)
	}
	if _, _, e = s.ReadPublic("/v1/snapshots/" + synced.SnapshotID + "/catalogs/fabric.json"); !os.IsNotExist(e) {
		t.Fatal("sync retained an unselected provider", e)
	}
	sources, e = s.CurrentSources()
	if e != nil || len(sources) != 1 {
		t.Fatal("sync retained unselected provider sources", e)
	}
	if b, _, e := s.ReadPublic("/v1/snapshots/" + synced.SnapshotID + "/catalogs/minecraft.json"); e != nil || !bytes.Contains(b, []byte("1.22")) || !bytes.Contains(b, []byte("1.21")) || !bytes.Contains(b, []byte(initial.SnapshotID)) {
		t.Fatal("sync did not replace current declarations and mark missing history", e)
	}
}

// Catch accepting malformed/mismatched report headers or switching index on a failed batch.
func TestPublishDocumentsRejectsInvalidBodiesAndPreservesIndex(t *testing.T) {
	s, _ := Open(t.TempDir())
	initial, e := s.PublishDocuments(context.Background(), []Document{resourceDocument("good")}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	for name, doc := range map[string]Document{
		"unknown kind":        {Kind: "sources", Body: resourceDocument("bad").Body},
		"path kind":           {Kind: "../resources", Body: resourceDocument("bad").Body},
		"malformed":           {Kind: "resources", Body: json.RawMessage(`{`)},
		"array":               {Kind: "resources", Body: json.RawMessage(`[]`)},
		"null":                {Kind: "resources", Body: json.RawMessage(`null`)},
		"missing header":      {Kind: "resources", Body: json.RawMessage(`{}`)},
		"camel case":          {Kind: "resources", Body: json.RawMessage(`{"schemaVersion":1,"documentType":"resource_report"}`)},
		"uppercase header":    {Kind: "resources", Body: json.RawMessage(`{"SCHEMA_VERSION":1,"DOCUMENT_TYPE":"resource_report"}`)},
		"duplicate schema":    {Kind: "resources", Body: json.RawMessage(`{"schema_version":2,"schema_version":1,"document_type":"resource_report"}`)},
		"duplicate type":      {Kind: "resources", Body: json.RawMessage(`{"schema_version":1,"document_type":"installation_plan","document_type":"resource_report"}`)},
		"same duplicate":      {Kind: "resources", Body: json.RawMessage(`{"schema_version":1,"document_type":"resource_report","document_type":"resource_report"}`)},
		"wrong schema":        {Kind: "resources", Body: json.RawMessage(`{"schema_version":2,"document_type":"resource_report"}`)},
		"wrong schema type":   {Kind: "resources", Body: json.RawMessage(`{"schema_version":"1","document_type":"resource_report"}`)},
		"wrong resource type": {Kind: "resources", Body: json.RawMessage(`{"schema_version":1,"document_type":"installation_plan"}`)},
		"wrong plan type":     {Kind: "installations", Body: resourceDocument("bad").Body},
	} {
		t.Run(name, func(t *testing.T) {
			if _, e := s.PublishDocuments(context.Background(), []Document{resourceDocument("must not leak"), doc}, time.Now()); e == nil {
				t.Fatal("invalid report published")
			}
			latest, e := s.Latest()
			if e != nil || latest.SnapshotID != initial.SnapshotID {
				t.Fatal("failed report changed index", e)
			}
		})
	}
	if _, e = s.PublishDocuments(context.Background(), nil, time.Now()); e == nil {
		t.Fatal("empty publication accepted")
	}
}

// Catch trusting corrupted retained bytes or replacing the index while preserving invalid data.
func TestPublishDocumentsRejectsCorruptedCurrentSnapshot(t *testing.T) {
	for _, report := range []bool{false, true} {
		t.Run(fmt.Sprint(report), func(t *testing.T) {
			s, _ := Open(t.TempDir())
			idx, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now())
			if e != nil {
				t.Fatal(e)
			}
			doc := resourceDocument("old")
			idx, e = s.PublishDocuments(context.Background(), []Document{doc}, time.Now())
			if e != nil {
				t.Fatal(e)
			}
			oldIndex, _ := os.ReadFile(filepath.Join(s.root, "v1", "index.json"))
			p := "/v1/snapshots/" + idx.SnapshotID + "/catalogs/minecraft.json"
			if report {
				p = publicDocumentPath(idx, doc)
			}
			if e := os.WriteFile(filepath.Join(s.root, filepath.FromSlash(strings.TrimPrefix(p, "/"))), []byte("{}"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = s.PublishDocuments(context.Background(), []Document{resourceDocument("new")}, time.Now()); e == nil {
				t.Fatal("published with corrupt current snapshot")
			}
			if _, e = s.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) { return []catalog.Bundle{fixture()}, nil }); e == nil {
				t.Fatal("sync accepted corrupt current snapshot")
			}
			newIndex, _ := os.ReadFile(filepath.Join(s.root, "v1", "index.json"))
			if !bytes.Equal(oldIndex, newIndex) {
				t.Fatal("corruption failure replaced index")
			}
		})
	}
}

// Catch a separate report lock, ignored cancellation, and publishing through a symlink.
func TestPublishDocumentsWriterLockCancellationAndSymlink(t *testing.T) {
	s, _ := Open(t.TempDir())
	doc := resourceDocument("first")
	initial, e := s.PublishDocuments(context.Background(), []Document{doc}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	unlock, e := s.lock()
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.PublishDocuments(context.Background(), []Document{resourceDocument("blocked")}, time.Now()); e == nil {
		t.Error("report ignored held writer lock")
	}
	unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := s.PublishDocuments(ctx, []Document{resourceDocument("canceled")}, time.Now()); !errors.Is(e, context.Canceled) {
		t.Fatal("report ignored cancellation", e)
	}
	boundary := &cancelAtBoundary{Context: context.Background()}
	if _, e := s.PublishDocuments(boundary, []Document{resourceDocument("boundary")}, time.Now()); !errors.Is(e, context.Canceled) {
		t.Fatal("report ignored cancellation before commit", e)
	}
	if latest, e := s.Latest(); e != nil || latest.SnapshotID != initial.SnapshotID {
		t.Fatal("failed write changed index", e)
	}
	p := filepath.Join(s.root, filepath.FromSlash(strings.TrimPrefix(publicDocumentPath(initial, doc), "/")))
	outside := filepath.Join(t.TempDir(), "report.json")
	if e := os.WriteFile(outside, doc.Body, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, p); e != nil {
		t.Skip("symlinks unavailable:", e)
	}
	if _, _, e := s.ReadPublic(publicDocumentPath(initial, doc)); e == nil {
		t.Fatal("symlink report served")
	}
	if _, e := s.PublishDocuments(context.Background(), []Document{resourceDocument("new")}, time.Now()); e == nil {
		t.Fatal("symlink report retained")
	}
}

// Catch retaining the old 165-file bound, admitting a 1025th unique report, or failing to deduplicate before budgets.
func TestPublishDocumentsFileBudget(t *testing.T) {
	s, _ := Open(t.TempDir())
	docs := make([]Document, 1024)
	for i := range docs {
		docs[i] = resourceDocument(fmt.Sprint(i))
	}
	docs = append(docs, docs[0])
	idx, e := s.PublishDocuments(context.Background(), docs, time.Now())
	if e != nil {
		t.Fatal("1024 unique reports rejected", e)
	}
	if _, e = s.PublishDocuments(context.Background(), []Document{resourceDocument("overflow")}, time.Now()); !errors.Is(e, errLimits) {
		t.Fatal("1025th report accepted", e)
	}
	if latest, e := s.Latest(); e != nil || latest.SnapshotID != idx.SnapshotID {
		t.Fatal("file budget failure changed index", e)
	}
}

// Catch measuring re-encoded bytes instead of raw JSON or allowing snapshots beyond 64MiB.
func TestPublishDocumentsByteBudgets(t *testing.T) {
	s, _ := Open(t.TempDir())
	doc := resourceDocument("")
	doc.Body = append(doc.Body, bytes.Repeat([]byte(" "), (4<<20)-len(doc.Body))...)
	idx, e := s.PublishDocuments(context.Background(), []Document{doc}, time.Now())
	if e != nil {
		t.Fatal("4MiB report boundary rejected", e)
	}
	tooLarge := Document{Kind: doc.Kind, Body: append(append(json.RawMessage(nil), doc.Body...), ' ')}
	if _, e = s.PublishDocuments(context.Background(), []Document{tooLarge}, time.Now()); !errors.Is(e, errLimits) {
		t.Fatal("report over 4MiB accepted", e)
	}
	docs := make([]Document, 16)
	for i := range docs {
		docs[i] = resourceDocument(fmt.Sprint(i))
		docs[i].Body = append(docs[i].Body, bytes.Repeat([]byte(" "), (4<<20)-len(docs[i].Body))...)
	}
	// The retained 4MiB report plus sixteen new reports exceeds the aggregate budget.
	if _, e = s.PublishDocuments(context.Background(), docs, time.Now()); !errors.Is(e, errLimits) {
		t.Fatal("snapshot over 64MiB accepted", e)
	}
	if latest, e := s.Latest(); e != nil || latest.SnapshotID != idx.SnapshotID {
		t.Fatal("byte budget failure changed index", e)
	}
}
