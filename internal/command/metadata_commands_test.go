package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"nexusmc.local/nexusmeta/internal/httpapi"
	"nexusmc.local/nexusmeta/internal/installation"
	"nexusmc.local/nexusmeta/internal/repository"
)

func TestPublicationDiagnosticsDoNotExposePaths(t *testing.T) {
	err := publicationError("store", &os.PathError{Op: "rename", Path: "private-path-sentinel", Err: syscall.EACCES})
	if !errors.Is(err, ErrPublish) || !strings.Contains(err.Error(), "store/os_") || strings.Contains(err.Error(), "sentinel") {
		t.Fatal(err)
	}
	if err = publicationError("open", errors.New("private-sentinel")); strings.Contains(err.Error(), "sentinel") || !strings.Contains(err.Error(), "open/invalid_state") {
		t.Fatal(err)
	}
}

func TestInspectLocalJSONAndPublishToHTTPAndStatic(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "fabric.mod.json")
	if e := os.WriteFile(input, []byte(`{"schemaVersion":1,"id":"sample","version":"1.0","name":"Sample","depends":{"minecraft":">=1.20"}}`), 0600); e != nil {
		t.Fatal(e)
	}
	data := filepath.Join(root, "private")
	app := App{}
	var out bytes.Buffer
	if e := app.Run(context.Background(), []string{"inspect", "--input", input, "--data", data}, &out); e != nil {
		t.Fatal(e)
	}
	var report map[string]any
	if e := json.Unmarshal(out.Bytes(), &report); e != nil {
		t.Fatal(e)
	}
	if report["document_type"] != "resource_report" {
		t.Fatal(report)
	}
	encodedRoot, _ := json.Marshal(root)
	if strings.Contains(out.String(), string(encodedRoot[1:len(encodedRoot)-1])) {
		t.Fatal("host path leaked")
	}
	if _, e := os.Stat(data); !os.IsNotExist(e) {
		t.Fatal("local inspect created store")
	}
	out.Reset()
	if e := app.Run(context.Background(), []string{"inspect", "--input", input, "--publish", "--data", data}, &out); e != nil {
		t.Fatal(e)
	}
	store, e := repository.Open(data)
	if e != nil {
		t.Fatal(e)
	}
	idx, e := store.Latest()
	if e != nil {
		t.Fatal(e)
	}
	body, _, e := store.ReadPublic(idx.ManifestURL)
	if e != nil {
		t.Fatal(e)
	}
	var manifest repository.Manifest
	if e = json.Unmarshal(body, &manifest); e != nil {
		t.Fatal(e)
	}
	found := ""
	for _, f := range manifest.Files {
		if strings.HasPrefix(f.Path, "resources/") {
			found = f.Path
		}
	}
	if found == "" {
		t.Fatal("no public report")
	}
	url := strings.TrimSuffix(idx.ManifestURL, "manifest.json") + found
	recorder := httptest.NewRecorder()
	httpapi.New(store).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, url, nil))
	if recorder.Code != 200 {
		t.Fatal(recorder.Code)
	}
	destination := filepath.Join(t.TempDir(), "public")
	if e = app.Run(context.Background(), []string{"export", "--data", data, "--out", destination}, io.Discard); e != nil {
		t.Fatal(e)
	}
	static, e := os.ReadFile(filepath.Join(destination, filepath.FromSlash(strings.TrimPrefix(url, "/"))))
	if e != nil || !bytes.Equal(static, recorder.Body.Bytes()) {
		t.Fatal("static/HTTP mismatch", e)
	}
	before := idx.SnapshotID
	if e = app.Run(context.Background(), []string{"inspect", "--input", filepath.Join(root, "missing"), "--publish", "--data", data}, io.Discard); e == nil {
		t.Fatal("missing accepted")
	}
	idx, e = store.Latest()
	if e != nil || idx.SnapshotID != before {
		t.Fatal("failed inspect replaced old snapshot")
	}
}

func TestInvalidReportCanBeInspectedButIsNotPublished(t *testing.T) {
	root := t.TempDir()
	filename := filepath.Join(root, "fabric.mod.json")
	if e := os.WriteFile(filename, []byte(`{"schemaVersion":999,"id":"unknown"}`), 0600); e != nil {
		t.Fatal(e)
	}
	data := filepath.Join(root, "private")
	app := App{}
	var out bytes.Buffer
	if e := app.Run(context.Background(), []string{"inspect", "--input", filename}, &out); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "unsupported_schema") {
		t.Fatal(out.String())
	}
	if e := app.Run(context.Background(), []string{"inspect", "--input", filename, "--publish", "--data", data}, io.Discard); e == nil {
		t.Fatal("published invalid report")
	}
	if _, e := os.Stat(data); !os.IsNotExist(e) {
		t.Fatal("created store for invalid report")
	}
}

func TestResolveOptionsLocalAndPublish(t *testing.T) {
	calls := 0
	app := App{Resolve: func(ctx context.Context, o installation.Options) (installation.Plan, error) {
		calls++
		if o.GameVersion != "1.20.1" || o.Loader != "fabric" || o.LoaderVersion != "0.16.14" || o.Side != "server" || o.OS != "linux" || o.Arch != "x86_64" {
			t.Fatalf("bad options %+v", o)
		}
		return installation.Plan{SchemaVersion: 1, DocumentType: "installation_plan"}, nil
	}}
	args := []string{"resolve", "--game-version", "1.20.1", "--loader", "fabric", "--loader-version", "0.16.14", "--side", "server", "--os", "linux", "--arch", "x86_64"}
	var out bytes.Buffer
	if e := app.Run(context.Background(), args, &out); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "installation_plan") {
		t.Fatal(out.String())
	}
	data := filepath.Join(t.TempDir(), "private")
	out.Reset()
	if e := app.Run(context.Background(), append(args, "--publish", "--data", data), &out); e != nil {
		t.Fatal(e)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	s, _ := repository.Open(data)
	idx, e := s.Latest()
	if e != nil {
		t.Fatal(e)
	}
	app.Resolve = func(context.Context, installation.Options) (installation.Plan, error) {
		return installation.Plan{}, errors.New("secret-sentinel")
	}
	e = app.Run(context.Background(), append(args, "--publish", "--data", data), io.Discard)
	if e == nil || strings.Contains(e.Error(), "secret-sentinel") {
		t.Fatal(e)
	}
	after, e := s.Latest()
	if e != nil || after.SnapshotID != idx.SnapshotID {
		t.Fatal("lost old plan")
	}
}

func TestMetadataArgumentsAndCancellation(t *testing.T) {
	app := App{Resolve: func(context.Context, installation.Options) (installation.Plan, error) {
		t.Fatal("invalid args reached resolver")
		return installation.Plan{}, nil
	}}
	for _, args := range [][]string{{"inspect"}, {"inspect", "--input", "x", "extra"}, {"resolve"}, {"resolve", "--game-version", "../x"}, {"resolve", "--game-version", "1.20.1", "--loader", "fabric"}, {"resolve", "--game-version", "1.20.1", "--os", "evil"}, {"resolve", "--game-version", "1.20.1", "--timeout", "0s"}, {"resolve", "--game-version", "1.20.1", "--installer", "x"}} {
		if e := app.Run(context.Background(), args, io.Discard); e == nil {
			t.Fatal(args)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := app.Run(ctx, []string{"inspect", "--input", "x"}, io.Discard); e == nil {
		t.Fatal("cancelled operation succeeded")
	}
}
