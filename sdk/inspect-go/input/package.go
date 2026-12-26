// Package input provides bounded, read-only access to resource and installer files.
// It never extracts archive entries or follows symbolic links.
package input

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxArchiveSize  int64 = 256 << 20
	MaxExpandedSize int64 = 512 << 20
	MaxMetadataSize int64 = 2 << 20
	MaxNestedSize   int64 = 32 << 20
	MaxEntries            = 10000
)

var ErrInput = errors.New("invalid_or_oversize_input")

type entry struct {
	file  *zip.File
	data  []byte
	local string
	size  int64
	sha   string
}
type Package struct {
	SHA256     string
	Size       int64
	entries    map[string]entry
	closer     io.Closer
	singleFile bool
	phar       bool
}

// IsSingleFile distinguishes a supplied descriptor from the root of an archive.
func (p *Package) IsSingleFile() bool { return p.singleFile }

func (p *Package) Names() []string {
	names := make([]string, 0, len(p.entries))
	for n := range p.entries {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
func (p *Package) Close() error {
	if p.closer != nil {
		return p.closer.Close()
	}
	return nil
}
func (p *Package) Read(ctx context.Context, name string) ([]byte, error) {
	return p.read(ctx, name, MaxMetadataSize)
}
func (p *Package) ReadArchive(ctx context.Context, name string) ([]byte, error) {
	return p.read(ctx, name, MaxNestedSize)
}
func (p *Package) read(ctx context.Context, name string, limit int64) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !safeName(name) {
		return nil, ErrInput
	}
	item, ok := p.entries[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if item.size > limit {
		return nil, ErrInput
	}
	if item.local == "" && item.file == nil {
		return bytes.Clone(item.data), nil
	}
	var r io.ReadCloser
	var e error
	if item.file != nil {
		r, e = item.file.Open()
	} else {
		if e = noLinks(item.local); e == nil {
			r, e = os.Open(item.local)
		}
	}
	if e != nil {
		return nil, ErrInput
	}
	defer r.Close()
	b, e := readBounded(ctx, r, limit)
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != item.size {
		return nil, ErrInput
	}
	if item.sha != "" {
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != item.sha {
			return nil, ErrInput
		}
	}
	return b, nil
}

// OpenNamedBytes accepts an archive or a single descriptor without filesystem I/O.
// Names follow archive entry rules; single descriptors use the basename, like Open.
// The package owns an immutable input copy.
func OpenNamedBytes(ctx context.Context, name string, b []byte) (*Package, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !safeName(name) || int64(len(b)) > MaxArchiveSize {
		return nil, ErrInput
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".jar", ".mcpack", ".mcaddon", ".mcworld", ".mctemplate", ".mcmod", ".whl":
		return OpenBytes(ctx, b)
	case ".phar":
		return OpenPHARBytes(ctx, b)
	}
	// Like Open, recognize archives by content even without a known extension.
	if _, e := zip.NewReader(bytes.NewReader(b), int64(len(b))); e == nil {
		return OpenBytes(ctx, b)
	}
	if int64(len(b)) > MaxMetadataSize {
		return nil, ErrInput
	}
	owned := bytes.Clone(b)
	h := sha256.Sum256(owned)
	return &Package{SHA256: hex.EncodeToString(h[:]), Size: int64(len(owned)),
		entries: map[string]entry{path.Base(name): {data: owned, size: int64(len(owned))}}, singleFile: true}, nil
}

func OpenBytes(ctx context.Context, b []byte) (*Package, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if int64(len(b)) > MaxArchiveSize {
		return nil, ErrInput
	}
	owned := bytes.Clone(b)
	r, e := zip.NewReader(bytes.NewReader(owned), int64(len(owned)))
	if e != nil {
		return nil, ErrInput
	}
	h := sha256.Sum256(owned)
	return fromZIP(ctx, r, int64(len(owned)), hex.EncodeToString(h[:]), nil)
}
func Open(ctx context.Context, filename string) (*Package, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	abs, e := filepath.Abs(filename)
	if e != nil {
		return nil, ErrInput
	}
	if e = noLinks(abs); e != nil {
		return nil, ErrInput
	}
	info, e := os.Lstat(abs)
	if e != nil {
		return nil, ErrInput
	}
	if info.IsDir() {
		return fromDirectory(ctx, abs)
	}
	if !info.Mode().IsRegular() || info.Size() > MaxArchiveSize {
		return nil, ErrInput
	}
	f, e := os.Open(abs)
	if e != nil {
		return nil, ErrInput
	}
	h, n, e := hashReader(ctx, f, MaxArchiveSize)
	if e != nil {
		f.Close()
		return nil, e
	}
	if strings.EqualFold(filepath.Ext(abs), ".phar") {
		if _, e := f.Seek(0, io.SeekStart); e != nil {
			f.Close()
			return nil, ErrInput
		}
		body, e := readBounded(ctx, f, MaxArchiveSize)
		f.Close()
		if e != nil || int64(len(body)) != n {
			return nil, ErrInput
		}
		return OpenPHARBytes(ctx, body)
	}
	r, e := zip.NewReader(f, n)
	if e == nil {
		p, e := fromZIP(ctx, r, n, h, f)
		if e != nil {
			f.Close()
		}
		return p, e
	}
	// Known archive extensions never fall back to a descriptor on corrupt input.
	switch strings.ToLower(filepath.Ext(abs)) {
	case ".zip", ".jar", ".mcpack", ".mcaddon", ".mcworld", ".mctemplate", ".mcmod", ".whl", ".phar":
		f.Close()
		return nil, ErrInput
	}
	f.Close()
	name := filepath.Base(abs)
	if !safeName(name) || n > MaxMetadataSize {
		return nil, ErrInput
	}
	return &Package{SHA256: h, Size: n, entries: map[string]entry{name: {local: abs, size: n, sha: h}}, singleFile: true}, nil
}
func fromZIP(ctx context.Context, r *zip.Reader, size int64, digest string, closer io.Closer) (*Package, error) {
	if len(r.File) == 0 || len(r.File) > MaxEntries {
		return nil, ErrInput
	}
	p := &Package{SHA256: digest, Size: size, entries: map[string]entry{}, closer: closer}
	seen := map[string]bool{}
	var total uint64
	for _, f := range r.File {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		name := strings.TrimSuffix(f.Name, "/")
		key := strings.ToLower(name)
		if !safeName(name) || seen[key] || f.Flags&1 != 0 {
			return nil, ErrInput
		}
		seen[key] = true
		mode := f.Mode()
		if !mode.IsRegular() && !mode.IsDir() {
			return nil, ErrInput
		}
		if f.UncompressedSize64 > uint64(MaxExpandedSize) {
			return nil, ErrInput
		}
		total += f.UncompressedSize64
		if total > uint64(MaxExpandedSize) {
			return nil, ErrInput
		}
		if !mode.IsDir() {
			p.entries[name] = entry{file: f, size: int64(f.UncompressedSize64)}
		}
	}
	if len(p.entries) == 0 {
		return nil, ErrInput
	}
	return p, nil
}
func fromDirectory(ctx context.Context, root string) (*Package, error) {
	p := &Package{entries: map[string]entry{}}
	count := 0
	seen := map[string]bool{}
	e := filepath.WalkDir(root, func(local string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return ErrInput
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if local == root {
			return nil
		}
		count++
		if count > MaxEntries {
			return ErrInput
		}
		rel, e := filepath.Rel(root, local)
		if e != nil || !safeName(filepath.ToSlash(rel)) {
			return ErrInput
		}
		key := strings.ToLower(filepath.ToSlash(rel))
		if seen[key] {
			return ErrInput
		}
		seen[key] = true
		if d.Type()&os.ModeSymlink != 0 {
			return ErrInput
		}
		if d.IsDir() {
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() {
			return ErrInput
		}
		if info.Size() > MaxExpandedSize-p.Size {
			return ErrInput
		}
		f, e := os.Open(local)
		if e != nil {
			return ErrInput
		}
		digest, n, e := hashReader(ctx, f, MaxExpandedSize-p.Size)
		f.Close()
		if e != nil {
			return e
		}
		if n != info.Size() {
			return ErrInput
		}
		p.Size += n
		p.entries[filepath.ToSlash(rel)] = entry{local: local, size: n, sha: digest}
		return nil
	})
	if e != nil {
		return nil, e
	}
	if len(p.entries) == 0 {
		return nil, ErrInput
	}
	h := sha256.New()
	for _, n := range p.Names() {
		item := p.entries[n]
		_ = binary.Write(h, binary.BigEndian, uint64(len(n)))
		_, _ = io.WriteString(h, n)
		_ = binary.Write(h, binary.BigEndian, uint64(item.size))
		_, _ = io.WriteString(h, item.sha)
	}
	p.SHA256 = hex.EncodeToString(h.Sum(nil))
	return p, nil
}
func safeName(n string) bool {
	if n == "" || len(n) > 1024 || !utf8.ValidString(n) || strings.ContainsAny(n, "\\:") || strings.HasPrefix(n, "/") || path.Clean(n) != n || n == "." || n == ".." || strings.HasPrefix(n, "../") || strings.ContainsFunc(n, unicode.IsControl) {
		return false
	}
	for _, s := range strings.Split(n, "/") {
		if strings.TrimRight(s, ". ") != s {
			return false
		}
		stem := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
		switch stem {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
	}
	return true
}
func noLinks(p string) error {
	for {
		info, e := os.Lstat(p)
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrInput
		}
		next := filepath.Dir(p)
		if next == p {
			return nil
		}
		p = next
	}
}

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (r cancelReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	if len(b) > 32<<10 {
		b = b[:32<<10]
	}
	return r.r.Read(b)
}
func readBounded(ctx context.Context, r io.Reader, limit int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(cancelReader{ctx, r}, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, ErrInput
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	return b, nil
}
func hashReader(ctx context.Context, r io.Reader, limit int64) (string, int64, error) {
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(cancelReader{ctx, r}, limit+1))
	if e != nil {
		return "", 0, e
	}
	if n > limit {
		return "", 0, ErrInput
	}
	if e = ctx.Err(); e != nil {
		return "", 0, e
	}
	return fmt.Sprintf("%x", h.Sum(nil)), n, nil
}
