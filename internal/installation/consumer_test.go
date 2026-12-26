package installation

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDefaultUserJVMArgumentsRemainSeparateAndConditional(t *testing.T) {
	detail := `{"id":"1.20.1","mainClass":"Main","arguments":{"jvm":["-cp"],"default-user-jvm":["-Xmx2G",{"rules":[{"action":"allow","os":{"name":"windows"}}],"value":"-Duser=\u0024{auth_player_name}"}]},"downloads":{"client":{"url":"https://example.invalid/client.jar"}}}`
	p, err := fixtureResolver(t, detail, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", OS: "windows", Arch: "x86_64"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Launch.JVMArguments) != 1 || len(p.Launch.DefaultUserJVMArguments) != 2 {
		t.Fatalf("default arguments were lost or merged: %+v", p.Launch)
	}
	if !bytes.Contains(p.Launch.DefaultUserJVMArguments[1], []byte("rules")) || !hasReason(p, "conditions_preserved") {
		t.Fatalf("conditional arguments were interpreted or lost: %+v", p)
	}
	if !bytes.Contains(p.Profiles[0].Data, []byte("default-user-jvm")) {
		t.Fatal("raw profile was changed")
	}
}

func TestDefaultUserJVMArgumentsMissingAndNullSemantics(t *testing.T) {
	missing := `{"id":"1.20.1","mainClass":"Main","downloads":{"client":{"url":"https://example.invalid/client.jar"}},"unknownArgumentField":"kept"}`
	p, err := fixtureResolver(t, missing, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1"})
	if err != nil || p.Launch.DefaultUserJVMArguments == nil || len(p.Launch.DefaultUserJVMArguments) != 0 || !bytes.Contains(p.Profiles[0].Data, []byte("unknownArgumentField")) {
		t.Fatalf("missing argument set should be empty while unknown fields remain raw: %+v %v", p.Launch, err)
	}
	for _, raw := range []string{`{"id":"1.20.1","arguments":{"default-user-jvm":null}}`, `{"id":"1.20.1","arguments":{"default-user-jvm":{}}}`} {
		if _, err = parseProfile([]byte(raw)); err == nil {
			t.Fatalf("accepted non-array argument set: %s", raw)
		}
	}
}

func TestWindowsServerDownloadSelectionIsExplicit(t *testing.T) {
	detail := `{"id":"1.20.1","downloads":{"server":{"url":"https://example.invalid/server.jar","size":10},"windows_server":{"url":"https://example.invalid/server.exe","size":20}}}`
	for _, tc := range []struct {
		os   string
		want []string
	}{{"windows", []string{"server", "windows_server"}}, {"linux", []string{"server"}}, {"", []string{"server"}}} {
		t.Run(tc.os, func(t *testing.T) {
			p, err := fixtureResolver(t, detail, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Side: "server", OS: tc.os})
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Downloads) != len(tc.want) {
				t.Fatalf("selected download = %+v, want %v", p.Downloads, tc.want)
			}
			for i, want := range tc.want {
				if p.Downloads[i].ID != want {
					t.Fatalf("selected download = %+v, want %v", p.Downloads, tc.want)
				}
			}
		})
	}
	missingWindows := `{"id":"1.20.1","downloads":{"server":{"url":"https://example.invalid/server.jar"}}}`
	p, err := fixtureResolver(t, missingWindows, nil).Resolve(context.Background(), Options{GameVersion: "1.20.1", Side: "server", OS: "windows"})
	if err != nil || p.Downloads[0].ID != "server" {
		t.Fatalf("absent optional Windows binary should retain server jar: %+v %v", p.Downloads, err)
	}
}

func TestLibraryConsumerFlagsDefaultTrueAndRejectInvalidValues(t *testing.T) {
	for _, tc := range []struct {
		name, raw               string
		classpath, downloadable bool
	}{
		{"absent", `{"name":"a:b:1","other":{"keep":true}}`, true, true},
		{"snake_case", `{"name":"a:b:1","include_in_classpath":false,"downloadable":false}`, false, false},
		{"camel_case", `{"name":"a:b:1","includeInClasspath":false,"downloadable":true}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Plan{Status: "described"}
			libs, err := parseLibraries(&p, []json.RawMessage{json.RawMessage(tc.raw)}, "libraries")
			if err != nil || len(libs) != 1 {
				t.Fatalf("parse libraries: %+v %v", libs, err)
			}
			if libs[0].IncludeInClasspath != tc.classpath || libs[0].Downloadable != tc.downloadable || !bytes.Equal(libs[0].Raw, []byte(tc.raw)) {
				t.Fatalf("consumer flags or raw lost: %+v", libs[0])
			}
		})
	}
	for _, raw := range []string{
		`{"name":"a:b:1","include_in_classpath":null}`,
		`{"name":"a:b:1","downloadable":"false"}`,
		`{"name":"a:b:1","include_in_classpath":false,"includeInClasspath":true}`,
	} {
		p := Plan{Status: "described"}
		if _, err := parseLibraries(&p, []json.RawMessage{json.RawMessage(raw)}, "libraries"); err == nil {
			t.Fatalf("accepted invalid flag in %s", raw)
		}
	}
}

func TestInstallationSourcesLinkProfilesAndInstallerByFetchOrder(t *testing.T) {
	const when = "2026-10-31T09:12:13Z"
	clock := func() time.Time { parsed, _ := time.Parse(time.RFC3339, when); return parsed }
	r := fixtureResolver(t, vanillaFixture, nil)
	r.Clock = clock
	p, err := r.Resolve(context.Background(), Options{GameVersion: "1.20.1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sources) != 2 || p.Sources[0].Kind != "version_catalog" || p.Sources[1].Kind != "version_detail" || p.Profiles[0].SourceIndex == nil || *p.Profiles[0].SourceIndex != 1 {
		t.Fatalf("catalog and version detail linkage wrong: %+v %+v", p.Sources, p.Profiles)
	}
	for _, source := range p.Sources {
		if source.FetchedAt.Format(time.RFC3339) != when || source.SHA256 == "" {
			t.Fatalf("missing fetch time/hash: %+v", source)
		}
	}
	profile := `{"spec":1,"minecraft":"1.20.1","version":"1.20.1-forge-47.3.0","path":"net.minecraftforge:forge:1.20.1-47.3.0:universal","json":"/version.json"}`
	version := `{"id":"1.20.1-forge-47.3.0","inheritsFrom":"1.20.1","mainClass":"Forge","libraries":[{"name":"net.minecraftforge:forge:1.20.1-47.3.0:universal"}]}`
	path := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": version})
	r = fixtureResolver(t, vanillaFixture, nil)
	r.Clock = clock
	p, err = r.Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "forge", LoaderVersion: "47.3.0", Installer: path})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sources) != 3 || p.Sources[2].Kind != "installer" || p.Sources[2].SHA256 != p.Installer.InputSHA256 || p.Installer.SourceIndex == nil || *p.Installer.SourceIndex != 2 || p.Profiles[1].SourceIndex == nil || *p.Profiles[1].SourceIndex != 2 {
		t.Fatalf("installer linkage wrong: %+v %+v %+v", p.Sources, p.Installer, p.Profiles)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), path) {
		t.Fatal("local installer path leaked into plan")
	}
}

func TestLoaderProfileSourceIndexAndFetchTime(t *testing.T) {
	const when = "2026-10-31T09:12:13Z"
	base := "https://meta.fabricmc.net/v2/versions/loader/"
	profile := `{"id":"fabric-loader-0.1-1.20.1","inheritsFrom":"1.20.1","mainClass":"FabricMain","arguments":{"default-user-jvm":["-Dfabric=true"]}}`
	r := fixtureResolver(t, vanillaFixture, map[string]string{base + "1.20.1": `[{"loader":{"version":"0.1"}}]`, base + "1.20.1/0.1/profile/json": profile})
	r.Clock = func() time.Time { parsed, _ := time.Parse(time.RFC3339, when); return parsed }
	p, err := r.Resolve(context.Background(), Options{GameVersion: "1.20.1", Loader: "fabric", LoaderVersion: "0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sources) != 4 || p.Sources[2].Kind != "loader_pair_catalog" || p.Sources[3].Kind != "loader_profile" || p.Profiles[1].SourceIndex == nil || *p.Profiles[1].SourceIndex != 3 {
		t.Fatalf("loader source linkage wrong: %+v %+v", p.Sources, p.Profiles)
	}
	if p.Sources[3].FetchedAt.Format(time.RFC3339) != when || len(p.Launch.DefaultUserJVMArguments) != 1 {
		t.Fatalf("loader source timestamp/args lost: %+v %+v", p.Sources[3], p.Launch)
	}
}
