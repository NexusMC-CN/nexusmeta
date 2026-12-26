package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"strings"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
)

func shaderEvidence(names []string) (root, program string, count int) {
	programs := map[string][]string{}
	for _, name := range names {
		var folder string
		if strings.HasPrefix(name, "shaders/") {
			folder = "shaders/"
		} else {
			parts := strings.SplitN(name, "/", 3)
			if len(parts) == 3 && parts[1] == "shaders" {
				folder = parts[0] + "/shaders/"
			}
		}
		if folder == "" || len(name) <= len(folder) {
			continue
		}
		relative := strings.TrimPrefix(name, folder)
		parts := strings.Split(relative, "/")
		auxiliary := false
		for _, part := range parts[:len(parts)-1] {
			if part == "lib" || part == "include" {
				auxiliary = true
				break
			}
		}
		if auxiliary {
			continue
		}
		switch strings.ToLower(path.Ext(name)) {
		case ".vsh", ".fsh", ".gsh", ".tcs", ".tes", ".csh":
			programs[folder] = append(programs[folder], name)
		}
	}
	if sources := programs["shaders/"]; len(sources) > 0 {
		return "shaders/", sources[0], len(sources)
	}
	if len(programs) == 0 {
		return "", "", 0
	}
	if len(programs) != 1 {
		return "", "", -1
	}
	for folder, sources := range programs {
		return folder, sources[0], len(sources)
	}
	return "", "", 0
}

func (s *inspector) inspectShader(ctx context.Context, p *input.Package, prefix string, names []string) error {
	root, program, count := shaderEvidence(names)
	if count < 0 {
		s.warn("ambiguous_shader_roots", prefix, "Multiple wrapped shader roots were found in one package.")
		return nil
	}
	if root == "" {
		return nil
	}
	body, err := s.read(ctx, p, program)
	if err != nil {
		return err
	}
	h := sha256.Sum256(body)
	sha := hex.EncodeToString(h[:])
	d := Descriptor{Path: prefix + program, SHA256: sha, Format: "shader_program"}
	if err := s.consumeReport(d); err != nil {
		return err
	}
	s.report.Descriptors = append(s.report.Descriptors, d)
	properties := false
	for _, name := range names {
		if name == root+"shaders.properties" {
			properties = true
			break
		}
	}
	c := component("shader_pack", "shaderpack", "", "", "")
	c.DescriptorPath = d.Path
	c.DescriptorSHA256 = sha
	c.Structure = []string{prefix + root}
	c.Metadata = map[string]json.RawMessage{"program_count": raw(count), "shaders_properties_present": raw(properties)}
	if properties {
		propertiesPath := root + "shaders.properties"
		body, err := s.read(ctx, p, propertiesPath)
		if err != nil {
			return err
		}
		h := sha256.Sum256(body)
		propertiesDescriptor := Descriptor{Path: prefix + propertiesPath, SHA256: hex.EncodeToString(h[:]), Format: "shader_properties"}
		if err := s.consumeReport(propertiesDescriptor); err != nil {
			return err
		}
		s.report.Descriptors = append(s.report.Descriptors, propertiesDescriptor)
		declarations, unsupported := parseShaderProperties(body)
		for key, value := range declarations {
			c.Metadata[key] = value
		}
		if unsupported {
			s.warn("unsupported_shader_property_syntax", propertiesDescriptor.Path, "Some shader compatibility declarations use property syntax that cannot be read safely.")
		}
	}
	packPath := prefix + strings.TrimSuffix(root, "shaders/") + "pack.mcmeta"
	for _, descriptor := range s.report.Descriptors {
		if descriptor.Path != packPath || descriptor.Format != "java_pack" || len(descriptor.Raw) == 0 {
			continue
		}
		value, err := strictJSON(descriptor.Raw)
		if err != nil {
			continue
		}
		if pack, ok := object(value); ok {
			if details, ok := object(pack["pack"]); ok {
				if description, ok := details["description"]; ok {
					c.Metadata["description"] = raw(description)
				}
			}
		}
		break
	}
	if err := s.consumeReport(c); err != nil {
		return err
	}
	if len(s.report.Components) >= MaxComponents {
		return ErrLimit
	}
	s.report.Components = append(s.report.Components, c)
	return nil
}

// Only literal key=value declarations are extracted. Java Properties escapes,
// alternate separators and continuations need a full parser to read reliably.
func parseShaderProperties(body []byte) (map[string]json.RawMessage, bool) {
	result := map[string]json.RawMessage{}
	versions := map[string]string{}
	blocked := map[string]bool{}
	unsupported := false
	ambiguousKeys := false
	block := func(key string) {
		unsupported = true
		blocked[key] = true
		if strings.HasPrefix(key, "version.") {
			delete(versions, strings.TrimPrefix(key, "version."))
		} else {
			delete(result, strings.ReplaceAll(key, ".", "_"))
		}
	}
	continuation := false
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		continued := (len(line)-len(strings.TrimRight(line, "\\")))%2 == 1
		separator := strings.IndexAny(line, "=: \t")
		if separator < 0 {
			separator = len(line)
		}
		if continued || strings.ContainsRune(line[:separator], '\\') {
			ambiguousKeys = true
		}
		if continuation {
			if key := shaderPropertyKey(line); key != "" {
				block(key)
			}
			continuation = continued
			continue
		}
		continuation = continued
		key := shaderPropertyKey(line)
		if key == "" {
			continue
		}
		equals := strings.IndexByte(line, '=')
		if equals < 0 || continued || strings.ContainsRune(line, '\\') {
			block(key)
			continue
		}
		name := strings.TrimSpace(line[:equals])
		if name != key {
			block(key)
			continue
		}
		if blocked[key] {
			continue
		}
		value := strings.TrimSpace(line[equals+1:])
		if key == "iris.features.required" || key == "iris.features.optional" {
			result[strings.ReplaceAll(key, ".", "_")] = raw(strings.Fields(value))
			continue
		}
		version := strings.TrimPrefix(key, "version.")
		if version == "" || value == "" || strings.ContainsAny(version+value, " \t:=") {
			block(key)
			continue
		}
		versions[version] = value
	}
	if ambiguousKeys {
		return map[string]json.RawMessage{}, true
	}
	if len(versions) > 0 {
		result["optifine_minimum_versions"] = raw(versions)
	}
	return result, unsupported
}

func shaderPropertyKey(line string) string {
	for _, key := range []string{"iris.features.required", "iris.features.optional"} {
		if strings.HasPrefix(line, key) && (len(line) == len(key) || strings.ContainsRune(" \t:=\\", rune(line[len(key)]))) {
			return key
		}
	}
	if strings.HasPrefix(line, "version.") {
		for i, c := range line {
			if i > len("version.") && (c == '=' || c == ':' || c == ' ' || c == '\t' || c == '\\') {
				return line[:i]
			}
		}
		return line
	}
	return ""
}
