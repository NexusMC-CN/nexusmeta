package resource

import (
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

func integer(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, e := strconv.ParseInt(string(n), 10, 64)
	return i, e == nil && i >= 0 && i <= 2147483647
}

type packVersion struct{ major, minor int64 }

func formatVersion(v any, maximum bool) (packVersion, bool) {
	minor := int64(0)
	if maximum {
		minor = 2147483647
	}
	if n, ok := integer(v); ok {
		return packVersion{n, minor}, true
	}
	a, ok := v.([]any)
	if !ok || (len(a) != 1 && len(a) != 2) {
		return packVersion{}, false
	}
	major, ok := integer(a[0])
	if !ok {
		return packVersion{}, false
	}
	if len(a) == 2 {
		minor, ok = integer(a[1])
		if !ok {
			return packVersion{}, false
		}
	}
	return packVersion{major, minor}, true
}
func lessVersion(a, b packVersion) bool {
	return a.major < b.major || a.major == b.major && a.minor < b.minor
}
func oldRange(v any) (int64, int64, bool) {
	if n, ok := integer(v); ok {
		return n, n, true
	}
	if a, ok := v.([]any); ok && len(a) == 2 {
		min, ok := integer(a[0])
		max, yes := integer(a[1])
		return min, max, ok && yes && min <= max
	}
	if m, ok := object(v); ok {
		min, ok := integer(m["min_inclusive"])
		max, yes := integer(m["max_inclusive"])
		return min, max, ok && yes && min <= max
	}
	return 0, 0, false
}

var namespace = regexp.MustCompile(`^[a-z0-9_.-]+$`)
var overlayName = regexp.MustCompile(`^[a-z0-9_-]+$`)

func (s *inspector) parseJavaPack(name, full string, v any, names []string) ([]Component, error) {
	m, ok := object(v)
	if !ok {
		return nil, errDescriptor
	}
	pack, ok := object(m["pack"])
	if !ok {
		return nil, errDescriptor
	}
	description, present := pack["description"]
	if !present {
		return nil, errDescriptor
	}
	switch description.(type) {
	case string, map[string]any, []any:
	default:
		return nil, errDescriptor
	}
	constraints := map[string]json.RawMessage{}
	packFormat, hasOld := pack["pack_format"]
	var oldValue int64
	if hasOld {
		var ok bool
		oldValue, ok = integer(packFormat)
		if !ok {
			return nil, errDescriptor
		}
		constraints["pack_format"] = raw(packFormat)
	}
	if x, exists := pack["supported_formats"]; exists {
		min, max, ok := oldRange(x)
		if !ok || hasOld && (oldValue < min || oldValue > max) {
			return nil, errDescriptor
		}
		constraints["supported_formats"] = raw(x)
	}
	minValue, hasMin := pack["min_format"]
	maxValue, hasMax := pack["max_format"]
	if hasMin || hasMax {
		min, minOK := formatVersion(minValue, false)
		max, maxOK := formatVersion(maxValue, true)
		if !hasMin || !hasMax || !minOK || !maxOK || lessVersion(max, min) {
			return nil, errDescriptor
		}
		constraints["min_format"] = raw(minValue)
		constraints["max_format"] = raw(maxValue)
	} else if !hasOld {
		return nil, errDescriptor
	}
	overlayDirs := []string{}
	if o, exists := m["overlays"]; exists {
		overlays, ok := object(o)
		if !ok {
			return nil, errDescriptor
		}
		entries, ok := overlays["entries"].([]any)
		if !ok || len(entries) > MaxComponents {
			return nil, errDescriptor
		}
		for _, v := range entries {
			entry, ok := object(v)
			if !ok || !overlayName.MatchString(stringValue(entry["directory"])) {
				return nil, errDescriptor
			}
			if x, exists := entry["formats"]; exists {
				if _, _, ok := oldRange(x); !ok {
					return nil, errDescriptor
				}
			}
			x, mn := entry["min_format"]
			y, mx := entry["max_format"]
			if mn || mx {
				min, a := formatVersion(x, false)
				max, b := formatVersion(y, true)
				if !mn || !mx || !a || !b || lessVersion(max, min) {
					return nil, errDescriptor
				}
			} else if _, ok := entry["formats"]; !ok {
				return nil, errDescriptor
			}
			overlayDirs = append(overlayDirs, stringValue(entry["directory"]))
		}
		constraints["overlays"] = raw(o)
	}
	base := path.Dir(name)
	if base == "." {
		base = ""
	} else {
		base += "/"
	}
	roots := []string{base}
	for _, directory := range overlayDirs {
		roots = append(roots, base+directory+"/")
	}
	dataRoots, assetRoots := []string{}, []string{}
	dataSeen, assetSeen := map[string]bool{}, map[string]bool{}
	for _, entry := range names {
		for _, root := range roots {
			for _, folder := range []string{"data/", "assets/"} {
				structure := root + folder
				if !strings.HasPrefix(entry, structure) {
					continue
				}
				relative := strings.TrimPrefix(entry, structure)
				parts := strings.Split(relative, "/")
				if len(parts) >= 2 && namespace.MatchString(parts[0]) {
					if folder == "data/" && !dataSeen[structure] {
						dataRoots = append(dataRoots, structure)
						dataSeen[structure] = true
					} else if folder == "assets/" && !assetSeen[structure] {
						assetRoots = append(assetRoots, structure)
						assetSeen[structure] = true
					}
				}
			}
		}
	}
	makePack := func(kind, loader string, structures []string) Component {
		c := component(kind, loader, "", "", "")
		c.Constraints = constraints
		c.Metadata = map[string]json.RawMessage{"description": raw(description)}
		c.Structure = structures
		return c
	}
	result := []Component{}
	if len(dataRoots) > 0 {
		result = append(result, makePack("data_pack", "datapack", dataRoots))
	}
	if len(assetRoots) > 0 {
		result = append(result, makePack("resource_pack", "resourcepack", assetRoots))
	}
	if len(result) == 0 {
		if root, _, _ := shaderEvidence(names); root == base+"shaders/" {
			return result, nil
		}
		result = append(result, makePack("java_pack", "unknown", nil))
		s.warn("unknown_pack_role", full, "Package structure does not establish a data or resource pack role.")
	}
	return result, nil
}

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func metadataString(v any) bool {
	s, ok := v.(string)
	return ok && len(s) <= 65536
}

func metadataURL(v any) bool {
	if !metadataString(v) {
		return false
	}
	u, err := url.Parse(stringValue(v))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func bedrockVersion(v any) (string, bool) {
	if text(v) {
		return stringValue(v), true
	}
	a, ok := v.([]any)
	if !ok || len(a) != 3 {
		return "", false
	}
	parts := []string{}
	for _, x := range a {
		n, ok := integer(x)
		if !ok {
			return "", false
		}
		parts = append(parts, strconv.FormatInt(n, 10))
	}
	return strings.Join(parts, "."), true
}

func (s *inspector) parseBedrock(full string, v any) ([]Component, error) {
	m, ok := object(v)
	if !ok {
		return nil, errDescriptor
	}
	format, ok := integer(m["format_version"])
	if !ok {
		return nil, errDescriptor
	}
	if format != 2 {
		return nil, errSchema
	}
	header, ok := object(m["header"])
	if !ok || !uuid.MatchString(stringValue(header["uuid"])) || !text(header["name"]) {
		return nil, errDescriptor
	}
	metadata := map[string]json.RawMessage{}
	if x, present := header["description"]; present {
		if !metadataString(x) {
			return nil, errDescriptor
		}
		metadata["description"] = raw(x)
	}
	if x, present := header["pack_scope"]; present {
		if !oneOf(stringValue(x), "world", "global", "any") {
			return nil, errDescriptor
		}
		metadata["pack_scope"] = raw(x)
	}
	if x, present := m["metadata"]; present {
		info, ok := object(x)
		if !ok {
			return nil, errDescriptor
		}
		if authors, present := info["authors"]; present {
			list, ok := authors.([]any)
			if !ok {
				return nil, errDescriptor
			}
			for _, author := range list {
				if !metadataString(author) {
					return nil, errDescriptor
				}
			}
			metadata["authors"] = raw(authors)
		}
		for _, key := range []string{"license", "product_type"} {
			if value, present := info[key]; present {
				if !metadataString(value) {
					return nil, errDescriptor
				}
				metadata[key] = raw(value)
			}
		}
		if value, present := info["url"]; present {
			if !metadataURL(value) {
				return nil, errDescriptor
			}
			metadata["url"] = raw(value)
		}
	}
	if x, present := m["capabilities"]; present {
		list, ok := x.([]any)
		if !ok {
			return nil, errDescriptor
		}
		for _, capability := range list {
			if !text(capability) {
				return nil, errDescriptor
			}
		}
		metadata["capabilities"] = raw(x)
	}
	version, ok := bedrockVersion(header["version"])
	if !ok {
		return nil, errDescriptor
	}
	modules, ok := m["modules"].([]any)
	if !ok || len(modules) == 0 || len(modules) > MaxComponents {
		return nil, errDescriptor
	}
	behavior, resources, worldTemplate, unknown := false, false, false, false
	seen := map[string]bool{strings.ToLower(stringValue(header["uuid"])): true}
	for _, v := range modules {
		module, ok := object(v)
		if !ok || !uuid.MatchString(stringValue(module["uuid"])) || !text(module["type"]) {
			return nil, errDescriptor
		}
		id := strings.ToLower(stringValue(module["uuid"]))
		if seen[id] {
			return nil, errDescriptor
		}
		seen[id] = true
		if _, ok := bedrockVersion(module["version"]); !ok {
			return nil, errDescriptor
		}
		switch stringValue(module["type"]) {
		case "data", "script":
			behavior = true
		case "resources":
			resources = true
		case "world_template":
			worldTemplate = true
		default:
			unknown = true
		}
	}
	if deps, exists := m["dependencies"]; exists {
		a, ok := deps.([]any)
		if !ok {
			return nil, errDescriptor
		}
		for _, v := range a {
			dep, ok := object(v)
			if !ok {
				return nil, errDescriptor
			}
			_, hasID := dep["uuid"]
			_, hasModule := dep["module_name"]
			if hasID == hasModule {
				return nil, errDescriptor
			}
			if hasID && !uuid.MatchString(stringValue(dep["uuid"])) {
				return nil, errDescriptor
			}
			if hasModule && !text(dep["module_name"]) {
				return nil, errDescriptor
			}
			if _, ok := bedrockVersion(dep["version"]); !ok {
				return nil, errDescriptor
			}
		}
	}
	constraints := map[string]json.RawMessage{"format_version": raw(format), "modules": raw(modules), "version": raw(header["version"])}
	if x, exists := header["min_engine_version"]; exists {
		if _, ok := bedrockVersion(x); !ok {
			return nil, errDescriptor
		}
		constraints["min_engine_version"] = raw(x)
	}
	makePack := func(kind string) Component {
		c := component(kind, "bedrock", stringValue(header["uuid"]), version, stringValue(header["name"]))
		c.GameID = "minecraft-bedrock"
		c.Constraints = constraints
		c.Metadata = make(map[string]json.RawMessage, len(metadata))
		for key, value := range metadata {
			c.Metadata[key] = append(json.RawMessage(nil), value...)
		}
		if deps, exists := m["dependencies"]; exists {
			c.Dependencies = raw(deps)
		} else {
			c.Dependencies = json.RawMessage(`[]`)
		}
		if kind == "world_template" {
			c.Dependencies = raw(map[string]json.RawMessage{"manifest": c.Dependencies})
		}
		return c
	}
	result := []Component{}
	if behavior {
		result = append(result, makePack("behavior_pack"))
	}
	if resources {
		result = append(result, makePack("resource_pack"))
	}
	if worldTemplate {
		result = append(result, makePack("world_template"))
	}
	if len(result) == 0 {
		result = append(result, makePack("bedrock_pack"))
	}
	if behavior && resources {
		s.warn("mixed_bedrock_modules", full, "Both behavior and resource modules are declared.")
	}
	if unknown {
		s.warn("unknown_bedrock_module", full, "One or more modules are outside supported behavior or resource roles.")
	}
	return result, nil
}
