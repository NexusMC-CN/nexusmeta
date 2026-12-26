package nexusmeta

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
)

const snapshotLimit int64 = 64 << 20

var (
	ErrInvalid   = errors.New("nexusmeta: invalid metadata")
	ErrLimit     = errors.New("nexusmeta: byte or entry limit exceeded")
	ErrIntegrity = errors.New("nexusmeta: integrity mismatch")
	ErrNotListed = errors.New("nexusmeta: file is not listed in snapshot")
)

// Client reads only the configured origin. The supplied HTTP client is copied;
// redirects are disabled without changing the caller's client.
type Client struct {
	base string
	http *http.Client
}
type Snapshot struct {
	client         *Client
	id             string
	createdAt      time.Time
	files          []File
	byPath         map[string]File
	providers      []ProviderStatus
	catalogRefresh *RefreshRun
}

// New accepts an HTTP(S) origin, optionally ending in a slash. A nil HTTP
// client uses a bounded 30-second client. Context deadlines remain caller-owned.
func New(baseURL string, httpClient *http.Client) (*Client, error) {
	u, e := url.Parse(baseURL)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(baseURL, "\r\n\x00") {
		return nil, fmt.Errorf("%w: base URL must be an HTTP(S) origin", ErrInvalid)
	}
	h := http.Client{Timeout: 30 * time.Second}
	if httpClient != nil {
		h = *httpClient
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	u.Path = ""
	return &Client{base: u.String(), http: &h}, nil
}

func (c *Client) get(ctx context.Context, p string, limit int64) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, c.base+p, nil)
	if e != nil {
		return nil, e
	}
	res, e := c.http.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nexusmeta: HTTP status %d", res.StatusCode)
	}
	if res.ContentLength > limit {
		return nil, ErrLimit
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, ErrLimit
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	return b, nil
}

// Current verifies the index and manifest bytes only. Individual files are
// verified when Read or a typed reader fetches them.
func (c *Client) Current(ctx context.Context) (*Snapshot, error) {
	b, e := c.get(ctx, "/v1/index.json", 64<<10)
	if e != nil {
		return nil, e
	}
	var idx Index
	if e = decode(b, &idx); e != nil {
		return nil, e
	}
	if !header(b, "schemaVersion", 1, "", "") || idx.SchemaVersion != 1 || !digestID(idx.SnapshotID) || idx.ManifestURL != "/v1/snapshots/"+idx.SnapshotID+"/manifest.json" {
		return nil, ErrInvalid
	}
	b, e = c.get(ctx, idx.ManifestURL, 4<<20)
	if e != nil {
		return nil, e
	}
	if checksum(b) != idx.SnapshotID {
		return nil, ErrIntegrity
	}
	var m Manifest
	if e = decode(b, &m); e != nil {
		return nil, e
	}
	if !header(b, "schemaVersion", 1, "", "") || m.SchemaVersion != 1 || len(m.Files) == 0 || len(m.Files) > 1024 {
		return nil, ErrInvalid
	}
	if e = validateProviderStatuses(b, m.Providers); e != nil {
		return nil, e
	}
	if e = validateRefreshRun(m.CatalogRefresh, m.CreatedAt); e != nil {
		return nil, e
	}
	s := &Snapshot{client: c, id: idx.SnapshotID, createdAt: m.CreatedAt, files: m.Files, providers: m.Providers, catalogRefresh: m.CatalogRefresh, byPath: make(map[string]File, len(m.Files))}
	var total int64
	for _, f := range m.Files {
		if !validPath(f.Path) || !digestID(f.SHA256) || f.Size < 0 {
			return nil, ErrInvalid
		}
		if _, ok := s.byPath[f.Path]; ok {
			return nil, ErrInvalid
		}
		limit := snapshotLimit
		switch strings.Split(f.Path, "/")[0] {
		case "sources":
			limit = 16 << 20
		case "resources", "installations":
			limit = 4 << 20
			if path.Base(f.Path) != f.SHA256+".json" || strings.Count(f.Path, "/") != 1 {
				return nil, ErrInvalid
			}
		}
		if f.Size > limit || f.Size > snapshotLimit-total {
			return nil, ErrLimit
		}
		total += f.Size
		s.byPath[f.Path] = f
	}
	return s, nil
}

func (s *Snapshot) ID() string { return s.id }

// Manifest returns a copy of the pinned manifest and provider freshness facts.
func (s *Snapshot) Manifest() Manifest {
	var refresh *RefreshRun
	if s.catalogRefresh != nil {
		copy := *s.catalogRefresh
		copy.SelectedProviders = append([]string(nil), copy.SelectedProviders...)
		copy.FailedProviders = append([]string(nil), copy.FailedProviders...)
		refresh = &copy
	}
	return Manifest{SchemaVersion: 1, CreatedAt: s.createdAt, Files: s.Files(), Providers: append([]ProviderStatus(nil), s.providers...), CatalogRefresh: refresh}
}

func validateProviderStatuses(manifest []byte, items []ProviderStatus) error {
	if len(items) > 8 {
		return ErrInvalid
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(manifest, &document); err != nil {
		return ErrInvalid
	}
	var raw []map[string]json.RawMessage
	if encoded, exists := document["providers"]; exists {
		if len(encoded) == 0 || encoded[0] != '[' || json.Unmarshal(encoded, &raw) != nil || len(raw) != len(items) {
			return ErrInvalid
		}
	}
	seen := map[string]bool{}
	for i, item := range items {
		fields := raw[i]
		if fields == nil {
			return ErrInvalid
		}
		if encoded, exists := fields["originSnapshotId"]; exists && (len(encoded) == 0 || encoded[0] != '"' || !digestID(item.OriginSnapshotID)) {
			return ErrInvalid
		}
		if encoded, exists := fields["historical"]; exists && string(encoded) != "true" && string(encoded) != "false" {
			return ErrInvalid
		}
		if _, exists := fields["sourceFetchedAt"]; exists && item.SourceFetchedAt.IsZero() {
			return ErrInvalid
		}
		if !providerID(item.Provider) || seen[item.Provider] || (item.OriginSnapshotID != "" && !digestID(item.OriginSnapshotID)) {
			return ErrInvalid
		}
		seen[item.Provider] = true
		switch item.State {
		case "missing":
			if _, exists := fields["originSnapshotId"]; exists {
				return ErrInvalid
			}
			if _, exists := fields["sourceFetchedAt"]; exists {
				return ErrInvalid
			}
			if item.Historical {
				return ErrInvalid
			}
		case "refreshed":
			if item.SourceFetchedAt.IsZero() {
				return ErrInvalid
			}
		case "retained", "untouched":
			if item.SourceFetchedAt.IsZero() || item.OriginSnapshotID == "" {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	return nil
}

func validateRefreshRun(run *RefreshRun, createdAt time.Time) error {
	if run == nil {
		return nil
	}
	if run.Mode != "publish" && run.Mode != "sync" && run.Mode != "sync-partial" || run.StartedAt.IsZero() || run.CompletedAt.IsZero() || createdAt.IsZero() || run.CompletedAt.Before(run.StartedAt) || run.CompletedAt.After(createdAt) || len(run.SelectedProviders) == 0 || len(run.SelectedProviders) > 8 {
		return ErrInvalid
	}
	selected := make(map[string]bool, len(run.SelectedProviders))
	for i, provider := range run.SelectedProviders {
		if !providerID(provider) || selected[provider] || i > 0 && run.SelectedProviders[i-1] > provider {
			return ErrInvalid
		}
		selected[provider] = true
	}
	if run.Mode != "sync-partial" && len(run.FailedProviders) != 0 {
		return ErrInvalid
	}
	failed := make(map[string]bool, len(run.FailedProviders))
	for i, provider := range run.FailedProviders {
		if !selected[provider] || failed[provider] || i > 0 && run.FailedProviders[i-1] > provider {
			return ErrInvalid
		}
		failed[provider] = true
	}
	return nil
}

// Files returns a deep copy of the verified manifest entries.
func (s *Snapshot) Files() []File {
	out := append([]File(nil), s.files...)
	for i := range out {
		if out[i].Source != nil {
			src := *out[i].Source
			out[i].Source = &src
		}
	}
	return out
}
func (s *Snapshot) Read(ctx context.Context, p string) ([]byte, error) {
	f, ok := s.byPath[p]
	if !ok {
		return nil, ErrNotListed
	}
	b, e := s.client.get(ctx, "/v1/snapshots/"+s.id+"/"+p, f.Size)
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != f.Size || checksum(b) != f.SHA256 {
		return nil, ErrIntegrity
	}
	return b, nil
}
func checksum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func digestID(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, e := hex.DecodeString(s)
	return e == nil
}
func validPath(p string) bool {
	if len(p) > 4096 || path.Clean(p) != p || strings.HasPrefix(p, "/") {
		return false
	}
	parts := strings.Split(p, "/")
	if len(parts) < 2 {
		return false
	}
	switch parts[0] {
	case "catalogs", "sources", "resources", "installations":
	default:
		return false
	}
	for _, segment := range parts {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
		for _, c := range segment {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
				return false
			}
		}
	}
	return true
}

// decode rejects duplicate keys, controlled-field case aliases and trailing
// JSON. Unknown extension objects and RawMessage evidence remain case-sensitive.
func decode(b []byte, v any) error {
	if !utf8.Valid(b) {
		return ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var walk func(reflect.Type) error
	walk = func(target reflect.Type) error {
		target = jsonTarget(target)
		token, e := d.Token()
		if e != nil {
			return e
		}
		switch token {
		case json.Delim('{'):
			seen := map[string]bool{}
			for d.More() {
				key, e := d.Token()
				if e != nil {
					return e
				}
				name, ok := key.(string)
				if !ok || seen[name] {
					return ErrInvalid
				}
				seen[name] = true
				field, e := jsonField(target, name)
				if e != nil {
					return e
				}
				if e = walk(field); e != nil {
					return e
				}
			}
			end, e := d.Token()
			if e != nil || end != json.Delim('}') {
				return ErrInvalid
			}
		case json.Delim('['):
			var element reflect.Type
			if target != nil && (target.Kind() == reflect.Slice || target.Kind() == reflect.Array) {
				element = target.Elem()
			}
			for d.More() {
				if e = walk(element); e != nil {
					return e
				}
			}
			end, e := d.Token()
			if e != nil || end != json.Delim(']') {
				return ErrInvalid
			}
		}
		return nil
	}
	if e := walk(reflect.TypeOf(v)); e != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, e)
	}
	if _, e := d.Token(); e != io.EOF {
		return ErrInvalid
	}
	if e := json.Unmarshal(b, v); e != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, e)
	}
	return nil
}

func jsonTarget(target reflect.Type) reflect.Type {
	for target != nil && target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target == reflect.TypeFor[json.RawMessage]() {
		return nil
	}
	return target
}

// Protocol structs use explicit JSON tags without embedded fields. Only their
// declared wire names bind; a case-folded spelling must never bind accidentally
// through encoding/json's permissive struct matching.
func jsonField(target reflect.Type, name string) (reflect.Type, error) {
	if target == nil {
		return nil, nil
	}
	if target.Kind() == reflect.Map {
		return target.Elem(), nil
	}
	if target.Kind() != reflect.Struct {
		return nil, nil
	}
	for i := 0; i < target.NumField(); i++ {
		field := target.Field(i)
		wireName := strings.Split(field.Tag.Get("json"), ",")[0]
		if !field.IsExported() || wireName == "-" {
			continue
		}
		if wireName == "" {
			wireName = field.Name
		}
		if name == wireName {
			return field.Type, nil
		}
		if strings.EqualFold(name, wireName) {
			return nil, ErrInvalid
		}
	}
	return nil, nil
}

func header(b []byte, versionKey string, version int, typeKey, wantType string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	for key := range m {
		if (key != versionKey && strings.EqualFold(key, versionKey)) || (typeKey != "" && key != typeKey && strings.EqualFold(key, typeKey)) {
			return false
		}
	}
	var n int
	if json.Unmarshal(m[versionKey], &n) != nil || n != version {
		return false
	}
	if typeKey != "" {
		var s string
		if json.Unmarshal(m[typeKey], &s) != nil || s != wantType {
			return false
		}
	}
	return true
}
