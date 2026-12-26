package installation

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const detailURL = "https://piston-meta.mojang.com/v1/packages/1111111111111111111111111111111111111111/1.20.1.json"
const vanillaFixture = `{"id":"1.20.1","mainClass":"net.minecraft.client.main.Main","javaVersion":{"majorVersion":17,"component":"java-runtime-gamma"},"arguments":{"game":["--username","${auth_player_name}",{"rules":[{"action":"allow","features":{"is_demo_user":true}}],"value":"--demo"}],"jvm":["-cp","${classpath}"]},"downloads":{"client":{"url":"https://piston-data.mojang.com/client.jar","sha1":"1111111111111111111111111111111111111111","size":123},"server":{"url":"https://piston-data.mojang.com/server.jar","sha1":"2222222222222222222222222222222222222222","size":456}},"libraries":[{"name":"org.lwjgl:lwjgl:2.0","downloads":{"classifiers":{"natives-windows":{"url":"https://libraries.minecraft.net/native.jar","sha1":"3333333333333333333333333333333333333333","size":42}}},"natives":{"windows":"natives-windows"},"rules":[{"action":"allow","os":{"name":"windows"}}],"extract":{"exclude":["META-INF/"]}}],"assetIndex":{"id":"5","sha1":"4444444444444444444444444444444444444444","size":123,"url":"https://piston-meta.mojang.com/assets.json"},"logging":{"client":{"argument":"-Dlog4j.configurationFile=${path}","file":{"id":"log.xml"}}},"futureField":{"preserve":true}}`

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixtureResolver(t *testing.T, detail string, extra map[string]string) *Resolver {
	t.Helper()
	h := sha1.Sum([]byte(detail))
	manifest := `{"versions":[{"id":"1.20.1","url":"` + detailURL + `","sha1":"` + hex.EncodeToString(h[:]) + `"}]}`
	routes := map[string]string{"https://piston-meta.mojang.com/mc/game/version_manifest_v2.json": manifest, detailURL: detail}
	for k, v := range extra {
		routes[k] = v
	}
	return &Resolver{Client: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		b, ok := routes[r.URL.String()]
		if !ok {
			t.Errorf("unexpected request %s", r.URL)
			return nil, errors.New("unexpected request")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(b))}, nil
	})}}
}

func hasReason(p Plan, code string) bool {
	for _, d := range p.Diagnostics {
		if d.Code == code {
			return true
		}
	}
	return false
}

// Dropping upstream conditions, placeholders, or verified download metadata must fail this test.
func TestVanillaPreservesConditionsAndIntegrity(t *testing.T) {
	p, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", OS: "windows", Arch: "x86_64"})
	if e != nil {
		t.Fatal(e)
	}
	if p.SchemaVersion != 1 || p.DocumentType != "installation_plan" || p.GameID != "minecraft-java" || p.Java.MajorVersion != 17 || p.Launch.MainClass != "net.minecraft.client.main.Main" {
		t.Fatalf("bad plan: %+v", p)
	}
	b, _ := json.Marshal(p)
	for _, s := range []string{"${auth_player_name}", "is_demo_user", "natives-windows", "META-INF/", "futureField", "asset_index", "java-runtime-gamma"} {
		if !bytes.Contains(b, []byte(s)) {
			t.Errorf("lost %s", s)
		}
	}
	if len(p.Sources) != 2 || !p.Sources[1].SHA1Verified || len(p.Downloads) != 1 || p.Downloads[0].ID != "client" {
		t.Fatalf("integrity or side selection lost: %+v", p)
	}
	if p.Status != "needs_resolution" || !hasReason(p, "conditions_preserved") {
		t.Fatal("unresolved rules claimed resolved")
	}
}

func TestServerDoesNotUseClientMainClass(t *testing.T) {
	p, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Side: "server"})
	if e != nil {
		t.Fatal(e)
	}
	if p.Launch.MainClass != "" || p.Launch.Mode != "server_jar" || len(p.Launch.GameArguments) != 0 || len(p.Libraries) != 0 || len(p.Downloads) != 1 || p.Downloads[0].ID != "server" || !hasReason(p, "server_bootstrap_required") {
		t.Fatalf("client launch leaked into server: %+v", p)
	}
}

func TestLegacyArgumentsRemainString(t *testing.T) {
	v := `{"id":"1.20.1","mainClass":"LegacyMain","minecraftArguments":"--username ${auth_player_name} --quoted \"a b\"","downloads":{"client":{"url":"https://example.invalid/client.jar"}}}`
	p, e := fixtureResolver(t, v, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1"})
	if e != nil {
		t.Fatal(e)
	}
	if p.Launch.LegacyArguments != `--username ${auth_player_name} --quoted "a b"` || !hasReason(p, "legacy_arguments") || !hasReason(p, "download_integrity_missing") {
		t.Fatalf("legacy semantics lost: %+v", p)
	}
}

func TestManifestIntegrityAndURLRejected(t *testing.T) {
	for _, tc := range []struct{ name, manifest string }{{"hash", `{"versions":[{"id":"1.20.1","url":"` + detailURL + `","sha1":"0000000000000000000000000000000000000000"}]}`}, {"host", `{"versions":[{"id":"1.20.1","url":"https://evil.invalid/version.json","sha1":"0000000000000000000000000000000000000000"}]}`}, {"nohash", `{"versions":[{"id":"1.20.1","url":"` + detailURL + `"}]}`}} {
		t.Run(tc.name, func(t *testing.T) {
			r := fixtureResolver(t, vanillaFixture, map[string]string{"https://piston-meta.mojang.com/mc/game/version_manifest_v2.json": tc.manifest})
			if _, e := r.Resolve(context.Background(), Options{GameVersion: "1.20.1"}); e == nil {
				t.Fatal("accepted unverified detail")
			}
		})
	}
}

func TestLoaderProfilesRequireActualPairAndInheritance(t *testing.T) {
	for _, loader := range []string{"fabric", "quilt"} {
		t.Run(loader, func(t *testing.T) {
			base := "https://meta.fabricmc.net/v2/versions/loader/"
			if loader == "quilt" {
				base = "https://meta.quiltmc.org/v3/versions/loader/"
			}
			profile := `{"id":"loader","inheritsFrom":"1.20.1","mainClass":"LoaderClient","arguments":{"game":["--loader","${game_directory}"],"jvm":["-Dloader=true"]},"libraries":[{"name":"org.example:loader:0.1","url":"https://maven.example.invalid/"}]}`
			routes := map[string]string{base + "1.20.1": `[{"loader":{"version":"0.1"}}]`, base + "1.20.1/0.1/profile/json": profile, base + "1.20.1/0.1/server/json": strings.ReplaceAll(profile, "LoaderClient", "LoaderServer")}
			r := fixtureResolver(t, vanillaFixture, routes)
			p, e := r.Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: loader, LoaderVersion: "0.1"})
			if e != nil {
				t.Fatal(e)
			}
			if p.Launch.MainClass != "LoaderClient" || len(p.Launch.GameArguments) != 5 || len(p.Libraries) != 2 || !hasReason(p, "download_integrity_missing") {
				t.Fatalf("overlay not merged: %+v", p)
			}
			p, e = r.Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: loader, LoaderVersion: "0.1", Side: "server"})
			if e != nil || p.Launch.MainClass != "LoaderServer" || !hasReason(p, "server_bootstrap_required") {
				t.Fatalf("server profile absent: %+v %v", p, e)
			}
			if _, e = r.Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: loader, LoaderVersion: "0.2"}); e == nil {
				t.Fatal("unsupported pair accepted")
			}
			routes[base+"1.20.1/0.1/profile/json"] = strings.ReplaceAll(profile, `"inheritsFrom":"1.20.1"`, `"inheritsFrom":"1.19.4"`)
			if _, e = fixtureResolver(t, vanillaFixture, routes).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: loader, LoaderVersion: "0.1"}); e == nil {
				t.Fatal("unverified inheritance accepted")
			}
		})
	}
}

func installerZIP(t *testing.T, files map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, e := z.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write([]byte(s)); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(t.TempDir(), "installer.jar")
	if e := os.WriteFile(p, b.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}

func TestModernInstallerPreservesProcessorsAndIdentity(t *testing.T) {
	for _, loader := range []string{"forge", "neoforge"} {
		t.Run(loader, func(t *testing.T) {
			id := "1.20.1-forge-47.3.0"
			version := "47.3.0"
			coordinate := "net.minecraftforge:forge:1.20.1-47.3.0:universal"
			if loader == "neoforge" {
				id = "neoforge-20.1.1"
				version = "20.1.1"
				coordinate = "net.neoforged:neoforge:20.1.1:universal@jar"
			}
			profile := `{"spec":1,"profile":"` + loader + `","minecraft":"1.20.1","version":"` + id + `","path":"` + coordinate + `","json":"/version.json","data":{"PATCH":{"client":"/data/client.lzma","server":"[net.example:server:1]"}},"processors":[{"jar":"tool:first:1","args":["{ROOT}","{PATCH}"],"sides":["client"]},{"jar":"tool:second:1","args":["{INSTALLER}"],"outputs":{"{PATCH}":"'1111111111111111111111111111111111111111'"}}],"libraries":[{"name":"tool:first:1"}]}`
			versionJSON := `{"id":"` + id + `","inheritsFrom":"1.20.1","mainClass":"InstallerMain","libraries":[{"name":"` + coordinate + `"}]}`
			path := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": versionJSON})
			p, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: loader, LoaderVersion: version, Installer: path})
			if e != nil {
				t.Fatal(e)
			}
			if p.Installer == nil || !p.Installer.ExecutionRequired || len(p.Installer.Processors) != 2 || p.Installer.InputSHA256 == "" || !hasReason(p, "processors_required") {
				t.Fatalf("processor plan lost: %+v", p)
			}
			b, _ := json.Marshal(p)
			if !bytes.Contains(b, []byte("{INSTALLER}")) || bytes.Index(b, []byte("tool:first")) > bytes.Index(b, []byte("tool:second")) {
				t.Fatal("processor order/tokens lost")
			}
			if bytes.Contains(b, []byte(filepath.Dir(path))) {
				t.Fatal("absolute path leaked")
			}
			if _, e = fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: loader, LoaderVersion: "bad", Installer: path}); e == nil {
				t.Fatal("wrong loader identity accepted")
			}
		})
	}
}

func TestLegacyForgeInstallerAndUnknownSpec(t *testing.T) {
	legacy := `{"install":{"minecraft":"1.20.1","target":"1.20.1-forge47.3.0","path":"net.minecraftforge:forge:1.20.1-47.3.0","filePath":"forge-universal.jar"},"versionInfo":{"id":"1.20.1-forge47.3.0","inheritsFrom":"1.20.1","mainClass":"LegacyForge","minecraftArguments":"--tweakClass FMLTweaker","libraries":[]}}`
	path := installerZIP(t, map[string]string{"install_profile.json": legacy, "forge-universal.jar": "archive bytes"})
	r := fixtureResolver(t, vanillaFixture, nil)
	p, e := r.Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0", Installer: path})
	if e != nil {
		t.Fatal(e)
	}
	if p.Installer.Format != "forge_legacy" || p.Launch.LegacyArguments != "--tweakClass FMLTweaker" || !hasReason(p, "legacy_installer") {
		t.Fatalf("legacy unsupported: %+v", p)
	}
	bad := installerZIP(t, map[string]string{"install_profile.json": `{"spec":9,"minecraft":"1.20.1","version":"1.20.1-forge-47.3.0","json":"/version.json"}`, "version.json": `{}`})
	if _, e = r.Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0", Installer: bad}); e == nil {
		t.Fatal("unknown spec accepted")
	}
}

func TestInvalidOptionsAndCancellation(t *testing.T) {
	for _, o := range []Options{{}, {GameVersion: "../1"}, {GameVersion: "1.20.1", Loader: "unknown"}, {GameVersion: "1.20.1", Side: "both"}, {GameVersion: "1.20.1", OS: "plan9"}, {GameVersion: "1.20.1", Arch: "mips"}, {GameVersion: "1.20.1", Loader: "fabric"}, {GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0"}} {
		if _, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), o); e == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := fixtureResolver(t, vanillaFixture, nil).Resolve(ctx, Options{GameVersion: "1.20.1"}); !errors.Is(e, context.Canceled) {
		t.Fatalf("lost cancellation: %v", e)
	}
}

func TestNetworkRedirectAndOversizeRejected(t *testing.T) {
	for _, mode := range []string{"redirect", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			r := &Resolver{Client: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				if mode == "redirect" {
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://evil.invalid/"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(strings.Repeat(" ", 4<<20+1)))}, nil
			})}}
			if _, e := r.Resolve(context.Background(), Options{GameVersion: "1.20.1"}); e == nil {
				t.Fatal("unbounded/untrusted request accepted")
			}
		})
	}
}

type testAdapter struct{ id string }

func (a testAdapter) ID() string { return a.id }
func (a testAdapter) Resolve(context.Context, Options) (Plan, error) {
	return Plan{GameID: a.id, DocumentType: "installation_plan"}, nil
}
func TestRegistryRequiresExplicitUniqueAdapters(t *testing.T) {
	var r Registry
	if e := r.Register(testAdapter{"other-game"}); e != nil {
		t.Fatal(e)
	}
	if e := r.Register(testAdapter{"other-game"}); e == nil {
		t.Fatal("duplicate adapter accepted")
	}
	p, e := r.Resolve(context.Background(), "other-game", Options{})
	if e != nil || p.GameID != "other-game" {
		t.Fatalf("explicit adapter unavailable: %+v %v", p, e)
	}
	if _, e = r.Resolve(context.Background(), "unregistered", Options{}); e == nil {
		t.Fatal("unknown game silently mapped to minecraft")
	}
	if e = r.Register(nil); e == nil {
		t.Fatal("nil adapter accepted")
	}
}

// Real NeoForge installers declare the universal coordinate in install libraries,
// while version.json can contain only FML/tool libraries.
func TestNeoForgeIdentityUsesInstallerLibraries(t *testing.T) {
	profile := `{"spec":1,"minecraft":"1.20.1","version":"neoforge-20.1.1","json":"/version.json","libraries":[{"name":"net.neoforged:neoforge:20.1.1:universal"}],"processors":[]}`
	version := `{"id":"neoforge-20.1.1","inheritsFrom":"1.20.1","mainClass":"NeoMain","libraries":[]}`
	path := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": version})
	p, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "neoforge", LoaderVersion: "20.1.1", Installer: path})
	if e != nil || p.Installer == nil {
		t.Fatalf("real installer identity shape rejected: %v", e)
	}
}

func TestForgeCompleteVersionAndProfileIdentity(t *testing.T) {
	profile := `{"spec":1,"minecraft":"1.20.1","version":"1.20.1-forge-47.3.0","path":"net.minecraftforge:forge:1.20.1-47.3.0","json":"/version.json"}`
	version := `{"id":"1.20.1-forge-47.3.0","inheritsFrom":"1.20.1","mainClass":"ForgeMain","libraries":[]}`
	path := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": version})
	for _, requested := range []string{"47.3.0", "1.20.1-47.3.0"} {
		p, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: requested, Installer: path})
		if e != nil || p.LoaderVersion != "1.20.1-47.3.0" {
			t.Fatalf("full build id not canonical: %+v %v", p, e)
		}
	}
	profile = strings.ReplaceAll(profile, "1.20.1-forge-47.3.0", "neoforge-20.1.1")
	version = strings.ReplaceAll(version, "1.20.1-forge-47.3.0", "neoforge-20.1.1")
	bad := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": version})
	if _, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0", Installer: bad}); e == nil {
		t.Fatal("contradictory profile identity accepted")
	}
}

func TestOverlayJavaRequirementAndMissingSpec(t *testing.T) {
	profile := `{"minecraft":"1.20.1","version":"1.20.1-forge-47.3.0","path":"net.minecraftforge:forge:1.20.1-47.3.0","json":"/version.json"}`
	version := `{"id":"1.20.1-forge-47.3.0","inheritsFrom":"1.20.1","mainClass":"ForgeMain","javaVersion":{"majorVersion":21,"component":"loader-java"},"libraries":[]}`
	path := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": version})
	p, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0", Installer: path})
	if e != nil || p.Java.MajorVersion != 21 || !hasReason(p, "installer_spec_missing") {
		t.Fatalf("overlay Java/missing spec lost: java=%+v err=%v", p.Java, e)
	}
}

func TestInstallerRejectsDuplicateJSONKeys(t *testing.T) {
	profile := `{"spec":1,"minecraft":"different","minecraft":"1.20.1","version":"1.20.1-forge-47.3.0","path":"net.minecraftforge:forge:1.20.1-47.3.0","json":"/version.json"}`
	path := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": `{"id":"1.20.1-forge-47.3.0","inheritsFrom":"1.20.1"}`})
	if _, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0", Installer: path}); e == nil {
		t.Fatal("ambiguous metadata accepted")
	}
}

func TestProfilesRejectAmbiguousAndDeepJSON(t *testing.T) {
	for _, detail := range []string{`{"id":"wrong","id":"1.20.1","downloads":{"client":{}}}`, `{"id":"1.20.1","future":` + strings.Repeat("[", 66) + `0` + strings.Repeat("]", 66) + `,"downloads":{"client":{}}}`} {
		if _, e := fixtureResolver(t, detail, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1"}); e == nil {
			t.Fatal("accepted ambiguous/deep upstream profile")
		}
	}
}

func TestLibraryMavenClassifierExtensionAndMissingIntegrity(t *testing.T) {
	body := `{"id":"1.20.1","mainClass":"Main","javaVersion":{"majorVersion":17},"downloads":{"client":{"url":"https://example.invalid/game.jar","sha1":"1111111111111111111111111111111111111111","size":1}},"libraries":[{"name":"net.example:lib:1.0:all@zip","url":"https://repo.example.invalid/releases/","sha256":"1111111111111111111111111111111111111111111111111111111111111111","size":3}]}`
	p, e := fixtureResolver(t, body, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", OS: "linux", Arch: "arm64"})
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Libraries) != 1 || p.Libraries[0].Artifact.URL != "https://repo.example.invalid/releases/net/example/lib/1.0/lib-1.0-all.zip" || p.Libraries[0].Artifact.SHA256 == "" {
		t.Fatalf("coordinate incorrectly expanded: %+v", p.Libraries)
	}
}

func TestMinecraftAdapterRegistration(t *testing.T) {
	var r Registry
	if e := r.Register(MinecraftJavaAdapter{Resolver: fixtureResolver(t, vanillaFixture, nil)}); e != nil {
		t.Fatal(e)
	}
	p, e := r.Resolve(context.Background(), "minecraft-java", Options{GameVersion: "1.20.1"})
	if e != nil || p.GameVersion != "1.20.1" {
		t.Fatalf("builtin adapter failed: %+v %v", p, e)
	}
}

// The loader's explicit Java requirement applies to the server descriptor too;
// applying it must not bring client main classes or client libraries along.
func TestServerInstallerKeepsExplicitJavaRequirement(t *testing.T) {
	profile := `{"spec":1,"minecraft":"1.20.1","version":"1.20.1-forge-47.3.0","path":"net.minecraftforge:forge:1.20.1-47.3.0","json":"/version.json"}`
	version := `{"id":"1.20.1-forge-47.3.0","inheritsFrom":"1.20.1","mainClass":"ClientOnlyMain","javaVersion":{"majorVersion":21,"component":"loader-java"},"libraries":[{"name":"client.only:library:1"}]}`
	installer := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": version})
	p, e := fixtureResolver(t, vanillaFixture, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0", Side: "server", Installer: installer})
	if e != nil {
		t.Fatal(e)
	}
	if p.Java.MajorVersion != 21 || p.Java.Component != "loader-java" || !hasReason(p, "java_requirement_override") {
		t.Fatalf("explicit server Java requirement lost: %+v", p.Java)
	}
	if p.Launch.MainClass != "" || len(p.Libraries) != 0 || p.Launch.Mode != "installer_server_bootstrap" {
		t.Fatal("Java requirement imported client launch metadata")
	}
}
