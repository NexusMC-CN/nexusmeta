package resource

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// parseBedrockServerPlugin reads the declared API of a Nukkit or PocketMine
// plugin. The caller must establish the container family before dispatching a
// plugin.yml: the same filename is used by Bukkit and both Bedrock servers.
func parseBedrockServerPlugin(loader string, v any) ([]Component, error) {
	if !oneOf(loader, "nukkit", "pmmp") {
		return nil, errDescriptor
	}
	m, ok := object(v)
	if !ok || !text(m["name"]) || scalarString(m["version"]) == "" || !text(m["main"]) {
		return nil, errDescriptor
	}
	api, present := m["api"]
	if !present {
		return nil, errDescriptor
	}
	if list, ok := api.([]any); ok {
		if len(list) == 0 || len(list) > 64 {
			return nil, errDescriptor
		}
		for _, item := range list {
			if scalarString(item) == "" {
				return nil, errDescriptor
			}
		}
	} else if scalarString(api) == "" {
		return nil, errDescriptor
	}
	deps := subset(m, "depend", "softdepend", "loadbefore")
	for _, value := range deps {
		list, ok := value.([]any)
		if !ok || len(list) > MaxComponents {
			return nil, errDescriptor
		}
		for _, item := range list {
			if !text(item) {
				return nil, errDescriptor
			}
		}
	}
	c := component("plugin", loader, stringValue(m["name"]), scalarString(m["version"]), stringValue(m["name"]))
	c.GameID, c.Environment = "minecraft-bedrock", "server"
	c.Constraints["api_version"] = raw(api)
	c.Metadata = map[string]json.RawMessage{"main": raw(m["main"])}
	if value, present := m["description"]; present {
		if !metadataString(value) {
			return nil, errDescriptor
		}
		c.Metadata["description"] = raw(value)
	}
	if value, present := m["load"]; present {
		if !oneOf(stringValue(value), "STARTUP", "POSTWORLD") {
			return nil, errDescriptor
		}
		c.Constraints["load_phase"] = raw(value)
	}
	if value, present := m["mcpe-protocol"]; present {
		if loader != "pmmp" {
			return nil, errDescriptor
		}
		if _, ok := integer(value); !ok {
			list, ok := value.([]any)
			if !ok || len(list) == 0 || len(list) > 64 {
				return nil, errDescriptor
			}
			for _, x := range list {
				if _, ok := integer(x); !ok {
					return nil, errDescriptor
				}
			}
		}
		c.Constraints["mcpe_protocol"] = raw(value)
	}
	c.Dependencies = raw(deps)
	return []Component{c}, nil
}

// leviManifestKind separates the lip package schema from old LeviLamina
// runtime manifests and unrelated Bedrock manifest.json files.
func leviManifestKind(v any) (string, error) {
	m, ok := object(v)
	if !ok {
		return "", errDescriptor
	}
	if format, present := m["format"]; present {
		if format != "bf45b1" {
			return "", errSchema
		}
		return "lip", nil
	}
	if text(m["name"]) && text(m["version"]) {
		return "legacy", nil
	}
	return "", nil
}

// lip prefers tooth.json over manifest.json when both exist. Report that
// ambiguity instead of combining their declarations.
func leviManifestConflict(hasTooth, hasManifest bool) (Diagnostic, bool) {
	if !hasTooth || !hasManifest {
		return Diagnostic{}, false
	}
	return Diagnostic{Code: "legacy_manifest_precedence", Severity: "warning", DescriptorPath: "tooth.json", Message: "Legacy tooth.json takes precedence over manifest.json; declarations were not combined."}, true
}

func parseLeviLamina(v any) ([]Component, error) {
	kind, err := leviManifestKind(v)
	if err != nil {
		return nil, err
	}
	if kind == "legacy" {
		return nil, errSchema
	}
	if kind != "lip" {
		return nil, errDescriptor
	}
	m, _ := object(v)
	if !lipID.MatchString(stringValue(m["id"])) || !lipSemVer.MatchString(stringValue(m["version"])) {
		return nil, errDescriptor
	}
	mod, ok := object(m["mod"])
	if !ok || !text(mod["loader"]) || !text(mod["entry"]) {
		return nil, errDescriptor
	}
	deps := map[string]any{}
	if value, present := m["dependencies"]; present {
		var ok bool
		deps, ok = object(value)
		if !ok || len(deps) > MaxComponents {
			return nil, errDescriptor
		}
		for name, dep := range deps {
			if !lipID.MatchString(name) || len(name) > 256 {
				return nil, errDescriptor
			}
			if version, yes := dep.(string); yes {
				if version == "" {
					return nil, errDescriptor
				}
				continue
			}
			item, yes := object(dep)
			if !yes {
				return nil, errDescriptor
			}
			if version, present := item["version"]; present && !text(version) {
				return nil, errDescriptor
			}
			if source, present := item["source"]; present {
				if !text(source) {
					choices, ok := source.([]any)
					if !ok || len(choices) == 0 || len(choices) > MaxComponents {
						return nil, errDescriptor
					}
					for _, choice := range choices {
						if !text(choice) {
							return nil, errDescriptor
						}
					}
				}
			}
			if flag, present := item["mod"]; present {
				if _, hasSource := item["source"]; !hasSource {
					return nil, errDescriptor
				}
				if _, yes := flag.(bool); !yes {
					return nil, errDescriptor
				}
			}
		}
	}
	id := stringValue(m["id"])
	c := component("mod", "levilamina", id, stringValue(m["version"]), id)
	c.GameID = "minecraft-bedrock"
	c.Constraints["format"] = raw("bf45b1")
	c.Constraints["mod_loader"] = raw(mod["loader"])
	c.Constraints["entry"] = raw(mod["entry"])
	for _, key := range []string{"platform", "runtime"} {
		if value, present := m[key]; present {
			if !text(value) || key == "platform" && !oneOf(stringValue(value), "server", "client") {
				return nil, errDescriptor
			}
			c.Constraints[key] = raw(value)
		}
	}
	if info, present := m["info"]; present {
		details, ok := object(info)
		if !ok {
			return nil, errDescriptor
		}
		if name, present := details["name"]; present {
			if !text(name) {
				return nil, errDescriptor
			}
			c.DisplayName = stringValue(name)
		}
		if summary, present := details["description"]; present {
			if !metadataString(summary) {
				return nil, errDescriptor
			}
			c.Metadata = map[string]json.RawMessage{"description": raw(summary)}
		}
	}
	c.Dependencies = raw(deps)
	return []Component{c}, nil
}

var endstoneEntry = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*:[A-Za-z_][A-Za-z0-9_.]*$`)
var endstoneName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var lipID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var lipSemVer = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// parseEndstoneWheel consumes only wheel metadata and its entry-points file.
// It never imports Python modules, and therefore cannot infer the plugin's
// runtime api_version or any declarations made inside Python classes.
func parseEndstoneWheel(metadata, entryPoints []byte) ([]Component, error) {
	if len(metadata) == 0 || len(entryPoints) == 0 || len(metadata) > MaxMetadataBytes || len(entryPoints) > MaxMetadataBytes || !utf8.Valid(metadata) || !utf8.Valid(entryPoints) || strings.ContainsRune(string(metadata)+string(entryPoints), 0) {
		return nil, errDescriptor
	}
	name, version := "", ""
	requirements := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(metadata), "\r\n", "\n"), "\n") {
		if line == "" {
			break
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, errDescriptor
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(key) {
		case "name":
			if name != "" || value == "" {
				return nil, errDescriptor
			}
			name = value
		case "version":
			if version != "" || value == "" {
				return nil, errDescriptor
			}
			version = value
		case "requires-dist":
			if value == "" || len(requirements) >= MaxComponents {
				return nil, errDescriptor
			}
			requirements = append(requirements, value)
		}
	}
	if !strings.HasPrefix(strings.ToLower(name), "endstone-") || !endstoneName.MatchString(name) || !text(version) {
		return nil, errDescriptor
	}
	expected := strings.TrimPrefix(strings.ToLower(name), "endstone-")
	inEndstone := false
	sectionSeen := false
	points := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(entryPoints), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") {
				return nil, errDescriptor
			}
			inEndstone = strings.TrimSpace(line[1:len(line)-1]) == "endstone"
			if inEndstone {
				if sectionSeen {
					return nil, errDescriptor
				}
				sectionSeen = true
			}
			continue
		}
		if !inEndstone {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || !endstoneName.MatchString(key) || !endstoneEntry.MatchString(value) || len(points) >= MaxComponents {
			return nil, errDescriptor
		}
		if _, exists := points[key]; exists {
			return nil, errDescriptor
		}
		points[key] = value
	}
	if !sectionSeen || len(points) != 1 {
		return nil, errDescriptor
	}
	for key, value := range points {
		if key != expected {
			return nil, errDescriptor
		}
		runtimeName := strings.ReplaceAll(key, "-", "_")
		c := component("plugin", "endstone", runtimeName, version, runtimeName)
		c.GameID, c.Environment = "minecraft-bedrock", "server"
		c.Constraints["entry_point"] = raw(value)
		c.Metadata = map[string]json.RawMessage{"distribution": raw(name)}
		c.Dependencies = raw(requirements)
		return []Component{c}, nil
	}
	return nil, errDescriptor
}
