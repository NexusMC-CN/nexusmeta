package nexusmeta_test

import (
	"context"
	"strings"
	"testing"
)

func TestReadsReportsAndPlansByListedDigest(t *testing.T) {
	report := []byte(`{"schema_version":1,"document_type":"resource_report","input_sha256":"abc","input_size":42,"status":"partial","components":[{"game_id":"minecraft-java","kind":"mod","loader":"fabric","constraints":{"minecraft":[">=1.20"]},"metadata":{"description":"Pack"},"dependencies":{"example":"*"}}],"descriptors":[],"diagnostics":[{"code":"unsupported_schema","severity":"warning","message":"Partial metadata"}],"future":{"evidence":true}}`)
	plan := []byte(`{"schema_version":1,"document_type":"installation_plan","game_id":"minecraft-java","game_version":"1.20.1","loader":"forge","side":"client","target":{},"status":"needs_resolution","java":{},"launch":{"mode":"declarative","game_arguments":[],"jvm_arguments":[]},"downloads":[],"libraries":[],"profiles":[{"kind":"upstream","data":{"conditional":true}}],"installer":{"format":"forge","minecraft":"1.20.1","version":"1","input_sha256":"abc","input_size":1,"execution_required":true,"processors":[{"jar":"never-execute"}],"libraries":[],"raw_profile":{}},"sources":[],"diagnostics":[]}`)
	f := snapshotFixture("resources/"+hash(report)+".json", report)
	f.manifest["files"] = append(f.manifest["files"].([]any), map[string]any{"path": "installations/" + hash(plan) + ".json", "sha256": hash(plan), "size": len(plan), "contentType": "application/json", "provider": ""})
	f.publish(map[string][]byte{"resources/" + hash(report) + ".json": report, "installations/" + hash(plan) + ".json": plan})
	s := open(t, f)
	r, e := s.ResourceReport(context.Background(), hash(report))
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "partial" || len(r.Components) != 1 || string(r.Components[0].Constraints["minecraft"]) != `[">=1.20"]` || string(r.Components[0].Metadata["description"]) != `"Pack"` || !strings.Contains(string(r.Raw), `"future"`) {
		t.Fatalf("report lost metadata: %+v", r)
	}
	p, e := s.InstallationPlan(context.Background(), hash(plan))
	if e != nil {
		t.Fatal(e)
	}
	if p.Status != "needs_resolution" || p.Installer == nil || !p.Installer.ExecutionRequired || string(p.Installer.Processors[0]) != `{"jar":"never-execute"}` {
		t.Fatalf("plan lost declaration: %+v", p)
	}
	if _, e = s.ResourceReport(context.Background(), strings.Repeat("0", 64)); e == nil {
		t.Fatal("unlisted report accepted")
	}
	if _, e = s.InstallationPlan(context.Background(), "../bad"); e == nil {
		t.Fatal("invalid ID accepted")
	}
}

// Catches accepting the wrong wire discriminator or encoding/json case folding.
func TestDocumentHeadersAreExact(t *testing.T) {
	for _, body := range []string{`{"schema_version":2,"document_type":"resource_report"}`, `{"schema_version":1,"document_type":"installation_plan"}`, `{"Schema_Version":1,"document_type":"resource_report"}`, `{"schema_version":1,"Document_Type":"resource_report"}`, `{"schema_version":1,"schema_version":1,"document_type":"resource_report"}`, `{"schema_version":1,"document_type":"resource_report"} {}`} {
		t.Run(body, func(t *testing.T) {
			b := []byte(body)
			f := snapshotFixture("resources/"+hash(b)+".json", b)
			if _, e := open(t, f).ResourceReport(context.Background(), hash(b)); e == nil {
				t.Fatal("bad header accepted")
			}
		})
	}
	for _, status := range []string{"invalid", "unrecognized"} {
		b := []byte(`{"schema_version":1,"document_type":"resource_report","status":"` + status + `"}`)
		r, e := open(t, snapshotFixture("resources/"+hash(b)+".json", b)).ResourceReport(context.Background(), hash(b))
		if e != nil || r.Status != status {
			t.Fatalf("status is data: %+v %v", r, e)
		}
	}
}

func TestRejectsCaseAliasOverwritingDocumentDiscriminator(t *testing.T) {
	b := []byte(`{"schema_version":1,"Schema_Version":2,"document_type":"resource_report"}`)
	if _, e := open(t, snapshotFixture("resources/"+hash(b)+".json", b)).ResourceReport(context.Background(), hash(b)); e == nil {
		t.Fatal("case alias overwrote the verified discriminator")
	}
}

func TestPlanRejectsAliasInTypedMapValue(t *testing.T) {
	b := []byte(`{"schema_version":1,"document_type":"installation_plan","libraries":[{"name":"test","classifiers":{"linux":{"id":"native","url":"https://example.org/declared","URL":"https://example.org/replacement"}},"raw":{}}]}`)
	if _, err := open(t, snapshotFixture("installations/"+hash(b)+".json", b)).InstallationPlan(context.Background(), hash(b)); err == nil {
		t.Fatal("typed map value accepted a controlled field alias")
	}
}

func TestReportRawEvidenceKeepsCaseSensitiveKeys(t *testing.T) {
	b := []byte(`{"schema_version":1,"document_type":"resource_report","status":"partial","components":[{"dependencies":{"status":"partial","Status":"known"},"constraints":{"minecraft":{"version":"1","Version":"2"}}}],"descriptors":[{"raw":{"id":"one","ID":"two"}}]}`)
	r, err := open(t, snapshotFixture("resources/"+hash(b)+".json", b)).ResourceReport(context.Background(), hash(b))
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Components[0].Dependencies) != `{"status":"partial","Status":"known"}` || string(r.Descriptors[0].Raw) != `{"id":"one","ID":"two"}` {
		t.Fatal("raw evidence was changed")
	}
}
