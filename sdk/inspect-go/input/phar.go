package input

import (
	"bytes"
	"compress/bzip2"
	"compress/zlib"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"io"
	"strings"
)

const pharHalt = "__HALT_COMPILER();"
const maxPHARManifest = 1 << 20
const maxPHARHaltCandidates = 8
const pharSigned = 0x00010000
const pharZlib = 0x00001000
const pharBzip2 = 0x00002000

// IsPHAR reports whether this package was read from the binary PHAR format.
// The bare plugin.yml filename is shared with Java server plugins.
func (p *Package) IsPHAR() bool { return p != nil && p.phar }

// OpenPHARBytes reads the native PHAR stub/manifest/contents/signature format.
// It exposes only the root plugin.yml metadata required for PocketMine plugins;
// PHP stubs, PHP files and serialized metadata are never executed or decoded.
// https://www.php.net/manual/en/phar.fileformat.phar.php
func OpenPHARBytes(ctx context.Context, b []byte) (*Package, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(b) == 0 || int64(len(b)) > MaxArchiveSize {
		return nil, ErrInput
	}
	maxStub := len(b)
	if maxStub > maxPHARManifest {
		maxStub = maxPHARManifest
	}
	start := 0
	candidates := 0
	for start < maxStub {
		at := bytes.Index(b[start:maxStub], []byte(pharHalt))
		if at < 0 {
			break
		}
		markerEnd := start + at + len(pharHalt)
		candidates++
		if candidates > maxPHARHaltCandidates {
			return nil, ErrInput
		}
		if bytes.Contains(b[:markerEnd], []byte("<?php")) {
			// PHP permits an optional closing tag after the halt token. Try
			// bounded whitespace variants, then require an exact manifest and
			// contents layout plus any declared digest. A PHAR digest checks
			// corruption, not the identity of its publisher.
			for off := markerEnd; off <= markerEnd+8 && off+4 <= len(b); off++ {
				if off > markerEnd && !pharStubSuffix(b[markerEnd:off]) {
					continue
				}
				p, err := parsePHARAt(ctx, b, off)
				if err == nil {
					return p, nil
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
		}
		start = markerEnd
	}
	return nil, ErrInput
}

func pharStubSuffix(b []byte) bool {
	if len(b) > 8 {
		return false
	}
	s := string(b)
	if strings.HasPrefix(s, " ") || strings.HasPrefix(s, "\n") || strings.HasPrefix(s, "\r\n") {
		s = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(s, " "), "\r\n"), "\n")
	}
	if strings.HasPrefix(s, "?>") {
		s = s[2:]
	}
	return s == "" || s == "\n" || s == "\r\n"
}

type pharCursor struct {
	b  []byte
	at int
}

func (r *pharCursor) take(n int) ([]byte, bool) {
	if n < 0 || n > len(r.b)-r.at {
		return nil, false
	}
	v := r.b[r.at : r.at+n]
	r.at += n
	return v, true
}
func (r *pharCursor) u32() (uint32, bool) {
	b, ok := r.take(4)
	if !ok {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b), true
}
func (r *pharCursor) sized() ([]byte, bool) {
	n, ok := r.u32()
	if !ok || uint64(n) > uint64(len(r.b)-r.at) {
		return nil, false
	}
	return r.take(int(n))
}

type pharEntry struct {
	name            string
	plain, packed   uint32
	checksum, flags uint32
}

func parsePHARAt(ctx context.Context, b []byte, start int) (*Package, error) {
	if start < 0 || start+4 > len(b) {
		return nil, ErrInput
	}
	manifestLen := binary.LittleEndian.Uint32(b[start : start+4])
	if manifestLen < 18 || manifestLen > maxPHARManifest || uint64(manifestLen) > uint64(len(b)-start-4) {
		return nil, ErrInput
	}
	r := pharCursor{b: b[start+4 : start+4+int(manifestLen)]}
	count, ok := r.u32()
	if !ok || count == 0 || count > MaxEntries {
		return nil, ErrInput
	}
	if _, ok = r.take(2); !ok {
		return nil, ErrInput
	} // API version
	flags, ok := r.u32()
	if !ok || flags & ^uint32(pharSigned|pharZlib|pharBzip2) != 0 {
		return nil, ErrInput
	}
	if _, ok = r.sized(); !ok {
		return nil, ErrInput
	} // alias
	if _, ok = r.sized(); !ok {
		return nil, ErrInput
	} // serialized global metadata
	entries := make([]pharEntry, 0, count)
	seen := make(map[string]bool, count)
	var expanded, packed uint64
	for i := uint32(0); i < count; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		nameBytes, ok := r.sized()
		if !ok {
			return nil, ErrInput
		}
		name := string(nameBytes)
		directory := strings.HasSuffix(name, "/")
		safe := strings.TrimSuffix(name, "/")
		key := strings.ToLower(safe)
		if !safeName(safe) || seen[key] {
			return nil, ErrInput
		}
		seen[key] = true
		plain, ok := r.u32()
		if !ok {
			return nil, ErrInput
		}
		if _, ok = r.u32(); !ok {
			return nil, ErrInput
		} // timestamp
		stored, ok := r.u32()
		if !ok {
			return nil, ErrInput
		}
		checksum, ok := r.u32()
		if !ok {
			return nil, ErrInput
		}
		entryFlags, ok := r.u32()
		if !ok {
			return nil, ErrInput
		}
		if entryFlags & ^uint32(0x1ff|pharZlib|pharBzip2) != 0 || entryFlags&(pharZlib|pharBzip2) == pharZlib|pharBzip2 {
			return nil, ErrInput
		}
		if _, ok = r.sized(); !ok {
			return nil, ErrInput
		} // serialized file metadata
		if directory {
			if plain != 0 || stored != 0 {
				return nil, ErrInput
			}
			continue
		}
		expanded += uint64(plain)
		packed += uint64(stored)
		if expanded > uint64(MaxExpandedSize) || packed > uint64(MaxArchiveSize) {
			return nil, ErrInput
		}
		entries = append(entries, pharEntry{name, plain, stored, checksum, entryFlags})
	}
	if r.at != len(r.b) {
		return nil, ErrInput
	}
	contentStart := start + 4 + int(manifestLen)
	if packed > uint64(len(b)-contentStart) {
		return nil, ErrInput
	}
	contentEnd := contentStart + int(packed)
	if err := verifyPHARSignature(b, contentEnd, flags); err != nil {
		return nil, err
	}
	var manifest []byte
	offset := contentStart
	for _, item := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next := offset + int(item.packed)
		if item.name == "plugin.yml" {
			if int64(item.plain) > MaxMetadataSize {
				return nil, ErrInput
			}
			plain, err := readPHAREntry(ctx, b[offset:next], item)
			if err != nil {
				return nil, err
			}
			manifest = plain
		}
		offset = next
	}
	if manifest == nil {
		return nil, ErrInput
	}
	sum := sha256.Sum256(b)
	return &Package{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(b)), entries: map[string]entry{"plugin.yml": {data: manifest, size: int64(len(manifest))}}, phar: true}, nil
}

func readPHAREntry(ctx context.Context, payload []byte, item pharEntry) ([]byte, error) {
	packed := bytes.NewReader(payload)
	var reader io.Reader = packed
	switch item.flags & (pharZlib | pharBzip2) {
	case pharZlib:
		z, err := zlib.NewReader(reader)
		if err != nil {
			return nil, ErrInput
		}
		defer z.Close()
		reader = z
	case pharBzip2:
		reader = bzip2.NewReader(reader)
	}
	plain, err := readBounded(ctx, reader, MaxMetadataSize)
	if err != nil || len(plain) != int(item.plain) || crc32.ChecksumIEEE(plain) != item.checksum {
		return nil, ErrInput
	}
	if packed.Len() != 0 {
		return nil, ErrInput
	}
	return plain, nil
}

func verifyPHARSignature(b []byte, contentEnd int, flags uint32) error {
	if flags&pharSigned == 0 {
		if contentEnd != len(b) {
			return ErrInput
		}
		return nil
	}
	if len(b)-contentEnd < 8 || string(b[len(b)-4:]) != "GBMB" {
		return ErrInput
	}
	kind := binary.LittleEndian.Uint32(b[len(b)-8 : len(b)-4])
	var expected []byte
	switch kind {
	case 1:
		sum := md5.Sum(b[:contentEnd])
		expected = sum[:]
	case 2:
		sum := sha1.Sum(b[:contentEnd])
		expected = sum[:]
	case 3:
		sum := sha256.Sum256(b[:contentEnd])
		expected = sum[:]
	case 4:
		sum := sha512.Sum512(b[:contentEnd])
		expected = sum[:]
	default:
		return ErrInput // Cannot verify an OpenSSL signature without its public key.
	}
	if len(b)-contentEnd != len(expected)+8 || !bytes.Equal(expected, b[contentEnd:contentEnd+len(expected)]) {
		return ErrInput
	}
	return nil
}
