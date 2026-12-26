package installation

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"nexusmc.local/nexusmeta/internal/input"
)

func resolveInstaller(ctx context.Context, p *Plan, o Options) error {
	pkg, e := input.Open(ctx, o.Installer)
	if e != nil {
		return e
	}
	defer pkg.Close()
	raw, e := pkg.Read(ctx, "install_profile.json")
	if e != nil {
		return errorsInstaller()
	}
	if !jsonObject(raw) {
		return errMetadata
	}
	var profile struct {
		Spec       *int              `json:"spec"`
		Minecraft  string            `json:"minecraft"`
		Version    string            `json:"version"`
		JSON       string            `json:"json"`
		Path       string            `json:"path"`
		Processors []json.RawMessage `json:"processors"`
		Data       json.RawMessage   `json:"data"`
		Libraries  []json.RawMessage `json:"libraries"`
		Install    *struct {
			Minecraft string `json:"minecraft"`
			Target    string `json:"target"`
			Path      string `json:"path"`
			FilePath  string `json:"filePath"`
		} `json:"install"`
		VersionInfo json.RawMessage `json:"versionInfo"`
	}
	if json.Unmarshal(raw, &profile) != nil {
		return errMetadata
	}
	if profile.Spec != nil && *profile.Spec != 0 && *profile.Spec != 1 {
		return errorsInstaller()
	}
	format := o.Loader + "_modern"
	var versionRaw []byte
	var embedded []string
	if profile.Install != nil {
		if o.Loader != "forge" || profile.Install.Minecraft != o.GameVersion || !forgeCoordinate(profile.Install.Path, o.GameVersion, o.LoaderVersion) {
			return errorsInstaller()
		}
		format = "forge_legacy"
		profile.Minecraft = profile.Install.Minecraft
		profile.Version = profile.Install.Target
		profile.Path = profile.Install.Path
		versionRaw = bytes.Clone(profile.VersionInfo)
		if profile.Install.FilePath != "" {
			found := false
			for _, n := range pkg.Names() {
				if n == profile.Install.FilePath {
					found = true
					break
				}
			}
			if !found {
				return errorsInstaller()
			}
			embedded = append(embedded, profile.Install.FilePath)
		}
		p.reason("legacy_installer", "installer")
	} else {
		if profile.Spec == nil {
			p.reason("installer_spec_missing", "installer.spec")
		}
		if profile.Minecraft != o.GameVersion || profile.JSON == "" {
			return errorsInstaller()
		}
		name := strings.TrimPrefix(profile.JSON, "/")
		if name != "version.json" {
			return errorsInstaller()
		}
		versionRaw, e = pkg.Read(ctx, name)
		if e != nil {
			return errorsInstaller()
		}
		embedded = append(embedded, name)
	}
	u, e := parseProfile(versionRaw)
	if e != nil || u.InheritsFrom != o.GameVersion || u.ID != profile.Version {
		return errorsInstaller()
	}
	identityProfile := u
	identityProfile.Libraries = append(append([]json.RawMessage{}, u.Libraries...), profile.Libraries...)
	if !loaderIdentity(o, profile.Path, identityProfile, profile.Install != nil) {
		return errorsInstaller()
	}
	if len(profile.Processors) > 1000 {
		return errorsInstaller()
	}
	for _, processor := range profile.Processors {
		var proc struct {
			Jar       string            `json:"jar"`
			Classpath []string          `json:"classpath"`
			Args      []string          `json:"args"`
			Sides     []string          `json:"sides"`
			Outputs   map[string]string `json:"outputs"`
		}
		if !jsonObject(processor) || json.Unmarshal(processor, &proc) != nil || proc.Jar == "" {
			return errorsInstaller()
		}
	}
	libs, e := parseLibraries(p, profile.Libraries, "installer.libraries")
	if e != nil {
		return e
	}
	p.Installer = &Installer{Format: format, Spec: profile.Spec, Minecraft: profile.Minecraft, Version: profile.Version, InputSHA256: pkg.SHA256, InputSize: pkg.Size, ExecutionRequired: len(profile.Processors) > 0, Processors: profile.Processors, Data: profile.Data, Libraries: libs, RawProfile: bytes.Clone(raw), EmbeddedFiles: embedded}
	if p.Installer.Processors == nil {
		p.Installer.Processors = []json.RawMessage{}
	}
	if len(profile.Processors) > 0 {
		p.reason("processors_required", "installer.processors")
	}
	if len(profile.Data) > 0 {
		p.reason("installer_tokens_preserved", "installer.data")
	}
	p.Profiles = append(p.Profiles, Profile{Kind: o.Loader + "_version", Data: bytes.Clone(versionRaw)})
	if e = applyJavaRequirement(p, u); e != nil {
		return e
	}
	if o.Side == "client" {
		if e = applyProfile(p, u, true); e != nil {
			return e
		}
		p.Launch.InheritsFrom = o.GameVersion
	} else {
		p.Launch.Mode = "installer_server_bootstrap"
		p.reason("installer_server_bootstrap_required", "launch")
	}
	return nil
}

func errorsInstaller() error { return errMetadata }
func forgeCoordinate(coordinate, game, version string) bool {
	parts := strings.Split(strings.Split(coordinate, "@")[0], ":")
	if len(parts) < 3 || parts[0] != "net.minecraftforge" || parts[1] != "forge" {
		return false
	}
	return parts[2] == version || parts[2] == game+"-"+version
}
func loaderIdentity(o Options, coordinate string, u upstreamProfile, legacy bool) bool {
	if o.Loader == "forge" {
		short := strings.TrimPrefix(o.LoaderVersion, o.GameVersion+"-")
		// Older install/versionInfo profiles use this exact capitalized marker.
		// The game and complete build identity still match without normalization.
		historicalID := legacy && u.ID == o.GameVersion+"-Forge"+short
		if !historicalID && u.ID != o.GameVersion+"-forge-"+short && u.ID != o.GameVersion+"-forge"+short && u.ID != o.GameVersion+"-forge"+o.GameVersion+"-"+short {
			return false
		}
		if coordinate != "" && forgeCoordinate(coordinate, o.GameVersion, o.LoaderVersion) {
			return true
		}
		for _, raw := range u.Libraries {
			var l struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &l) == nil && forgeCoordinate(l.Name, o.GameVersion, o.LoaderVersion) {
				return true
			}
		}
		return false
	}
	if u.ID != "neoforge-"+o.LoaderVersion {
		return false
	}
	for _, raw := range u.Libraries {
		var l struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &l) == nil {
			parts := strings.Split(strings.Split(l.Name, "@")[0], ":")
			if len(parts) >= 3 && parts[0] == "net.neoforged" && parts[1] == "neoforge" && parts[2] == o.LoaderVersion {
				return true
			}
		}
	}
	if coordinate != "" {
		parts := strings.Split(strings.Split(coordinate, "@")[0], ":")
		if len(parts) >= 3 && parts[0] == "net.neoforged" && parts[1] == "neoforge" && parts[2] == o.LoaderVersion {
			return true
		}
	}
	return false
}
