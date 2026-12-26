// Package resource reads declarative metadata without executing package contents.
package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
)

const (
	MaxDescriptors    = 64
	MaxMetadataBytes  = 16 << 20
	MaxComponents     = 256
	MaxNestedPackages = 8
	MaxNestedBytes    = 64 << 20
	MaxDiagnostics    = 256
	MaxReportBytes    = 4 << 20
)

var ErrLimit = errors.New("resource_limit_exceeded")
var errDescriptor = errors.New("invalid_descriptor")
var errSchema = errors.New("unsupported_schema")

type Report struct {
	SchemaVersion int          `json:"schema_version"`
	DocumentType  string       `json:"document_type"`
	InputSHA256   string       `json:"input_sha256"`
	InputSize     int64        `json:"input_size"`
	Status        string       `json:"status"`
	Components    []Component  `json:"components"`
	Descriptors   []Descriptor `json:"descriptors"`
	Diagnostics   []Diagnostic `json:"diagnostics"`
}

type Component struct {
	GameID           string                     `json:"game_id"`
	Kind             string                     `json:"kind"`
	Loader           string                     `json:"loader"`
	ID               string                     `json:"id,omitempty"`
	Version          string                     `json:"version,omitempty"`
	DisplayName      string                     `json:"display_name,omitempty"`
	Environment      string                     `json:"environment,omitempty"`
	Scope            string                     `json:"scope"`
	DescriptorPath   string                     `json:"descriptor_path"`
	DescriptorSHA256 string                     `json:"descriptor_sha256"`
	Constraints      map[string]json.RawMessage `json:"constraints"`
	Metadata         map[string]json.RawMessage `json:"metadata,omitempty"`
	Dependencies     json.RawMessage            `json:"dependencies"`
	Structure        []string                   `json:"structure,omitempty"`
}

type Descriptor struct {
	Path   string          `json:"path"`
	SHA256 string          `json:"sha256"`
	Format string          `json:"format"`
	Raw    json.RawMessage `json:"raw,omitempty"`
}

type Diagnostic struct {
	Code           string `json:"code"`
	Severity       string `json:"severity"`
	DescriptorPath string `json:"descriptor_path,omitempty"`
	Message        string `json:"message"`
}

func Inspect(ctx context.Context, filename string) (Report, error) {
	p, err := input.Open(ctx, filename)
	if err != nil {
		return Report{}, err
	}
	defer p.Close()
	return InspectPackage(ctx, p)
}

func InspectPackage(ctx context.Context, p *input.Package) (Report, error) {
	if p == nil {
		return Report{}, input.ErrInput
	}
	s := inspector{report: Report{SchemaVersion: 1, DocumentType: "resource_report", InputSHA256: p.SHA256, InputSize: p.Size, Components: []Component{}, Descriptors: []Descriptor{}, Diagnostics: []Diagnostic{}}}
	if err := s.inspect(ctx, p, "", false); err != nil {
		return Report{}, err
	}
	s.report.Status = "complete"
	if len(s.report.Components) == 0 {
		s.report.Status = "unrecognized"
	}
	for _, d := range s.report.Diagnostics {
		if len(s.report.Components) > 0 {
			s.report.Status = "partial"
		} else if d.Severity == "error" {
			s.report.Status = "invalid"
		}
	}
	if s.report.Status == "unrecognized" {
		s.warn("unrecognized_package", "", "No supported resource descriptor was found.")
	}
	encoded, err := json.Marshal(s.report)
	if err != nil {
		return Report{}, err
	}
	if len(encoded) > MaxReportBytes {
		return Report{}, ErrLimit
	}
	return s.report, nil
}

type inspector struct {
	report        Report
	metadataBytes int
	metadataCount int
	nestedCount   int
	nestedBytes   int
	reportBytes   int
}

func (s *inspector) consumeReport(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.reportBytes += len(b)
	if s.reportBytes > MaxReportBytes {
		return ErrLimit
	}
	return nil
}

func (s *inspector) warn(code, name, message string) {
	s.diagnostic(Diagnostic{code, "warning", name, message})
}

func (s *inspector) diagnostic(d Diagnostic) {
	if len(s.report.Diagnostics) >= MaxDiagnostics {
		return
	}
	if len(s.report.Diagnostics) == MaxDiagnostics-1 {
		d = Diagnostic{"diagnostic_limit_reached", "warning", "", "Additional diagnostics were omitted after reaching the report limit."}
	}
	s.report.Diagnostics = append(s.report.Diagnostics, d)
}

func (s *inspector) read(ctx context.Context, p *input.Package, name string) ([]byte, error) {
	s.metadataCount++
	if s.metadataCount > MaxDescriptors {
		return nil, ErrLimit
	}
	b, e := p.Read(ctx, name)
	if e != nil {
		return nil, e
	}
	s.metadataBytes += len(b)
	if s.metadataBytes > MaxMetadataBytes {
		return nil, ErrLimit
	}
	return b, nil
}

func (s *inspector) inspect(ctx context.Context, p *input.Package, prefix string, nested bool) error {
	names := p.Names()
	firstComponent := len(s.report.Components)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		format := descriptorFormat(name)
		if p.IsSingleFile() && (name == "mods.toml" || name == "neoforge.mods.toml") {
			format = "forge_toml"
		}
		// A Bedrock addon may contain unpacked sibling packs. Overlay pack.mcmeta
		// files and arbitrary nested Java descriptors are deliberately not roots.
		if format == "" && path.Base(name) == "manifest.json" && strings.Count(name, "/") == 1 {
			format = "bedrock"
		}
		if name == "plugin.yml" && p.IsPHAR() {
			format = "pmmp"
		}
		if name == "plugin.yml" && !p.IsPHAR() {
			// Prefer explicit descriptors over this shared legacy filename.
			if hasName(names, "nukkit.yml") || hasName(names, "bungee.yml") {
				continue
			}
		}
		if format == "" {
			continue
		}
		body, err := s.read(ctx, p, name)
		if err != nil {
			return err
		}
		h := sha256.Sum256(body)
		hash := hex.EncodeToString(h[:])
		full := prefix + name
		d := Descriptor{Path: full, SHA256: hash, Format: format}
		value, raw, err := decode(format, body)
		if err == nil {
			d.Raw = raw
			if format == "levilamina" && hasName(names, "tooth.json") {
				if d, conflict := leviManifestConflict(true, true); conflict {
					d.DescriptorPath = prefix + d.DescriptorPath
					s.diagnostic(d)
				}
				s.diagnostic(Diagnostic{"unsupported_schema", "error", prefix + "tooth.json", "Legacy LeviLamina tooth.json is not supported by this parser."})
				continue
			}
			if format == "bukkit" && name == "plugin.yml" {
				if m, ok := object(value); ok {
					if _, ambiguous := m["api"]; ambiguous {
						s.warn("ambiguous_plugin_family", full, "plugin.yml declares api and may be a Nukkit plugin; Bukkit identity cannot be established from this descriptor alone.")
						err = errSchema
					} else if hasAnyKey(m, "depends", "softDepends") {
						format, d.Format = "java_plugin_ambiguous", "java_plugin_ambiguous"
					} else if !hasAnyKey(m, "api-version", "folia-supported", "depend", "softdepend", "loadbefore", "provides") {
						format, d.Format = "java_plugin_ambiguous", "java_plugin_ambiguous"
					}
				}
			}
			if format == "bedrock" && name == "manifest.json" {
				if m, ok := object(value); ok {
					if _, bedrock := m["format_version"]; !bedrock {
						if kind, e := leviManifestKind(value); e != nil {
							err = e
						} else if kind != "" {
							format, d.Format = "levilamina", "levilamina"
							if hasName(names, "tooth.json") {
								if d, conflict := leviManifestConflict(true, true); conflict {
									d.DescriptorPath = prefix + d.DescriptorPath
									s.diagnostic(d)
								}
								// Legacy tooth wins, but its schema is outside the supported set.
								s.diagnostic(Diagnostic{"unsupported_schema", "error", prefix + "tooth.json", "Legacy LeviLamina tooth.json is not supported by this parser."})
								continue
							}
						}
					}
				}
			}
		}
		var components []Component
		if err == nil {
			components, err = s.parse(ctx, p, name, full, format, value, names)
		}
		if err == nil && format == "java_plugin_ambiguous" {
			s.warn("ambiguous_plugin_family", full, "plugin.yml may describe a Bukkit-family or BungeeCord-family Java plugin; the target API cannot be established.")
		}
		s.report.Descriptors = append(s.report.Descriptors, d)
		if e := s.consumeReport(d); e != nil {
			return e
		}
		if err == nil && format == "bedrock" {
			if e := s.localizeBedrock(ctx, p, name, full, names, components); e != nil {
				return e
			}
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrLimit) || errors.Is(err, input.ErrInput) {
				return err
			}
			code := "invalid_descriptor"
			message := "The descriptor is malformed or has unsupported field types."
			if errors.Is(err, errSchema) {
				code = "unsupported_schema"
				message = "The descriptor schema is not supported."
			}
			s.diagnostic(Diagnostic{code, "error", full, message})
			continue
		}
		for i := range components {
			components[i].DescriptorPath = full
			components[i].DescriptorSHA256 = hash
			for j := range components[i].Structure {
				components[i].Structure[j] = prefix + components[i].Structure[j]
			}
			if e := s.consumeReport(components[i]); e != nil {
				return e
			}
		}
		if len(s.report.Components)+len(components) > MaxComponents {
			return ErrLimit
		}
		s.report.Components = append(s.report.Components, components...)
	}
	if err := s.inspectShader(ctx, p, prefix, names); err != nil {
		return err
	}
	if err := s.inspectEndstoneWheel(ctx, p, prefix, names); err != nil {
		return err
	}
	if err := s.inspectWorld(ctx, p, prefix, names, firstComponent); err != nil {
		return err
	}
	containsMod := false
	for _, c := range s.report.Components[firstComponent:] {
		if c.Kind == "mod" {
			containsMod = true
		}
	}
	if containsMod {
		for i := firstComponent; i < len(s.report.Components); i++ {
			c := &s.report.Components[i]
			if c.GameID == "minecraft-java" && oneOf(c.Kind, "data_pack", "resource_pack", "java_pack", "shader_pack") {
				c.Scope = "embedded"
				s.warn("embedded_mod_content", c.DescriptorPath, "Pack content accompanies a mod descriptor and is not an independent installable pack.")
			}
		}
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		ext := strings.ToLower(path.Ext(name))
		if ext != ".mcpack" && ext != ".mcaddon" && ext != ".mcworld" && ext != ".mctemplate" {
			continue
		}
		if nested {
			s.warn("nested_container_not_expanded", prefix+name, "Only one nested package level is supported.")
			continue
		}
		s.nestedCount++
		if s.nestedCount > MaxNestedPackages {
			return ErrLimit
		}
		b, err := p.ReadArchive(ctx, name)
		if err != nil {
			return err
		}
		s.nestedBytes += len(b)
		if s.nestedBytes > MaxNestedBytes {
			return ErrLimit
		}
		child, err := input.OpenBytes(ctx, b)
		if err != nil {
			return err
		}
		err = s.inspect(ctx, child, prefix+name+"!/", true)
		closeErr := child.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func descriptorFormat(name string) string {
	switch name {
	case "fabric.mod.json":
		return "fabric"
	case "quilt.mod.json":
		return "quilt"
	case "META-INF/mods.toml", "META-INF/neoforge.mods.toml":
		return "forge_toml"
	case "mcmod.info":
		return "forge_legacy"
	case "plugin.yml":
		return "bukkit"
	case "paper-plugin.yml":
		return "paper"
	case "velocity-plugin.json":
		return "velocity"
	case "bungee.yml":
		return "bungee"
	case "nukkit.yml":
		return "nukkit"
	case "pack.mcmeta":
		return "java_pack"
	case "manifest.json":
		return "bedrock"
	}
	return ""
}

func (s *inspector) parse(ctx context.Context, p *input.Package, name, full, format string, value any, names []string) ([]Component, error) {
	switch format {
	case "fabric":
		return parseFabric(value)
	case "quilt":
		return parseQuilt(value)
	case "forge_toml":
		return s.parseForge(ctx, p, name, full, value)
	case "forge_legacy":
		return s.parseLegacyForge(full, value)
	case "bukkit", "paper":
		return parsePlugin(format, value)
	case "velocity":
		return parseVelocityPlugin(value)
	case "bungee":
		return parseBungeePlugin(value)
	case "java_plugin_ambiguous":
		parts, err := parseBungeePlugin(value)
		if err != nil {
			return nil, err
		}
		for i := range parts {
			parts[i].Loader = "unknown"
			parts[i].Constraints["candidate_loaders"] = raw([]string{"bukkit", "bungeecord"})
		}
		return parts, nil
	case "nukkit", "pmmp":
		return parseBedrockServerPlugin(format, value)
	case "levilamina":
		return parseLeviLamina(value)
	case "java_pack":
		return s.parseJavaPack(name, full, value, names)
	case "bedrock":
		return s.parseBedrock(full, value)
	}
	return nil, errDescriptor
}

func hasName(names []string, target string) bool {
	for _, name := range names {
		if name == target {
			return true
		}
	}
	return false
}

func hasAnyKey(m map[string]any, keys ...string) bool {
	for _, key := range keys {
		if _, exists := m[key]; exists {
			return true
		}
	}
	return false
}

func component(kind, loader, id, version, name string) Component {
	return Component{GameID: "minecraft-java", Kind: kind, Loader: loader, ID: id, Version: version, DisplayName: name, Scope: "package", Constraints: map[string]json.RawMessage{}, Dependencies: json.RawMessage(`{}`)}
}
func raw(v any) json.RawMessage           { b, _ := json.Marshal(v); return b }
func object(v any) (map[string]any, bool) { m, ok := v.(map[string]any); return m, ok }
func stringValue(v any) string            { s, _ := v.(string); return s }
func scalarString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	}
	return ""
}
func text(v any) bool                               { s, ok := v.(string); return ok && s != "" && len(s) <= 65536 }
func stringField(m map[string]any, key string) bool { v, ok := m[key]; return !ok || text(v) }
func subset(m map[string]any, keys ...string) map[string]any {
	r := map[string]any{}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			r[k] = v
		}
	}
	return r
}
