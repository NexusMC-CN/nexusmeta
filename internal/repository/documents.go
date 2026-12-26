package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

const documentByteLimit = 4 << 20
const snapshotFileLimit = 1024

// Document holds the original report JSON; its bytes determine the immutable path.
type Document struct {
	Kind string
	Body json.RawMessage
}

func (s *Store) PublishDocuments(ctx context.Context, documents []Document, now time.Time) (Index, error) {
	unlock, e := s.lock()
	if e != nil {
		return Index{}, e
	}
	defer unlock()
	if e = ctx.Err(); e != nil {
		return Index{}, e
	}
	if len(documents) == 0 {
		return Index{}, errors.New("empty publication")
	}
	// Validate the entire batch before reading retained data or creating a stage.
	newFiles := make([]snapshotFile, 0, min(len(documents), snapshotFileLimit))
	seen := make(map[string]bool)
	var newBytes int64
	for _, d := range documents {
		if e = ctx.Err(); e != nil {
			return Index{}, e
		}
		if e = validateDocument(d.Kind, d.Body); e != nil {
			return Index{}, e
		}
		hash := digest(d.Body)
		p := d.Kind + "/" + hash + ".json"
		if !seen[p] {
			newBytes += int64(len(d.Body))
			if len(newFiles) == snapshotFileLimit || newBytes > snapshotByteLimit {
				return Index{}, errLimits
			}
			newFiles = append(newFiles, snapshotFile{File: File{Path: p, SHA256: hash, Size: int64(len(d.Body)), ContentType: "application/json"}, Body: d.Body})
			seen[p] = true
		}
	}
	files, e := s.retainedFiles(ctx, false)
	if e != nil {
		return Index{}, e
	}
	retained := make(map[string]bool, len(files))
	for _, f := range files {
		retained[f.Path] = true
	}
	for _, f := range newFiles {
		// Existing content-addressed paths already carry identical verified bytes.
		if !retained[f.Path] {
			files = append(files, f)
		}
	}
	var providers []ProviderStatus
	var catalogRefresh *RefreshRun
	if idx, err := s.latestContext(ctx); err == nil {
		manifest, _, err := s.manifestContext(ctx, idx.SnapshotID)
		if err != nil {
			return Index{}, err
		}
		providers = inheritProviderStatuses(manifest.Providers, idx.SnapshotID)
		catalogRefresh = manifest.CatalogRefresh
	} else if !errors.Is(err, ErrNotReady) {
		return Index{}, err
	}
	return s.publishSnapshot(ctx, files, now.UTC(), providers, catalogRefresh)
}

func documentKind(p string) string {
	for _, kind := range []string{"resources", "installations"} {
		if strings.HasPrefix(p, kind+"/") {
			return kind
		}
	}
	return ""
}

func validateDocument(kind string, body []byte) error {
	var expected string
	switch kind {
	case "resources":
		expected = "resource_report"
	case "installations":
		expected = "installation_plan"
	default:
		return errors.New("unsupported document kind")
	}
	if len(body) > documentByteLimit {
		return errLimits
	}
	// Match exact top-level keys and reject duplicate discriminators instead of
	// accepting encoding/json's case folding or last-value-wins map semantics.
	d := json.NewDecoder(bytes.NewReader(body))
	start, e := d.Token()
	if e != nil || start != json.Delim('{') {
		return errors.New("invalid document header")
	}
	versionSeen, typeSeen := false, false
	var sources, profiles, installer json.RawMessage
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return errors.New("invalid document header")
		}
		var value json.RawMessage
		if e = d.Decode(&value); e != nil {
			return errors.New("invalid document header")
		}
		switch key {
		case "sources":
			if sources != nil {
				return errors.New("duplicate document sources")
			}
			sources = value
		case "profiles":
			if profiles != nil {
				return errors.New("duplicate document profiles")
			}
			profiles = value
		case "installer":
			if installer != nil {
				return errors.New("duplicate document installer")
			}
			installer = value
		case "schema_version":
			var version int
			if versionSeen || json.Unmarshal(value, &version) != nil || version != 1 {
				return errors.New("invalid document header")
			}
			versionSeen = true
		case "document_type":
			var documentType string
			if typeSeen || json.Unmarshal(value, &documentType) != nil || documentType != expected {
				return errors.New("invalid document header")
			}
			typeSeen = true
		}
	}
	end, e := d.Token()
	if e != nil || end != json.Delim('}') || !versionSeen || !typeSeen {
		return errors.New("invalid document header")
	}
	var trailing json.RawMessage
	if e = d.Decode(&trailing); !errors.Is(e, io.EOF) {
		return errors.New("invalid document header")
	}
	if kind == "installations" {
		return validateInstallationSources(sources, profiles, installer)
	}
	return nil
}

type snapshotFile struct {
	File
	Body []byte
}

// Retained entries pass the same full snapshot verification used by HTTP/export.
// A missing index is the only condition that allows a first publication.
func (s *Store) retainedFiles(ctx context.Context, reportsOnly bool) ([]snapshotFile, error) {
	idx, e := s.latestContext(ctx)
	if errors.Is(e, ErrNotReady) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	m, _, e := s.manifestContext(ctx, idx.SnapshotID)
	if e != nil {
		return nil, e
	}
	files := make([]snapshotFile, 0, len(m.Files))
	for _, f := range m.Files {
		if reportsOnly && documentKind(f.Path) == "" {
			continue
		}
		body, e := s.readContext(ctx, "v1/snapshots/"+idx.SnapshotID+"/"+f.Path)
		if e != nil {
			return nil, e
		}
		if int64(len(body)) != f.Size || digest(body) != f.SHA256 {
			return nil, errors.New("retained file checksum mismatch")
		}
		files = append(files, snapshotFile{File: f, Body: body})
	}
	return files, nil
}
