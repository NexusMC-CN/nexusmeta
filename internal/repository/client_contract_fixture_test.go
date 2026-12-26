package repository

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
	"nexusmc.local/nexusmeta/internal/installation"
	"nexusmc.local/nexusmeta/internal/resource"
)

// TestExportClientContractFixture lets the cross-package acceptance test use
// actual NexusMeta publication and export code without contacting upstreams.
func TestExportClientContractFixture(t *testing.T) {
	output := os.Getenv("NEXUSMETA_CLIENT_FIXTURE_OUT")
	input := os.Getenv("NEXUSMETA_CLIENT_FIXTURE_INPUT")
	if output == "" || input == "" {
		t.Skip("cross-package fixture is generated only when both paths are set")
	}
	ctx := context.Background()
	now := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	store, err := Open(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	minecraft := fixture()
	minecraft.Sources[0].FetchedAt = now
	if _, err = store.Publish(ctx, []catalog.Bundle{minecraft}, now); err != nil {
		t.Fatal(err)
	}
	report, err := resource.Inspect(ctx, input)
	if err != nil || report.Status != "complete" {
		t.Fatalf("expected a complete native report: status=%q error=%v", report.Status, err)
	}
	reportBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	reportBytes = append(reportBytes, '\n')
	plan := installation.Plan{
		SchemaVersion: 1, DocumentType: "installation_plan", GameID: catalog.GameID,
		GameVersion: "1.21", Loader: "vanilla", Side: "client", Status: "described",
		Launch: installation.Launch{Mode: "client"},
		Downloads: []installation.Download{}, Libraries: []installation.Library{},
		Profiles: []installation.Profile{}, Sources: []installation.Source{},
		Diagnostics: []installation.Diagnostic{},
	}
	planBytes, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	planBytes = append(planBytes, '\n')
	if _, err = store.PublishDocuments(ctx, []Document{
		{Kind: "resources", Body: reportBytes},
		{Kind: "installations", Body: planBytes},
	}, now); err != nil {
		t.Fatal(err)
	}
	if err = store.Export(ctx, output); err != nil {
		t.Fatal(err)
	}
}
