package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"
)

func TestPublishDocumentsRejectsBrokenInstallationSourceLinks(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := s.PublishDocuments(context.Background(), []Document{resourceDocument("baseline")}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	source := map[string]any{"kind": "version_detail", "url": "https://piston-meta.mojang.com/v1/packages/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/a.json", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "fetched_at": "2026-11-02T00:00:00Z"}
	for _, tc := range []struct {
		name      string
		sources   []any
		profile   map[string]any
		installer map[string]any
	}{
		{"index out of range", []any{source}, map[string]any{"kind": "vanilla", "source_index": 2}, nil},
		{"index negative", []any{source}, map[string]any{"kind": "vanilla", "source_index": -1}, nil},
		{"wrong role", []any{source}, map[string]any{"kind": "fabric_client", "source_index": 0}, nil},
		{"wrong installer hash", []any{source, map[string]any{"kind": "installer", "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "fetched_at": "2026-11-02T00:00:00Z"}}, map[string]any{"kind": "vanilla", "source_index": 0}, map[string]any{"input_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "source_index": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"schema_version": 1, "document_type": "installation_plan", "sources": tc.sources, "profiles": []any{tc.profile}, "installer": tc.installer})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.PublishDocuments(context.Background(), []Document{{Kind: "installations", Body: body}}, time.Now().UTC()); err == nil {
				t.Fatal("published broken source linkage")
			}
			latest, err := s.Latest()
			if err != nil || latest.SnapshotID != baseline.SnapshotID {
				t.Fatalf("failed publication changed index: %+v %v", latest, err)
			}
		})
	}
}

func TestInstallationSourceLinkAcceptsProfileWithOriginalHash(t *testing.T) {
	profile := json.RawMessage(`{"id":"1.20.1","mainClass":"Main"}`)
	hash := sha256.Sum256(profile)
	doc, err := json.Marshal(map[string]any{
		"schema_version": 1, "document_type": "installation_plan",
		"sources":  []any{map[string]any{"kind": "version_detail", "url": "https://piston-meta.mojang.com/example.json", "sha256": hex.EncodeToString(hash[:]), "fetched_at": "2026-11-02T00:00:00Z"}},
		"profiles": []any{map[string]any{"kind": "vanilla", "source_index": 0, "data": profile}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateDocument("installations", doc); err != nil {
		t.Fatal(err)
	}
}

func TestInstallationSourceLinkPreservesRawFetchHashWithWhitespace(t *testing.T) {
	// Report serialization reformats RawMessage, but the source SHA256 must
	// continue to describe the exact bytes fetched from the upstream.
	profile := json.RawMessage(`{ "id": "1.20.1",  "mainClass": "Main" }`)
	rawHash := sha256.Sum256(profile)
	plan := map[string]any{
		"schema_version": 1, "document_type": "installation_plan",
		"sources":  []any{map[string]any{"kind": "version_detail", "url": "https://piston-meta.mojang.com/example.json", "sha256": hex.EncodeToString(rawHash[:]), "fetched_at": "2026-11-02T00:00:00Z"}},
		"profiles": []any{map[string]any{"kind": "vanilla", "source_index": 0, "data": profile}},
	}
	doc, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := validateDocument("installations", doc); err != nil {
		t.Fatalf("reformatted report rejected original upstream hash: %v", err)
	}
}
