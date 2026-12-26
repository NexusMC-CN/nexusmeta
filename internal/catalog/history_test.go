package catalog

import (
	"strings"
	"testing"
)

const oldSnapshot = "1111111111111111111111111111111111111111111111111111111111111111"
const olderSnapshot = "2222222222222222222222222222222222222222222222222222222222222222"

func TestBackfillVersionsKeepsNewDeclarationsAndMarksOnlyMissingHistory(t *testing.T) {
	current := validBundle()
	current.Catalog.GameVersions = []GameVersion{{ID: "1.21", Type: "release", URL: "https://new.example/1.21"}}
	current.Catalog.LoaderVersions = []LoaderVersion{{ID: "0.16.0", URL: "https://new.example/loader"}}
	current.Catalog.Compatibility = Compatibility{Status: "known"}
	previous := current.Catalog
	previous.GameVersions = []GameVersion{{ID: "1.21", Type: "snapshot", URL: "https://old.example/1.21"}, {ID: "1.20.1", Type: "release", URL: "https://old.example/1.20.1", HistoricalSourceSnapshotID: olderSnapshot}}
	previous.LoaderVersions = []LoaderVersion{{ID: "0.16.0", URL: "https://old.example/loader"}, {ID: "0.15.0", URL: "https://old.example/old-loader"}}
	merged, err := BackfillVersions(current.Catalog, previous, oldSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.GameVersions) != 2 || len(merged.LoaderVersions) != 2 {
		t.Fatalf("missing historical versions: %+v", merged)
	}
	if merged.GameVersions[0].Type != "release" || merged.GameVersions[0].URL != "https://new.example/1.21" || merged.GameVersions[0].HistoricalSourceSnapshotID != "" {
		t.Fatalf("new game declaration replaced: %+v", merged.GameVersions[0])
	}
	if merged.LoaderVersions[0].URL != "https://new.example/loader" || merged.LoaderVersions[0].HistoricalSourceSnapshotID != "" {
		t.Fatalf("new loader declaration replaced: %+v", merged.LoaderVersions[0])
	}
	if merged.GameVersions[1].ID != "1.20.1" || merged.GameVersions[1].HistoricalSourceSnapshotID != olderSnapshot {
		t.Fatalf("first historical provenance overwritten: %+v", merged.GameVersions[1])
	}
	if merged.LoaderVersions[1].ID != "0.15.0" || merged.LoaderVersions[1].HistoricalSourceSnapshotID != oldSnapshot {
		t.Fatalf("historical loader provenance missing: %+v", merged.LoaderVersions[1])
	}
	if merged.Compatibility.Status != "partial" || len(merged.Compatibility.Pairs) != 0 {
		t.Fatalf("invented complete matrix or old pairs: %+v", merged.Compatibility)
	}
	if len(current.Catalog.GameVersions) != 1 || len(previous.GameVersions) != 2 {
		t.Fatal("merge mutated inputs")
	}
}

func TestBackfillVersionsNeverReplacesInvalidCurrentVersionWithOldValue(t *testing.T) {
	current := validBundle()
	current.Catalog.GameVersions[0].URL = "https://new.example/#invalid"
	previous := validBundle().Catalog
	previous.GameVersions[0].URL = "https://old.example/valid"
	merged, err := BackfillVersions(current.Catalog, previous, oldSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	current.Catalog = merged
	if Validate(current) == nil || merged.GameVersions[0].URL != "https://new.example/#invalid" {
		t.Fatalf("invalid new declaration silently fell back: %+v", merged.GameVersions[0])
	}
}

func TestBackfillVersionsRequiresValidSourceSnapshotAndMatchingIdentity(t *testing.T) {
	current := validBundle().Catalog
	previous := validBundle().Catalog
	if _, err := BackfillVersions(current, previous, "bad"); err == nil {
		t.Fatal("accepted unverified source ID")
	}
	previous.Provider = "quilt"
	if _, err := BackfillVersions(current, previous, oldSnapshot); err == nil {
		t.Fatal("merged unrelated provider")
	}
}

func TestValidateRejectsMalformedHistoricalSourceSnapshotID(t *testing.T) {
	for _, bad := range []string{"not-a-hash", strings.ToUpper(strings.Repeat("a", 64)), strings.Repeat("f", 63)} {
		bundle := validBundle()
		bundle.Catalog.GameVersions[0].HistoricalSourceSnapshotID = bad
		if Validate(bundle) == nil {
			t.Fatalf("accepted game source %q", bad)
		}
		bundle = validBundle()
		bundle.Catalog.LoaderVersions[0].HistoricalSourceSnapshotID = bad
		if Validate(bundle) == nil {
			t.Fatalf("accepted loader source %q", bad)
		}
	}
	bundle := validBundle()
	bundle.Catalog.GameVersions[0].HistoricalSourceSnapshotID = oldSnapshot
	bundle.Catalog.LoaderVersions[0].HistoricalSourceSnapshotID = oldSnapshot
	if err := Validate(bundle); err != nil {
		t.Fatal(err)
	}
}

func TestBackfillVersionsKeepsCurrentOfficialLatest(t *testing.T) {
	current := validBundle()
	current.Catalog.Provider = "minecraft"
	current.Catalog.GameVersions = []GameVersion{{ID: "1.21.8", Type: "release"}, {ID: "25w44a", Type: "snapshot"}}
	current.Catalog.LoaderVersions = nil
	current.Catalog.Latest = &Latest{Release: "1.21.8", Snapshot: "25w44a"}
	current.Catalog.Compatibility = Compatibility{Status: "unknown"}
	previous := current.Catalog
	previous.GameVersions = []GameVersion{{ID: "1.20.1", Type: "release"}}
	previous.Latest = &Latest{Release: "1.20.1", Snapshot: "old-snapshot"}
	merged, err := BackfillVersions(current.Catalog, previous, oldSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if merged.Latest != current.Catalog.Latest || merged.GameVersions[2].HistoricalSourceSnapshotID != oldSnapshot {
		t.Fatalf("old directory changed current latest: %+v", merged)
	}
	current.Catalog = merged
	if err := Validate(current); err != nil {
		t.Fatal(err)
	}
}
