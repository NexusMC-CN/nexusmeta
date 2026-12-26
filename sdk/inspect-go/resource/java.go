package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"strings"
)

var modID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{1,63}$`)
var forgeID = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

func parseFabric(v any) ([]Component, error) {
	m, ok := object(v)
	if !ok {
		return nil, errDescriptor
	}
	schema := 0
	if value, exists := m["schemaVersion"]; exists {
		n, ok := integer(value)
		if !ok {
			return nil, errDescriptor
		}
		schema = int(n)
	}
	if schema != 0 && schema != 1 {
		return nil, errSchema
	}
	id, version := stringValue(m["id"]), stringValue(m["version"])
	if !modID.MatchString(id) || !text(m["version"]) || !stringField(m, "name") {
		return nil, errDescriptor
	}
	name := stringValue(m["name"])
	if name == "" {
		name = id
	}
	c := component("mod", "fabric", id, version, name)
	key := "environment"
	if schema == 0 {
		key = "side"
	}
	env := "*"
	if x, exists := m[key]; exists {
		if !text(x) {
			return nil, errDescriptor
		}
		env = stringValue(x)
	}
	if schema == 0 && env == "universal" {
		env = "*"
	}
	if env != "*" && env != "client" && env != "server" {
		return nil, errDescriptor
	}
	c.Environment = env
	keys := []string{"depends", "recommends", "suggests", "breaks", "conflicts"}
	if schema == 0 {
		keys = []string{"requires", "recommends", "conflicts"}
	}
	deps := subset(m, keys...)
	for _, value := range deps {
		d, ok := object(value)
		if !ok {
			return nil, errDescriptor
		}
		for _, constraint := range d {
			if !versionStrings(constraint) {
				return nil, errDescriptor
			}
		}
	}
	c.Dependencies = raw(deps)
	if key == "side" {
		c.Constraints["schema_version"] = raw(0)
	} else {
		c.Constraints["schema_version"] = raw(1)
	}
	requiredKeys := []string{"depends"}
	if schema == 0 {
		requiredKeys = []string{"requires"}
	}
	for _, depKey := range requiredKeys {
		if d, ok := object(m[depKey]); ok {
			for _, k := range []string{"minecraft", "java", "fabricloader"} {
				if x, yes := d[k]; yes {
					c.Constraints[snakeConstraint(k)] = raw(x)
				}
			}
		}
	}
	return []Component{c}, nil
}

func snakeConstraint(key string) string {
	switch key {
	case "minecraft":
		return "game_version"
	case "java":
		return "java_version"
	default:
		return "loader_version"
	}
}
func versionStrings(v any) bool {
	if text(v) {
		return true
	}
	a, ok := v.([]any)
	if !ok || len(a) == 0 {
		return false
	}
	for _, x := range a {
		if !text(x) {
			return false
		}
	}
	return true
}

func parseQuilt(v any) ([]Component, error) {
	m, ok := object(v)
	if !ok {
		return nil, errDescriptor
	}
	schema, ok := integer(m["schema_version"])
	if !ok {
		return nil, errDescriptor
	}
	if schema != 1 {
		return nil, errSchema
	}
	q, ok := object(m["quilt_loader"])
	if !ok || !text(q["group"]) || !modID.MatchString(stringValue(q["id"])) || !text(q["version"]) {
		return nil, errDescriptor
	}
	name := stringValue(q["id"])
	if meta, exists := q["metadata"]; exists {
		md, ok := object(meta)
		if !ok || !stringField(md, "name") {
			return nil, errDescriptor
		}
		if text(md["name"]) {
			name = stringValue(md["name"])
		}
	}
	c := component("mod", "quilt", stringValue(q["id"]), stringValue(q["version"]), name)
	c.Environment = "*"
	if minecraft, exists := m["minecraft"]; exists {
		mc, ok := object(minecraft)
		if !ok {
			return nil, errDescriptor
		}
		if x, exists := mc["environment"]; exists {
			c.Environment = stringValue(x)
			if c.Environment != "*" && c.Environment != "client" && c.Environment != "dedicated_server" {
				return nil, errDescriptor
			}
		}
	}
	deps := subset(q, "depends", "breaks")
	for _, v := range deps {
		a, ok := v.([]any)
		if !ok {
			return nil, errDescriptor
		}
		for _, d := range a {
			if !quiltDependency(d, 0) {
				return nil, errDescriptor
			}
		}
	}
	c.Dependencies = raw(deps)
	c.Constraints["schema_version"] = raw(1)
	// The entire expression remains intact. In particular no optional/unless/
	// nested OR clause is converted into an unconditional game requirement.
	return []Component{c}, nil
}

func quiltDependency(v any, depth int) bool {
	if depth > 16 {
		return false
	}
	if text(v) {
		return true
	}
	if a, ok := v.([]any); ok {
		if len(a) == 0 {
			return false
		}
		for _, x := range a {
			if !quiltDependency(x, depth+1) {
				return false
			}
		}
		return true
	}
	m, ok := object(v)
	if !ok || !text(m["id"]) {
		return false
	}
	if x, ok := m["versions"]; ok && !quiltVersions(x, depth+1) {
		return false
	}
	if x, ok := m["optional"]; ok {
		if _, ok := x.(bool); !ok {
			return false
		}
	}
	if x, ok := m["unless"]; ok && !quiltDependency(x, depth+1) {
		return false
	}
	return stringField(m, "reason") && stringField(m, "environment")
}

func quiltVersions(v any, depth int) bool {
	if depth > 16 {
		return false
	}
	if text(v) {
		return true
	}
	if a, ok := v.([]any); ok {
		if len(a) == 0 {
			return false
		}
		for _, x := range a {
			if !text(x) {
				return false
			}
		}
		return true
	}
	m, ok := object(v)
	if !ok || len(m) != 1 {
		return false
	}
	for k, x := range m {
		if k != "any" && k != "all" {
			return false
		}
		a, ok := x.([]any)
		if !ok || len(a) == 0 {
			return false
		}
		for _, v := range a {
			if !quiltVersions(v, depth+1) {
				return false
			}
		}
	}
	return true
}

func (s *inspector) parseForge(ctx context.Context, p interface {
	Read(context.Context, string) ([]byte, error)
}, name, full string, v any) ([]Component, error) {
	m, ok := object(v)
	if !ok {
		return nil, errDescriptor
	}
	mods, ok := m["mods"].([]any)
	if !ok || len(mods) == 0 || len(mods) > MaxComponents {
		return nil, errDescriptor
	}
	deps := map[string]any{}
	if d, exists := m["dependencies"]; exists {
		var ok bool
		deps, ok = object(d)
		if !ok {
			return nil, errDescriptor
		}
	}
	seen := map[string]bool{}
	neo, forge := false, false
	for _, v := range mods {
		mod, ok := object(v)
		if !ok {
			return nil, errDescriptor
		}
		id := stringValue(mod["modId"])
		if !forgeID.MatchString(id) || seen[id] {
			return nil, errDescriptor
		}
		seen[id] = true
	}
	for owner, dep := range deps {
		if !seen[owner] {
			return nil, errDescriptor
		}
		a, ok := dep.([]any)
		if !ok {
			return nil, errDescriptor
		}
		for _, d := range a {
			item, ok := object(d)
			if !ok || !text(item["modId"]) {
				return nil, errDescriptor
			}
			if x, exists := item["mandatory"]; exists {
				if _, ok := x.(bool); !ok {
					return nil, errDescriptor
				}
			}
			if x, exists := item["type"]; exists {
				if !oneOf(stringValue(x), "required", "optional", "incompatible", "discouraged") {
					return nil, errDescriptor
				}
			}
			if x, exists := item["ordering"]; exists {
				if !oneOf(stringValue(x), "NONE", "BEFORE", "AFTER") {
					return nil, errDescriptor
				}
			}
			if x, exists := item["side"]; exists {
				if !oneOf(stringValue(x), "BOTH", "CLIENT", "SERVER") {
					return nil, errDescriptor
				}
			}
			if _, exists := item["versionRange"]; exists {
				if _, ok := item["versionRange"].(string); !ok {
					return nil, errDescriptor
				}
			}
			// Optional, incompatible, and discouraged declarations establish no
			// positive loader identity. The shared historical filename also does
			// not tell us which generation's omitted defaults should apply.
			if requiredLoaderDependency(item) {
				if stringValue(item["modId"]) == "neoforge" {
					neo = true
				}
				if stringValue(item["modId"]) == "forge" {
					forge = true
				}
			}
		}
	}
	loader := "forge_or_neoforge"
	if name == "META-INF/neoforge.mods.toml" || name == "neoforge.mods.toml" || neo && !forge {
		loader = "neoforge"
	} else if forge && !neo {
		loader = "forge"
	}
	if loader == "forge_or_neoforge" {
		s.warn("ambiguous_forge_loader", full, "The descriptor does not establish one Forge-family loader.")
	}
	globalConstraints := map[string]json.RawMessage{}
	for _, key := range []string{"modLoader", "loaderVersion"} {
		if x, exists := m[key]; exists {
			str, ok := x.(string)
			if !ok || len(str) > 65536 {
				return nil, errDescriptor
			}
			target := "language_loader"
			if key == "loaderVersion" {
				target = "language_loader_version"
			}
			globalConstraints[target] = raw(x)
		}
	}
	jarVersion := ""
	jarSHA := ""
	jarRead := false
	result := []Component{}
	for _, v := range mods {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		mod, _ := object(v)
		id := stringValue(mod["modId"])
		version := "1"
		if x, exists := mod["version"]; exists {
			if !text(x) {
				return nil, errDescriptor
			}
			version = stringValue(x)
		}
		display := id
		if x, exists := mod["displayName"]; exists {
			if !text(x) {
				return nil, errDescriptor
			}
			display = stringValue(x)
		}
		c := component("mod", loader, id, version, display)
		for key, x := range globalConstraints {
			c.Constraints[key] = x
		}
		if x, exists := m["clientSideOnly"]; exists {
			b, ok := x.(bool)
			if !ok {
				return nil, errDescriptor
			}
			if b {
				c.Environment = "client"
			}
		}
		if x, exists := mod["features"]; exists {
			c.Constraints["features"] = raw(x)
		}
		if x, exists := deps[id]; exists {
			c.Dependencies = raw(x)
		} else {
			c.Dependencies = json.RawMessage(`[]`)
		}
		if version == "${file.jarVersion}" {
			if !jarRead {
				jarRead = true
				s.metadataCount++
				if s.metadataCount > MaxDescriptors {
					return nil, ErrLimit
				}
				b, err := p.Read(ctx, "META-INF/MANIFEST.MF")
				if err == nil {
					s.metadataBytes += len(b)
					if s.metadataBytes > MaxMetadataBytes {
						return nil, ErrLimit
					}
					h := sha256.Sum256(b)
					jarSHA = hex.EncodeToString(h[:])
					jarVersion = manifestVersion(b)
				} else if !errors.Is(err, fs.ErrNotExist) {
					return nil, err
				}
			}
			if jarVersion != "" {
				c.Version = jarVersion
				c.Constraints["version_substitution"] = raw(map[string]any{"descriptor_path": strings.TrimSuffix(full, name) + "META-INF/MANIFEST.MF", "sha256": jarSHA, "property": "Implementation-Version"})
			}
		}
		if strings.Contains(c.Version, "${") {
			s.warn("unresolved_placeholder", full, "A declared version placeholder cannot be resolved without build-time context.")
		}
		result = append(result, c)
	}
	return result, nil
}

func requiredLoaderDependency(item map[string]any) bool {
	if kind, exists := item["type"]; exists {
		if stringValue(kind) != "required" {
			return false
		}
		if mandatory, exists := item["mandatory"]; exists {
			return mandatory == true
		}
		return true
	}
	return item["mandatory"] == true
}

func manifestVersion(b []byte) string {
	// Only the main manifest section applies; continuation lines follow the JAR
	// manifest convention. Duplicate attributes are ambiguous and stay unresolved.
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	joined := []string{}
	for _, line := range lines {
		if line == "" {
			break
		}
		if strings.HasPrefix(line, " ") {
			if len(joined) == 0 {
				return ""
			}
			joined[len(joined)-1] += line[1:]
		} else {
			joined = append(joined, line)
		}
	}
	version := ""
	seen := false
	for _, line := range joined {
		key, value, ok := strings.Cut(line, ": ")
		if ok && strings.EqualFold(key, "Implementation-Version") {
			if seen {
				return ""
			}
			seen = true
			version = value
		}
	}
	return version
}

func (s *inspector) parseLegacyForge(full string, v any) ([]Component, error) {
	mods, ok := v.([]any)
	if !ok {
		if m, yes := object(v); yes {
			mods, ok = m["modList"].([]any)
		}
	}
	if !ok || len(mods) == 0 || len(mods) > MaxComponents {
		return nil, errDescriptor
	}
	result := []Component{}
	seen := map[string]bool{}
	for _, v := range mods {
		m, ok := object(v)
		if !ok || !text(m["modid"]) || !text(m["name"]) {
			return nil, errDescriptor
		}
		if x, exists := m["version"]; exists {
			if _, ok := x.(string); !ok {
				return nil, errDescriptor
			}
		}
		id := stringValue(m["modid"])
		if seen[id] {
			return nil, errDescriptor
		}
		seen[id] = true
		c := component("mod", "forge", id, stringValue(m["version"]), stringValue(m["name"]))
		c.Dependencies = raw(subset(m, "requiredMods", "dependencies", "dependants", "useDependencyInformation"))
		if x, exists := m["mcversion"]; exists {
			if _, ok := x.(string); !ok {
				return nil, errDescriptor
			}
			c.Constraints["declared_game_version"] = raw(x)
		}
		result = append(result, c)
	}
	s.warn("legacy_annotation_not_inspected", full, "Legacy Forge annotations may override this informational descriptor.")
	return result, nil
}

func parsePlugin(loader string, v any) ([]Component, error) {
	m, ok := object(v)
	if !ok || !text(m["name"]) || scalarString(m["version"]) == "" || !text(m["main"]) {
		return nil, errDescriptor
	}
	id := stringValue(m["name"])
	c := component("plugin", loader, id, scalarString(m["version"]), id)
	c.Environment = "server"
	if declared, exists := m["folia-supported"]; exists {
		flag, ok := declared.(bool)
		if !ok {
			return nil, errDescriptor
		}
		c.Constraints["folia_supported_declared"] = raw(flag)
	}
	if x, exists := m["api-version"]; exists {
		if scalarString(x) == "" {
			return nil, errDescriptor
		}
		c.Constraints["api_version"] = raw(scalarString(x))
	}
	if x, exists := m["load"]; exists {
		if !oneOf(stringValue(x), "STARTUP", "POSTWORLD") {
			return nil, errDescriptor
		}
		c.Constraints["load_phase"] = raw(x)
	}
	if loader == "bukkit" {
		deps := subset(m, "depend", "softdepend", "loadbefore", "provides")
		for _, v := range deps {
			a, ok := v.([]any)
			if !ok {
				return nil, errDescriptor
			}
			for _, x := range a {
				if !text(x) {
					return nil, errDescriptor
				}
			}
		}
		c.Dependencies = raw(deps)
	} else {
		if d, exists := m["dependencies"]; exists {
			deps, ok := object(d)
			if !ok {
				return nil, errDescriptor
			}
			for phase, v := range deps {
				if phase != "bootstrap" && phase != "server" {
					return nil, errDescriptor
				}
				items, ok := object(v)
				if !ok {
					return nil, errDescriptor
				}
				for name, v := range items {
					item, ok := object(v)
					if name == "" || !ok {
						return nil, errDescriptor
					}
					for _, k := range []string{"required", "join-classpath"} {
						if x, exists := item[k]; exists {
							if _, ok := x.(bool); !ok {
								return nil, errDescriptor
							}
						}
					}
					if x, exists := item["load"]; exists && !oneOf(stringValue(x), "BEFORE", "AFTER", "OMIT") {
						return nil, errDescriptor
					}
				}
			}
			c.Dependencies = raw(deps)
		}
	}
	return []Component{c}, nil
}

func oneOf(v string, values ...string) bool {
	for _, x := range values {
		if v == x {
			return true
		}
	}
	return false
}
