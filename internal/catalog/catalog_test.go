package catalog

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestValidateOfficialLatestAndComplianceLevel(t *testing.T) {
	b := validBundle()
	b.Catalog.Provider = "minecraft"
	zero, one := uint32(0), uint32(1)
	b.Catalog.GameVersions = []GameVersion{
		{ID: "1.21.8", Type: "release", ComplianceLevel: &one},
		{ID: "25w44a", Type: "snapshot", ComplianceLevel: &zero},
	}
	b.Catalog.LoaderVersions = nil
	b.Catalog.Compatibility = Compatibility{Status: "unknown"}
	b.Catalog.Latest = &Latest{Release: "1.21.8", Snapshot: "25w44a"}
	if err := Validate(b); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(b.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"latest":{"release":"1.21.8","snapshot":"25w44a"}`) || !strings.Contains(string(encoded), `"complianceLevel":0`) {
		t.Fatalf("lost official fields in JSON: %s", encoded)
	}
	for name, change := range map[string]func(*Bundle){
		"missing release":     func(b *Bundle) { b.Catalog.Latest.Release = "1.20.1" },
		"missing snapshot":    func(b *Bundle) { b.Catalog.Latest.Snapshot = "25w43a" },
		"wrong release type":  func(b *Bundle) { b.Catalog.Latest.Release = "25w44a" },
		"wrong snapshot type": func(b *Bundle) { b.Catalog.Latest.Snapshot = "1.21.8" },
		"empty latest":        func(b *Bundle) { b.Catalog.Latest.Release = "" },
		"foreign provider":    func(b *Bundle) { b.Catalog.Provider = "fabric" },
		"historical release":  func(b *Bundle) { b.Catalog.GameVersions[0].HistoricalSourceSnapshotID = strings.Repeat("a", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := b
			latest := *b.Catalog.Latest
			bad.Catalog.Latest = &latest
			change(&bad)
			if Validate(bad) == nil {
				t.Fatal("accepted invalid official latest reference")
			}
		})
	}
}

func validBundle() Bundle {
	body := []byte(`{"game":[{"version":"1.20.1"}],"loader":[{"version":"0.16.0"}]}`)
	url := "https://meta.fabricmc.net/v2/versions"
	return Bundle{
		Catalog: Catalog{SchemaVersion: 1, GameID: GameID, Provider: "fabric", GameVersions: []GameVersion{{ID: "1.20.1"}}, LoaderVersions: []LoaderVersion{{ID: "0.16.0"}}, Compatibility: Compatibility{Status: "partial", Pairs: []Pair{{GameVersion: "1.20.1", LoaderVersion: "0.16.0", EvidenceURL: url}}}},
		Sources: []Source{{URL: url, ContentType: "application/json", SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), FetchedAt: time.Now().UTC(), Body: body}},
	}
}

func TestValidateAcceptsEvidenceAndUnknown(t *testing.T) {
	b := validBundle()
	if err := Validate(b); err != nil {
		t.Fatal(err)
	}
	b.Catalog.Compatibility = Compatibility{Status: "unknown"}
	if err := Validate(b); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsMalformedOrUnprovenCatalog(t *testing.T) {
	cases := map[string]func(*Bundle){
		"schema":         func(b *Bundle) { b.Catalog.SchemaVersion = 2 },
		"game":           func(b *Bundle) { b.Catalog.GameID = "minecraft-bedrock" },
		"provider":       func(b *Bundle) { b.Catalog.Provider = "not-registered" },
		"no versions":    func(b *Bundle) { b.Catalog.GameVersions = nil; b.Catalog.LoaderVersions = nil },
		"duplicate game": func(b *Bundle) { b.Catalog.GameVersions = append(b.Catalog.GameVersions, b.Catalog.GameVersions[0]) },
		"duplicate loader": func(b *Bundle) {
			b.Catalog.LoaderVersions = append(b.Catalog.LoaderVersions, b.Catalog.LoaderVersions[0])
		},
		"oversized id":    func(b *Bundle) { b.Catalog.LoaderVersions[0].ID = strings.Repeat("x", 257) },
		"unsafe id":       func(b *Bundle) { b.Catalog.LoaderVersions[0].ID = "../a" },
		"hash":            func(b *Bundle) { b.Sources[0].SHA256 = strings.Repeat("0", 64) },
		"source scheme":   func(b *Bundle) { b.Sources[0].URL = "http://meta.fabricmc.net/versions" },
		"credentials":     func(b *Bundle) { b.Sources[0].URL = "https://user:password@meta.fabricmc.net/versions" },
		"source fragment": func(b *Bundle) { b.Sources[0].URL += "#fragment" },
		"no source":       func(b *Bundle) { b.Sources = nil },
		"empty source":    func(b *Bundle) { b.Sources[0].Body = nil },
		"source count": func(b *Bundle) {
			for len(b.Sources) < 33 {
				b.Sources = append(b.Sources, b.Sources[0])
			}
		},
		"zero fetch time":    func(b *Bundle) { b.Sources[0].FetchedAt = time.Time{} },
		"duplicate source":   func(b *Bundle) { b.Sources = append(b.Sources, b.Sources[0]) },
		"unknown with pairs": func(b *Bundle) { b.Catalog.Compatibility.Status = "unknown" },
		"duplicate pair": func(b *Bundle) {
			b.Catalog.Compatibility.Pairs = append(b.Catalog.Compatibility.Pairs, b.Catalog.Compatibility.Pairs[0])
		},
		"dangling game":     func(b *Bundle) { b.Catalog.Compatibility.Pairs[0].GameVersion = "1.19.4" },
		"dangling loader":   func(b *Bundle) { b.Catalog.Compatibility.Pairs[0].LoaderVersion = "0.15.0" },
		"no evidence":       func(b *Bundle) { b.Catalog.Compatibility.Pairs[0].EvidenceURL = "https://unrelated.example/" },
		"invalid url":       func(b *Bundle) { b.Catalog.GameVersions[0].URL = "javascript:alert(1)" },
		"invalid sha1":      func(b *Bundle) { b.Catalog.GameVersions[0].SHA1 = "bad" },
		"invalid timestamp": func(b *Bundle) { b.Catalog.GameVersions[0].ReleaseTime = "yesterday" },
		"invalid type":      func(b *Bundle) { b.Catalog.GameVersions[0].Type = "<script>" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			b := validBundle()
			mutate(&b)
			if Validate(b) == nil {
				t.Fatal("accepted invalid catalog")
			}
		})
	}
}
