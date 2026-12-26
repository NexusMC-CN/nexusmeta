package command

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
	"nexusmc.local/nexusmeta/internal/repository"
	"nexusmc.local/nexusmeta/internal/upstream"
)

func TestSyncFailureShowsSafeOSCategory(t *testing.T) {
	app := App{Fetch: func(context.Context, upstream.Options) ([]catalog.Bundle, error) {
		return nil, &os.PathError{Op: "open", Path: "private-path-sentinel", Err: syscall.EACCES}
	}}
	err := app.Run(context.Background(), []string{"sync", "--data", t.TempDir()}, io.Discard)
	if !errors.Is(err, ErrSync) || !strings.Contains(err.Error(), "sync/os_") || strings.Contains(err.Error(), "sentinel") {
		t.Fatal(err)
	}
}

func fixture() []catalog.Bundle {
	body := []byte(`{"versions":[{"id":"1.20.1","type":"release"}]}`)
	return []catalog.Bundle{{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.GameID, Provider: "minecraft", GameVersions: []catalog.GameVersion{{ID: "1.20.1", Type: "release"}}, Compatibility: catalog.Compatibility{Status: "unknown"}}, Sources: []catalog.Source{{URL: "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json", SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), ContentType: "application/json", FetchedAt: time.Now().UTC(), Body: body}}}}
}

func partialFixture(provider, version string) catalog.Bundle {
	body := []byte(`{"version":"` + version + `"}`)
	return catalog.Bundle{
		Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.GameID, Provider: provider, GameVersions: []catalog.GameVersion{{ID: version}}, Compatibility: catalog.Compatibility{Status: "unknown"}},
		Sources: []catalog.Source{{URL: "https://example.com/" + provider + ".json", SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), ContentType: "application/json", FetchedAt: time.Now().UTC(), Body: body}},
	}
}

func TestExplicitBedrockDirectorySyncPreservesJavaDefaults(t *testing.T) {
	root := t.TempDir()
	body := []byte(`{"result":{"links":[]}}`)
	bds := catalog.Bundle{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.BedrockGameID, Provider: "bedrock-server", Coverage: "current_only", GameVersions: []catalog.GameVersion{{ID: "1.26.60.5", Downloads: []catalog.GameDownload{{Channel: "release", Platform: "windows", URL: "https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.60.5.zip"}}}}, Compatibility: catalog.Compatibility{Status: "unknown"}}, Sources: []catalog.Source{{URL: "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links", SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), ContentType: "application/json", FetchedAt: time.Now().UTC(), Body: body}}}
	var selected []string
	app := App{Fetch: func(_ context.Context, opt upstream.Options) ([]catalog.Bundle, error) {
		selected = append([]string(nil), opt.Providers...)
		return []catalog.Bundle{bds}, nil
	}}
	if err := app.Run(context.Background(), []string{"sync", "--data", root, "--providers", "bedrock-server"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if strings.Join(selected, ",") != "bedrock-server" {
		t.Fatalf("explicit selection lost: %v", selected)
	}
	store, err := repository.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := store.Latest()
	if err != nil {
		t.Fatal(err)
	}
	published, _, err := store.ReadPublic("/v1/snapshots/" + idx.SnapshotID + "/catalogs/bedrock-server.json")
	if err != nil || !bytes.Contains(published, []byte(`"gameId": "minecraft-bedrock"`)) {
		t.Fatalf("Bedrock catalog missing: %v %s", err, published)
	}
	if !strings.Contains(help, "bedrock-server") {
		t.Fatal("help hides Bedrock opt-in provider")
	}
}

func TestSyncPartialContinuesAfterOneProviderFails(t *testing.T) {
	root := t.TempDir()
	initial := []catalog.Bundle{partialFixture("minecraft", "1.20.1"), partialFixture("fabric", "1.20.1")}
	app := App{Fetch: func(context.Context, upstream.Options) ([]catalog.Bundle, error) { return initial, nil }}
	if err := app.Run(context.Background(), []string{"sync", "--data", root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	store, err := repository.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := store.Latest()
	if err != nil {
		t.Fatal(err)
	}
	var requested []string
	app.Fetch = func(_ context.Context, options upstream.Options) ([]catalog.Bundle, error) {
		if len(options.Providers) != 1 {
			t.Fatalf("partial fetch must select one provider: %+v", options)
		}
		requested = append(requested, options.Providers[0])
		if options.Providers[0] == "fabric" {
			return nil, errors.New("private upstream details")
		}
		return []catalog.Bundle{partialFixture("minecraft", "1.21")}, nil
	}
	var output bytes.Buffer
	if err := app.Run(context.Background(), []string{"sync", "--partial", "--data", root, "--providers", "minecraft,fabric"}, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Join(requested, ",") != "minecraft,fabric" {
		t.Fatalf("provider refresh was not isolated: %v", requested)
	}
	var result struct {
		Index    repository.Index `json:"index"`
		Updated  []string         `json:"updated"`
		Retained []string         `json:"retained"`
		Failed   []string         `json:"failed"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatalf("invalid partial sync output %q: %v", output.String(), err)
	}
	if result.Index.SnapshotID == "" || result.Index.SnapshotID == previous.SnapshotID || strings.Join(result.Updated, ",") != "minecraft" || strings.Join(result.Retained, ",") != "fabric" || strings.Join(result.Failed, ",") != "fabric" {
		t.Fatalf("partial result hid a failed provider: %+v", result)
	}
	status := store.Status(time.Now())
	if !status.Ready || !status.Stale {
		t.Fatalf("mixed snapshot status was hidden: %+v", status)
	}
}

func TestSyncPartialAllFailedKeepsPreviousIndex(t *testing.T) {
	root := t.TempDir()
	app := App{Fetch: func(context.Context, upstream.Options) ([]catalog.Bundle, error) { return fixture(), nil }}
	if err := app.Run(context.Background(), []string{"sync", "--data", root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	store, err := repository.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := store.Latest()
	if err != nil {
		t.Fatal(err)
	}
	app.Fetch = func(context.Context, upstream.Options) ([]catalog.Bundle, error) {
		return nil, errors.New("private upstream details")
	}
	var output bytes.Buffer
	err = app.Run(context.Background(), []string{"sync", "--partial", "--data", root, "--providers", "minecraft"}, &output)
	if !errors.Is(err, ErrSync) || strings.Contains(err.Error(), "private upstream details") {
		t.Fatalf("wrong all-failed result: %v", err)
	}
	current, err := store.Latest()
	if err != nil || current.SnapshotID != previous.SnapshotID || output.Len() != 0 {
		t.Fatalf("all-failed sync changed published state: %+v %v %q", current, err, output.String())
	}
}

func TestSyncPartialReportsFailedProviderWithoutPriorCatalog(t *testing.T) {
	root := t.TempDir()
	app := App{Fetch: func(_ context.Context, options upstream.Options) ([]catalog.Bundle, error) {
		if options.Providers[0] == "quilt" {
			return nil, errors.New("private upstream details")
		}
		return []catalog.Bundle{partialFixture("minecraft", "1.21")}, nil
	}}
	var output bytes.Buffer
	if err := app.Run(context.Background(), []string{"sync", "--partial", "--data", root, "--providers", "minecraft,quilt"}, &output); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Missing []string `json:"missing"`
		Failed  []string `json:"failed"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || strings.Join(result.Missing, ",") != "quilt" || strings.Join(result.Failed, ",") != "quilt" {
		t.Fatalf("missing provider not identified: %+v %v", result, err)
	}
}

func TestHelpAndInvalidArgumentsDoNotFetch(t *testing.T) {
	app := App{Fetch: func(context.Context, upstream.Options) ([]catalog.Bundle, error) {
		t.Fatal("unexpected network operation")
		return nil, nil
	}}
	for _, args := range [][]string{nil, {"help"}, {"--help"}} {
		var out bytes.Buffer
		if err := app.Run(context.Background(), args, &out); err != nil || !strings.Contains(out.String(), "sync") {
			t.Fatalf("help: %v %q", err, out.String())
		}
	}
	for _, args := range [][]string{{"inspect"}, {"sync", "--providers", "evil"}, {"sync", "--partial", "--providers", "minecraft,minecraft"}, {"sync", "--partial", "--timeout", "0s"}, {"serve", "--partial"}, {"serve", "--providers", "minecraft"}, {"sync", "--game-version", "../x"}, {"sync", "--timeout", "0s"}, {"export"}, {"serve", "extra"}} {
		if err := app.Run(context.Background(), args, io.Discard); err == nil {
			t.Fatalf("accepted invalid args: %v", args)
		}
	}
}

func TestSyncAndExportWorkWithoutAnyWebsiteServices(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	app := App{Fetch: func(ctx context.Context, options upstream.Options) ([]catalog.Bundle, error) {
		if ctx.Err() != nil || strings.Join(options.Providers, ",") != "minecraft" {
			t.Fatalf("wrong options %+v", options)
		}
		return fixture(), nil
	}}
	var out bytes.Buffer
	if err := app.Run(context.Background(), []string{"sync", "--data", root, "--providers", "minecraft"}, &out); err != nil {
		t.Fatal(err)
	}
	store, err := repository.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	index, err := store.Latest()
	if err != nil || index.SnapshotID == "" {
		t.Fatalf("no published snapshot: %+v %v", index, err)
	}
	dest := filepath.Join(t.TempDir(), "static")
	if err := app.Run(context.Background(), []string{"export", "--data", root, "--out", dest}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "v1", "index.json")); err != nil {
		t.Fatal(err)
	}
	app.Fetch = func(context.Context, upstream.Options) ([]catalog.Bundle, error) {
		return nil, errors.New("private-response-sentinel")
	}
	err = app.Run(context.Background(), []string{"sync", "--data", root}, &out)
	if err == nil || strings.Contains(err.Error(), "sentinel") {
		t.Fatalf("bad sync failure: %v", err)
	}
	after, err := store.Latest()
	if err != nil || after.SnapshotID != index.SnapshotID {
		t.Fatalf("failed refresh replaced old snapshot: %+v %v", after, err)
	}
}

func TestServeUsesRealHTTPAndDrainsOnCancellation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	app := App{Fetch: func(context.Context, upstream.Options) ([]catalog.Bundle, error) { return fixture(), nil }}
	if err := app.Run(context.Background(), []string{"sync", "--data", root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	app.Listen = func(_, _ string) (net.Listener, error) { return listener, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx, []string{"serve", "--data", root}, io.Discard) }()
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + listener.Addr().String() + "/v1/index.json")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatal(res.Status)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}
