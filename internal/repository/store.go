package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"nexusmc.local/nexusmeta/internal/catalog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const snapshotByteLimit int64 = 64 << 20

var ErrNotReady = errors.New("metadata is not ready")
var idPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Index struct {
	SchemaVersion int       `json:"schemaVersion"`
	SnapshotID    string    `json:"snapshotId"`
	ManifestURL   string    `json:"manifestUrl"`
	PublishedAt   time.Time `json:"publishedAt"`
}
type File struct {
	Path        string          `json:"path"`
	SHA256      string          `json:"sha256"`
	Size        int64           `json:"size"`
	ContentType string          `json:"contentType"`
	Provider    string          `json:"provider"`
	Source      *catalog.Source `json:"source,omitempty"`
}
type Manifest struct {
	SchemaVersion  int              `json:"schemaVersion"`
	CreatedAt      time.Time        `json:"createdAt"`
	Files          []File           `json:"files"`
	Providers      []ProviderStatus `json:"providers,omitempty"`
	CatalogRefresh *RefreshRun      `json:"catalogRefresh,omitempty"`
}
type ProviderStatus struct {
	Provider         string     `json:"provider"`
	State            string     `json:"state"`
	OriginSnapshotID string     `json:"originSnapshotId,omitempty"`
	SourceFetchedAt  *time.Time `json:"sourceFetchedAt,omitempty"`
	Historical       bool       `json:"historical,omitempty"`
}
type Failure struct {
	At   time.Time `json:"at"`
	Code string    `json:"code"`
}
type Status struct {
	Ready          bool             `json:"ready"`
	LastAttempt    *time.Time       `json:"lastAttempt,omitempty"`
	LastSuccess    *time.Time       `json:"lastSuccess,omitempty"`
	LastFailure    *Failure         `json:"lastFailure,omitempty"`
	AgeSeconds     int64            `json:"ageSeconds"`
	Stale          bool             `json:"stale"`
	Partial        bool             `json:"partial,omitempty"`
	Providers      []ProviderStatus `json:"providers,omitempty"`
	CatalogRefresh *RefreshRun      `json:"catalogRefresh,omitempty"`
}
type Store struct{ root string }

func Open(root string) (*Store, error) {
	abs, e := filepath.Abs(root)
	if e != nil {
		return nil, e
	}
	if e = rejectLinks(abs); e != nil {
		return nil, e
	}
	if e = os.MkdirAll(abs, 0700); e != nil {
		return nil, e
	}
	return &Store{abs}, nil
}

// The data directory must be writable only by its owner. Symlinks are never served.
func rejectLinks(p string) error {
	for {
		i, e := os.Lstat(p)
		if e == nil && i.Mode()&os.ModeSymlink != 0 {
			return errors.New("symlink path refused")
		}
		if e != nil && !errors.Is(e, fs.ErrNotExist) {
			return e
		}
		next := filepath.Dir(p)
		if next == p {
			break
		}
		p = next
	}
	return nil
}
func (s *Store) lock() (func(), error) {
	if e := rejectLinks(s.root); e != nil {
		return nil, e
	}
	p := filepath.Join(s.root, "writer.lock")
	f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, fmt.Errorf("writer lock unavailable: stop all sync writers, verify no writer remains, then remove writer.lock offline: %w", e)
	}
	_, e = fmt.Fprintf(f, "pid=%d\n", os.Getpid())
	ce := f.Close()
	if e != nil || ce != nil {
		os.Remove(p)
		return nil, errors.Join(e, ce)
	}
	return func() { _ = os.Remove(p) }, nil
}
func (s *Store) Publish(ctx context.Context, b []catalog.Bundle, now time.Time) (Index, error) {
	unlock, e := s.lock()
	if e != nil {
		return Index{}, e
	}
	defer unlock()
	return s.publish(ctx, b, now.UTC(), "publish", now.UTC())
}
func (s *Store) Synchronize(ctx context.Context, fetch func(context.Context) ([]catalog.Bundle, error)) (Index, error) {
	unlock, e := s.lock()
	if e != nil {
		return Index{}, e
	}
	defer unlock()
	startedAt := time.Now().UTC()
	b, e := fetch(ctx)
	var idx Index
	if e == nil {
		idx, e = s.publish(ctx, b, time.Now().UTC(), "sync", startedAt)
	}
	if e != nil {
		e = errors.Join(e, s.recordFailure(time.Now().UTC(), "sync_failed"))
	}
	return idx, e
}
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func encode(v any) []byte    { b, _ := json.MarshalIndent(v, "", "  "); return append(b, '\n') }
func writeFile(p string, b []byte) error {
	if e := rejectLinks(p); e != nil {
		return e
	}
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func (s *Store) publish(ctx context.Context, bundles []catalog.Bundle, now time.Time, mode string, startedAt time.Time) (Index, error) {
	previous, _, _, err := s.loadProviders(ctx)
	if err != nil {
		return Index{}, err
	}
	statuses := make([]ProviderStatus, 0, len(bundles))
	for i := range bundles {
		bundle := &bundles[i]
		if err := catalog.Validate(*bundle); err != nil {
			return Index{}, err
		}
		if old, exists := previous[bundle.Catalog.Provider]; exists {
			merged, err := catalog.BackfillVersions(bundle.Catalog, old.bundle.Catalog, old.status.OriginSnapshotID)
			if err != nil {
				return Index{}, err
			}
			bundle.Catalog = merged
		}
		statuses = append(statuses, ProviderStatus{Provider: bundle.Catalog.Provider, State: "refreshed", SourceFetchedAt: timePointer(sourceTime(*bundle)), Historical: historical(*bundle)})
	}
	selected := make([]string, 0, len(statuses))
	for _, status := range statuses {
		selected = append(selected, status.Provider)
	}
	run := newRefreshRun(mode, startedAt, now, selected, nil)
	return s.publishWithStatuses(ctx, bundles, now, statuses, true, &run)
}

func (s *Store) publishWithStatuses(ctx context.Context, bundles []catalog.Bundle, now time.Time, statuses []ProviderStatus, recoverFailure bool, run *RefreshRun) (Index, error) {
	if e := ctx.Err(); e != nil {
		return Index{}, e
	}
	if len(bundles) == 0 {
		return Index{}, errors.New("empty publication")
	}
	seen := map[string]bool{}
	for _, b := range bundles {
		if e := catalog.Validate(b); e != nil {
			return Index{}, e
		}
		if seen[b.Catalog.Provider] {
			return Index{}, errors.New("duplicate provider")
		}
		seen[b.Catalog.Provider] = true
	}
	files, e := s.retainedFiles(ctx, true)
	if e != nil {
		return Index{}, e
	}
	add := func(p, ct, provider string, b []byte, source *catalog.Source) {
		files = append(files, snapshotFile{File: File{Path: p, SHA256: digest(b), Size: int64(len(b)), ContentType: ct, Provider: provider, Source: source}, Body: b})
	}
	for _, bundle := range bundles {
		p := bundle.Catalog.Provider
		add("catalogs/"+p+".json", "application/json", p, encode(bundle.Catalog), nil)
		for i, src := range bundle.Sources {
			if !allowedTextSource(p, src.URL, src.ContentType) {
				return Index{}, errors.New("unsupported raw text source")
			}
			contentType, typeErr := sourceType(src.Body, src.ContentType)
			if typeErr != nil {
				return Index{}, typeErr
			}
			ext := "json"
			if strings.Contains(src.ContentType, "xml") {
				ext = "xml"
			} else if contentType == "text/plain" {
				ext = "txt"
			}
			srcCopy := src
			srcCopy.Body = nil
			add(fmt.Sprintf("sources/%s/%d.%s", p, i, ext), contentType, p, src.Body, &srcCopy)
		}
	}
	idx, e := s.publishSnapshot(ctx, files, now, statuses, run)
	if e != nil {
		return Index{}, e
	}
	if recoverFailure {
		if e = s.recoverFailure(ctx, idx.SnapshotID); e != nil {
			return Index{}, fmt.Errorf("catalog recovery failed after index commit: %w", e)
		}
	}
	return idx, nil
}

// Both catalogs and reports use one bounded staging and atomic index protocol.
func (s *Store) publishSnapshot(ctx context.Context, files []snapshotFile, now time.Time, providers []ProviderStatus, run *RefreshRun) (Index, error) {
	if e := ctx.Err(); e != nil {
		return Index{}, e
	}
	if len(files) == 0 || len(files) > snapshotFileLimit {
		return Index{}, errLimits
	}
	var stagedBytes int64
	for _, f := range files {
		stagedBytes += int64(len(f.Body))
		if stagedBytes > snapshotByteLimit {
			return Index{}, errLimits
		}
	}
	stage, e := os.MkdirTemp(s.root, ".stage-")
	if e != nil {
		return Index{}, e
	}
	defer os.RemoveAll(stage)
	m := Manifest{SchemaVersion: 1, CreatedAt: now, Providers: providers, CatalogRefresh: run}
	for _, f := range files {
		if e = ctx.Err(); e != nil {
			return Index{}, e
		}
		if e = writeFile(filepath.Join(stage, filepath.FromSlash(f.Path)), f.Body); e != nil {
			return Index{}, e
		}
		m.Files = append(m.Files, f.File)
	}
	mb := encode(m)
	id := digest(mb)
	if e = writeFile(filepath.Join(stage, "manifest.json"), mb); e != nil {
		return Index{}, e
	}
	snapRoot := filepath.Join(s.root, "v1", "snapshots")
	if e = rejectLinks(snapRoot); e != nil {
		return Index{}, e
	}
	if e = os.MkdirAll(snapRoot, 0700); e != nil {
		return Index{}, e
	}
	dest := filepath.Join(snapRoot, id)
	if _, e = os.Lstat(dest); errors.Is(e, fs.ErrNotExist) {
		if e = syncTree(stage); e != nil {
			return Index{}, e
		}
		if e = renameContext(ctx, stage, dest); e != nil {
			return Index{}, e
		}
	} else if e != nil {
		return Index{}, e
	}
	if e = syncDirectory(snapRoot); e != nil {
		return Index{}, e
	}
	if e = syncDirectory(filepath.Dir(snapRoot)); e != nil {
		return Index{}, e
	}
	if e = syncDirectory(s.root); e != nil {
		return Index{}, e
	}
	if _, _, e = s.manifestContext(ctx, id); e != nil {
		return Index{}, e
	}
	if e = ctx.Err(); e != nil {
		return Index{}, e
	}
	idx := Index{1, id, "/v1/snapshots/" + id + "/manifest.json", now}
	if e = s.atomicContext(ctx, "v1/index.json", encode(idx)); e != nil {
		return Index{}, e
	}
	return idx, nil
}
func (s *Store) atomic(rel string, b []byte) error {
	return s.atomicContext(context.Background(), rel, b)
}
func (s *Store) atomicContext(ctx context.Context, rel string, b []byte) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	p := filepath.Join(s.root, filepath.FromSlash(rel))
	if e := rejectLinks(p); e != nil {
		return e
	}
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".entry-")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return e
	}
	if e = renameContext(ctx, tmp, p); e != nil {
		return e
	}
	return committedSync(filepath.Dir(p))
}
func (s *Store) read(rel string) ([]byte, error) { return s.readContext(context.Background(), rel) }
func (s *Store) readContext(ctx context.Context, rel string) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	p := filepath.Join(s.root, filepath.FromSlash(rel))
	if e := rejectLinks(p); e != nil {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return nil, e
	}
	limit := int64(64 << 20)
	if strings.Contains(rel, "/sources/") {
		limit = 16 << 20
	}
	if strings.Contains(rel, "/resources/") || strings.Contains(rel, "/installations/") {
		limit = documentByteLimit
	}
	if strings.HasSuffix(rel, "/manifest.json") {
		limit = 4 << 20
	}
	if rel == "v1/index.json" || rel == "failure.json" {
		limit = 64 << 10
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid file")
	}
	return readBounded(ctx, f, limit)
}
func validPath(p string) bool {
	return p != "" && !strings.Contains(p, "\\") && !strings.Contains(p, ":") && !strings.HasPrefix(p, "/") && filepath.ToSlash(filepath.Clean(p)) == p && p != ".." && !strings.HasPrefix(p, "../")
}
func (s *Store) manifest(id string) (Manifest, []byte, error) {
	return s.manifestContext(context.Background(), id)
}
func (s *Store) manifestContext(ctx context.Context, id string) (Manifest, []byte, error) {
	var m Manifest
	if !idPattern.MatchString(id) {
		return m, nil, fs.ErrNotExist
	}
	base := "v1/snapshots/" + id + "/"
	b, e := s.readContext(ctx, base+"manifest.json")
	if e != nil {
		return m, nil, e
	}
	if digest(b) != id {
		return m, nil, errors.New("manifest checksum mismatch")
	}
	if e = json.Unmarshal(b, &m); e != nil {
		return m, nil, e
	}
	if m.SchemaVersion != 1 || len(m.Files) == 0 {
		return m, nil, errors.New("invalid manifest")
	}
	if e = validateProviderStatuses(m); e != nil {
		return m, nil, e
	}
	if e = validateRefreshRun(m); e != nil {
		return m, nil, e
	}
	if len(m.Files) > snapshotFileLimit {
		return m, nil, errLimits
	}
	var total int64
	for _, f := range m.Files {
		limit := int64(64 << 20)
		if strings.HasPrefix(f.Path, "sources/") {
			limit = 16 << 20
		}
		if documentKind(f.Path) != "" {
			limit = documentByteLimit
		}
		if f.Size < 0 || f.Size > limit {
			return m, nil, errLimits
		}
		total += f.Size
		if total > snapshotByteLimit {
			return m, nil, errLimits
		}
	}
	seen := map[string]bool{}
	for _, f := range m.Files {
		kind := documentKind(f.Path)
		if !validPath(f.Path) || (!strings.HasPrefix(f.Path, "catalogs/") && !strings.HasPrefix(f.Path, "sources/") && kind == "") || seen[f.Path] {
			return m, nil, errors.New("invalid manifest reference")
		}
		if kind != "" && (f.Path != kind+"/"+f.SHA256+".json" || !idPattern.MatchString(f.SHA256) || f.ContentType != "application/json" || f.Source != nil) {
			return m, nil, errors.New("invalid document reference")
		}
		seen[f.Path] = true
		fb, e := s.readContext(ctx, base+f.Path)
		if e != nil {
			return m, nil, e
		}
		if int64(len(fb)) != f.Size || digest(fb) != f.SHA256 {
			return m, nil, errors.New("file checksum mismatch")
		}
		if strings.HasPrefix(f.Path, "sources/") {
			if f.Source == nil || !validProvider(f.Provider) || !strings.HasPrefix(f.Path, "sources/"+f.Provider+"/") || f.Source.SHA256 != f.SHA256 || f.Source.FetchedAt.IsZero() || len(f.Source.ContentType) > 256 || len(f.Source.ETag) > 1024 || len(f.Source.LastModified) > 1024 || strings.ContainsAny(f.Source.ContentType+f.Source.ETag+f.Source.LastModified, "\r\n\x00") {
				return m, nil, errors.New("invalid source metadata")
			}
			address, parseErr := url.Parse(f.Source.URL)
			if parseErr != nil || len(f.Source.URL) > 4096 || address.Scheme != "https" || address.Hostname() == "" || address.User != nil || address.Fragment != "" || strings.ContainsAny(f.Source.URL, "\r\n\x00") {
				return m, nil, errors.New("invalid source URL")
			}
			safeType, typeErr := sourceType(fb, f.Source.ContentType)
			if typeErr != nil || f.ContentType != safeType || !allowedTextSource(f.Provider, f.Source.URL, f.Source.ContentType) {
				return m, nil, errors.New("invalid source content type")
			}
		}
		if kind != "" {
			if e = validateDocument(kind, fb); e != nil {
				return m, nil, e
			}
		}
	}
	return m, b, nil
}
func (s *Store) Latest() (Index, error) { return s.latestContext(context.Background()) }
func (s *Store) latestContext(ctx context.Context) (Index, error) {
	var idx Index
	b, e := s.readContext(ctx, "v1/index.json")
	if errors.Is(e, fs.ErrNotExist) {
		return idx, ErrNotReady
	}
	if e != nil {
		return idx, e
	}
	if e = json.Unmarshal(b, &idx); e != nil {
		return idx, e
	}
	if idx.SchemaVersion != 1 || idx.ManifestURL != "/v1/snapshots/"+idx.SnapshotID+"/manifest.json" {
		return idx, errors.New("invalid index")
	}
	_, _, e = s.manifestContext(ctx, idx.SnapshotID)
	return idx, e
}
func (s *Store) RecordFailure(now time.Time, code string) error {
	u, e := s.lock()
	if e != nil {
		return e
	}
	defer u()
	return s.recordFailure(now, code)
}
func (s *Store) recordFailure(now time.Time, code string) error {
	if !regexp.MustCompile(`^[a-z_]{1,64}$`).MatchString(code) {
		return errors.New("invalid failure code")
	}
	return s.atomic("failure.json", encode(Failure{now.UTC(), code}))
}
func (s *Store) Status(now time.Time) Status {
	st, _ := s.statusContext(context.Background(), now)
	return st
}
func (s *Store) statusContext(ctx context.Context, now time.Time) (Status, error) {
	st := Status{Stale: true}
	idx, e := s.latestContext(ctx)
	if e == nil {
		st.Ready = true
		st.LastSuccess = &idx.PublishedAt
		st.LastAttempt = &idx.PublishedAt
		st.AgeSeconds = int64(now.Sub(idx.PublishedAt).Seconds())
		if st.AgeSeconds < 0 {
			st.AgeSeconds = 0
		}
		st.Stale = st.AgeSeconds > 86400
		manifest, _, manifestErr := s.manifestContext(ctx, idx.SnapshotID)
		if manifestErr == nil {
			st.Providers = manifest.Providers
			st.CatalogRefresh = manifest.CatalogRefresh
			// A newer report advances index.PublishedAt without refreshing catalog
			// sources. Read source times from files so legacy manifests without
			// provider statuses are covered; AgeSeconds remains snapshot age.
			for _, file := range manifest.Files {
				if file.Source != nil && now.Sub(file.Source.FetchedAt) > 24*time.Hour {
					st.Stale = true
				}
			}
			for _, provider := range manifest.Providers {
				if provider.State != "refreshed" || provider.Historical {
					st.Partial = true
				}
			}
			st.Stale = st.Stale || st.Partial
		} else {
			st.Stale = true
		}
	}
	b, e := s.readContext(ctx, "failure.json")
	var f failureRecord
	if e == nil && json.Unmarshal(b, &f) == nil {
		st.LastFailure = &f.Failure
		if st.LastAttempt == nil || f.At.After(*st.LastAttempt) {
			st.LastAttempt = &f.At
		}
		st.Stale = st.Stale || !f.recovered()
	} else if !errors.Is(e, fs.ErrNotExist) {
		st.Stale = true
	}
	return st, ctx.Err()
}
func (s *Store) ReadPublic(p string) ([]byte, string, error) {
	return s.ReadPublicContext(context.Background(), p)
}
func (s *Store) ReadPublicContext(ctx context.Context, p string) ([]byte, string, error) {
	if e := ctx.Err(); e != nil {
		return nil, "", e
	}
	if p == "/v1/index.json" {
		idx, e := s.latestContext(ctx)
		if e != nil {
			return nil, "", e
		}
		return encode(idx), "application/json", nil
	}
	if p == "/v1/status.json" {
		st, e := s.statusContext(ctx, time.Now().UTC())
		if e != nil {
			return nil, "", e
		}
		return encode(st), "application/json", nil
	}
	parts := strings.Split(strings.TrimPrefix(p, "/v1/snapshots/"), "/")
	if !strings.HasPrefix(p, "/v1/snapshots/") || len(parts) < 2 {
		return nil, "", fs.ErrNotExist
	}
	id := parts[0]
	m, b, e := s.manifestContext(ctx, id)
	if e != nil {
		return nil, "", e
	}
	rel := strings.Join(parts[1:], "/")
	if rel == "manifest.json" {
		return b, "application/json", nil
	}
	for _, f := range m.Files {
		if rel == f.Path {
			b, e = s.readContext(ctx, "v1/snapshots/"+id+"/"+rel)
			if e == nil && digest(b) != f.SHA256 {
				e = errors.New("file checksum mismatch")
			}
			return b, f.ContentType, e
		}
	}
	return nil, "", fs.ErrNotExist
}
func (s *Store) Export(ctx context.Context, destination string) error {
	dest, e := filepath.Abs(destination)
	if e != nil {
		return e
	}
	if strings.EqualFold(filepath.VolumeName(s.root), filepath.VolumeName(dest)) {
		rel, relErr := filepath.Rel(s.root, dest)
		if relErr != nil {
			return relErr
		}
		if rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..") {
			return errors.New("export must be outside source")
		}
	}
	if e = rejectLinks(dest); e != nil {
		return e
	}
	if entries, e := os.ReadDir(dest); e == nil {
		if len(entries) != 0 {
			return errors.New("export destination is not empty")
		}
	} else if !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	idx, e := s.latestContext(ctx)
	if e != nil {
		return e
	}
	m, mb, e := s.manifestContext(ctx, idx.SnapshotID)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(dest, 0755); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(filepath.Dir(dest), ".export-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	base := "v1/snapshots/" + idx.SnapshotID + "/"
	for _, f := range m.Files {
		if e = ctx.Err(); e != nil {
			return e
		}
		b, e := s.readContext(ctx, base+f.Path)
		if e != nil {
			return e
		}
		if digest(b) != f.SHA256 {
			return errors.New("export checksum mismatch")
		}
		if e = writeFile(filepath.Join(stage, filepath.FromSlash(base+f.Path)), b); e != nil {
			return e
		}
	}
	status, statusErr := s.statusContext(ctx, time.Now().UTC())
	if statusErr != nil {
		return statusErr
	}
	for p, b := range map[string][]byte{base + "manifest.json": mb, "v1/index.json": encode(idx), "v1/status.json": encode(status)} {
		if e = writeFile(filepath.Join(stage, filepath.FromSlash(p)), b); e != nil {
			return e
		}
	}
	if e = ctx.Err(); e != nil {
		return e
	} // Rename into empty destination without removing any existing contents.
	if e = publicExportModes(filepath.Join(stage, "v1")); e != nil {
		return e
	}
	if e = syncTree(stage); e != nil {
		return e
	}
	if e = renameContext(ctx, filepath.Join(stage, "v1"), filepath.Join(dest, "v1")); e != nil {
		return e
	}
	return committedSync(dest)
}

// CurrentSources reconstructs verified retained bytes for conditional upstream requests.
// Every result owns its bytes and can safely be modified by the caller.
func (s *Store) CurrentSources() ([]catalog.Source, error) {
	idx, e := s.Latest()
	if e != nil {
		return nil, e
	}
	m, _, e := s.manifest(idx.SnapshotID)
	if e != nil {
		return nil, e
	}
	result := make([]catalog.Source, 0)
	for _, f := range m.Files {
		if f.Source == nil {
			continue
		}
		src := *f.Source
		body, e := s.read("v1/snapshots/" + idx.SnapshotID + "/" + f.Path)
		if e != nil {
			return nil, e
		}
		if digest(body) != f.SHA256 || digest(body) != src.SHA256 {
			return nil, errors.New("source checksum mismatch")
		}
		src.Body = body
		result = append(result, src)
	}
	return result, nil
}
