package installation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// Forge 1.7.10 installers use a capitalized marker in both the install target
// and version profile ID. The build suffix is part of the exact Maven identity.
func TestLegacyForgeHistoricalMarker(t *testing.T) {
	for _, tc := range []struct {
		name, id, minecraft, inheritsFrom, coordinate string
		wantError                                     bool
	}{
		{name: "official uppercase", id: "1.7.10-Forge10.13.4.1614-1.7.10"},
		{name: "lowercase", id: "1.7.10-forge10.13.4.1614-1.7.10"},
		{name: "wrong game ID", id: "1.7.9-Forge10.13.4.1614-1.7.10", wantError: true},
		{name: "wrong build ID", id: "1.7.10-Forge10.13.4.1558-1.7.10", wantError: true},
		{name: "all caps marker", id: "1.7.10-FORGE10.13.4.1614-1.7.10", wantError: true},
		{name: "mixed case marker", id: "1.7.10-fOrGe10.13.4.1614-1.7.10", wantError: true},
		{name: "wrong install game", minecraft: "1.7.9", wantError: true},
		{name: "wrong inherited game", inheritsFrom: "1.7.9", wantError: true},
		{name: "wrong coordinate game", coordinate: "net.minecraftforge:forge:1.7.9-10.13.4.1614-1.7.10", wantError: true},
		{name: "wrong coordinate build", coordinate: "net.minecraftforge:forge:1.7.10-10.13.4.1558-1.7.10", wantError: true},
		{name: "wrong coordinate marker", coordinate: "net.minecraftforge:Forge:1.7.10-10.13.4.1614-1.7.10", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, minecraft, inheritsFrom, coordinate := tc.id, tc.minecraft, tc.inheritsFrom, tc.coordinate
			if id == "" {
				id = "1.7.10-Forge10.13.4.1614-1.7.10"
			}
			if minecraft == "" {
				minecraft = "1.7.10"
			}
			if inheritsFrom == "" {
				inheritsFrom = "1.7.10"
			}
			if coordinate == "" {
				coordinate = "net.minecraftforge:forge:1.7.10-10.13.4.1614-1.7.10"
			}
			profile, err := json.Marshal(map[string]any{
				"install":     map[string]any{"minecraft": minecraft, "target": id, "path": coordinate, "filePath": "forge-universal.jar"},
				"versionInfo": map[string]any{"id": id, "inheritsFrom": inheritsFrom, "mainClass": "net.minecraft.launchwrapper.Launch", "minecraftArguments": "--tweakClass cpw.mods.fml.common.launcher.FMLTweaker", "libraries": []any{}},
			})
			if err != nil {
				t.Fatal(err)
			}
			filename := installerZIP(t, map[string]string{"install_profile.json": string(profile), "forge-universal.jar": "fixture bytes"})
			p := Plan{Status: "described"}
			err = resolveInstaller(context.Background(), &p, Options{GameVersion: "1.7.10", Loader: "forge", LoaderVersion: "1.7.10-10.13.4.1614-1.7.10", Side: "client", Installer: filename})
			if tc.wantError {
				if !errors.Is(err, errMetadata) {
					t.Fatalf("invalid historical identity accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("valid historical identity rejected: %v", err)
			}
			if p.Installer == nil || p.Installer.Format != "forge_legacy" || p.Installer.Version != id || p.Launch.MainClass != "net.minecraft.launchwrapper.Launch" || p.Launch.InheritsFrom != "1.7.10" || !hasReason(p, "legacy_installer") {
				t.Fatalf("historical installation declarations lost: %+v", p)
			}
		})
	}
}

func TestHistoricalForgeMarkerDoesNotWidenModernIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, loader, version, id, coordinate string
	}{
		{"modern Forge", "forge", "1.20.1-47.3.0", "1.20.1-Forge47.3.0", "net.minecraftforge:forge:1.20.1-47.3.0"},
		{"NeoForge", "neoforge", "20.1.1", "NeoForge-20.1.1", "net.neoforged:neoforge:20.1.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := `{"spec":1,"minecraft":"1.20.1","version":"` + tc.id + `","path":"` + tc.coordinate + `","json":"/version.json"}`
			version := `{"id":"` + tc.id + `","inheritsFrom":"1.20.1","mainClass":"LoaderMain","libraries":[]}`
			filename := installerZIP(t, map[string]string{"install_profile.json": profile, "version.json": version})
			p := Plan{Status: "described"}
			if err := resolveInstaller(context.Background(), &p, Options{GameVersion: "1.20.1", Loader: tc.loader, LoaderVersion: tc.version, Side: "client", Installer: filename}); !errors.Is(err, errMetadata) {
				t.Fatalf("historical marker compatibility escaped legacy Forge: %v", err)
			}
		})
	}
}
