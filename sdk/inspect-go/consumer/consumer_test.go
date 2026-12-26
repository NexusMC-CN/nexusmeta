package consumer_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	nexusmetainspect "github.com/NexusMC-CN/nexusmeta/sdk/inspect-go"
)

func TestExternalConsumerCanInspectNamedBytes(t *testing.T) {
	input := []byte(`{"schemaVersion":1,"id":"example","version":"1.0"}`)
	report, err := nexusmetainspect.InspectBytes(context.Background(), "fabric.mod.json", input)
	if err != nil {
		t.Fatalf("InspectBytes() error = %v", err)
	}
	if report.DocumentType != "resource_report" || report.Status != "complete" {
		t.Fatalf("unexpected report envelope: %#v", report)
	}
	hash := sha256.Sum256(input)
	if report.InputSize != int64(len(input)) || report.InputSHA256 != hex.EncodeToString(hash[:]) {
		t.Fatalf("input evidence mismatch: %#v", report)
	}
	if len(report.Components) != 1 || report.Components[0].ID != "example" {
		t.Fatalf("component missing: %#v", report)
	}
}
