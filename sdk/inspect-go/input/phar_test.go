package input

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"hash/crc32"
	"os"
	"testing"
)

func testPHAR(t *testing.T, name string, plain []byte, compressed bool) []byte {
	t.Helper()
	payload := plain
	flags := uint32(0)
	if compressed {
		var out bytes.Buffer
		writer := zlib.NewWriter(&out)
		if _, err := writer.Write(plain); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		payload, flags = out.Bytes(), 0x1000
	}
	var manifest bytes.Buffer
	put32 := func(v uint32) {
		if err := binary.Write(&manifest, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	put32(1)                           // file count
	manifest.Write([]byte{0x11, 0x10}) // API 1.1.0
	put32(0x10000 | flags)             // SHA256 signature and compression declaration
	put32(0)                           // alias
	put32(0)                           // global metadata
	put32(uint32(len(name)))
	manifest.WriteString(name)
	put32(uint32(len(plain)))
	put32(0) // timestamp
	put32(uint32(len(payload)))
	put32(crc32.ChecksumIEEE(plain))
	put32(flags | 0644)
	put32(0) // file metadata
	var archive bytes.Buffer
	archive.WriteString("<?php __HALT_COMPILER(); ?>\n")
	if err := binary.Write(&archive, binary.LittleEndian, uint32(manifest.Len())); err != nil {
		t.Fatal(err)
	}
	archive.Write(manifest.Bytes())
	archive.Write(payload)
	digest := sha256.Sum256(archive.Bytes())
	archive.Write(digest[:])
	if err := binary.Write(&archive, binary.LittleEndian, uint32(3)); err != nil {
		t.Fatal(err)
	}
	archive.WriteString("GBMB")
	return archive.Bytes()
}

func TestOpenPHARBytesReadsPluginMetadata(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "zlib"}[compressed], func(t *testing.T) {
			want := []byte("name: Example\nmain: example.Main\nversion: 1.0\napi: [5.0.0]\n")
			p, err := OpenPHARBytes(context.Background(), testPHAR(t, "plugin.yml", want, compressed))
			if err != nil {
				t.Fatal(err)
			}
			if !p.IsPHAR() {
				t.Fatal("PHAR marker missing")
			}
			if got := p.Names(); len(got) != 1 || got[0] != "plugin.yml" {
				t.Fatalf("names: %q", got)
			}
			actual, err := p.Read(context.Background(), "plugin.yml")
			if err != nil || !bytes.Equal(actual, want) {
				t.Fatalf("read: %q, %v", actual, err)
			}
		})
	}
}

func TestOpenPHARBytesReadsOfficialPMMPRelease(t *testing.T) {
	body, err := os.ReadFile("../resource/testdata/pmmp-devtools-1.17.2.phar")
	if err != nil {
		t.Fatal(err)
	}
	p, err := OpenPHARBytes(context.Background(), body)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := p.Read(context.Background(), "plugin.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(manifest, []byte("name: DevTools")) {
		t.Fatalf("unexpected manifest: %s", manifest)
	}
}

func TestOpenPHARBytesRejectsMalformedAndUnsafe(t *testing.T) {
	good := testPHAR(t, "plugin.yml", []byte("name: Example\n"), true)
	badSignature := bytes.Clone(good)
	badSignature[len(badSignature)-40] ^= 1
	manyHaltMarkers := append([]byte("<?php "), bytes.Repeat([]byte(pharHalt), maxPHARHaltCandidates+1)...)
	manyHaltMarkers = append(manyHaltMarkers, good...)
	cases := map[string][]byte{
		"random":                   []byte("not a PHAR"),
		"truncated":                good[:len(good)-40],
		"bad-signature":            badSignature,
		"traversal":                testPHAR(t, "../plugin.yml", []byte("x"), false),
		"oversize-entry":           testPHAR(t, "plugin.yml", bytes.Repeat([]byte("x"), int(MaxMetadataSize)+1), true),
		"too-many-halt-candidates": manyHaltMarkers,
	}
	badCRC := bytes.Clone(good)
	index := bytes.Index(badCRC, []byte("plugin.yml")) + len("plugin.yml") + 12
	badCRC[index] ^= 1
	// Re-sign so this case exercises the entry CRC check, not signature rejection.
	end := len(badCRC) - 40
	digest := sha256.Sum256(badCRC[:end])
	copy(badCRC[end:end+32], digest[:])
	cases["bad-crc"] = badCRC
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			if p, err := OpenPHARBytes(context.Background(), payload); err == nil {
				t.Fatalf("unexpected accepted PHAR: %+v", p)
			}
		})
	}
}
