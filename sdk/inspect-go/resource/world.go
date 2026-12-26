package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
)

func worldLevelPath(names []string) (string, string) {
	for _, name := range names {
		if name == "level.dat" {
			return name, ""
		}
	}
	var found string
	for _, name := range names {
		if !strings.HasSuffix(name, "/level.dat") || strings.Count(name, "/") != 1 {
			continue
		}
		if found != "" {
			return "", ""
		}
		found = name
	}
	if found == "" {
		return "", ""
	}
	return found, strings.TrimSuffix(found, "level.dat")
}

func (s *inspector) inspectWorld(ctx context.Context, p *input.Package, prefix string, names []string, firstComponent int) error {
	levelPath, root := worldLevelPath(names)
	if levelPath == "" {
		return nil
	}
	body, err := s.read(ctx, p, levelPath)
	if err != nil {
		return err
	}
	h := sha256.Sum256(body)
	sha := hex.EncodeToString(h[:])
	d := Descriptor{Path: prefix + levelPath, SHA256: sha, Format: "world_level_dat"}
	edition, metadata, err := parseWorldLevel(ctx, body)
	if err == nil {
		d.Format = "java_level_dat"
		if edition == "minecraft-bedrock" {
			d.Format = "bedrock_level_dat"
		}
		d.Raw = raw(metadata)
	}
	if e := s.consumeReport(d); e != nil {
		return e
	}
	s.report.Descriptors = append(s.report.Descriptors, d)
	if err != nil {
		if errors.Is(err, ErrLimit) || errors.Is(err, input.ErrInput) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		s.diagnostic(Diagnostic{"invalid_descriptor", "error", d.Path, "The world level.dat is malformed or unsupported."})
		return nil
	}
	if edition == "minecraft-bedrock" {
		if err := s.readWorldName(ctx, p, prefix, root, names, metadata); err != nil {
			return err
		}
	}
	refs := map[string]json.RawMessage{}
	if edition == "minecraft-bedrock" {
		refs, err = s.readWorldPackRefs(ctx, p, prefix, root, names)
		if err != nil {
			return err
		}
	}
	name := ""
	_ = json.Unmarshal(metadata["level_name"], &name)
	for i := firstComponent; i < len(s.report.Components); i++ {
		c := &s.report.Components[i]
		if c.Kind != "world_template" || c.GameID != edition || c.DescriptorPath != prefix+root+"manifest.json" {
			continue
		}
		if c.Metadata == nil {
			c.Metadata = map[string]json.RawMessage{}
		}
		for key, value := range metadata {
			c.Metadata[key] = value
		}
		dependencies := map[string]json.RawMessage{}
		if err := json.Unmarshal(c.Dependencies, &dependencies); err != nil {
			return err
		}
		for key, value := range refs {
			dependencies[key] = value
		}
		c.Dependencies = raw(dependencies)
		return s.consumeReport(map[string]any{"metadata": metadata, "dependencies": dependencies})
	}
	c := component("world", "minecraft", "", "", name)
	c.GameID = edition
	if edition == "minecraft-bedrock" {
		c.Loader = "bedrock"
	}
	c.DescriptorPath = d.Path
	c.DescriptorSHA256 = d.SHA256
	c.Metadata = metadata
	if edition == "minecraft-bedrock" {
		c.Dependencies = raw(refs)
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

func (s *inspector) readWorldPackRefs(ctx context.Context, p *input.Package, prefix, root string, names []string) (map[string]json.RawMessage, error) {
	refs := map[string]json.RawMessage{}
	for _, item := range []struct{ file, key string }{
		{"world_behavior_packs.json", "behavior_packs"},
		{"world_resource_packs.json", "resource_packs"},
	} {
		name := root + item.file
		found := false
		for _, candidate := range names {
			if candidate == name {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		body, err := s.read(ctx, p, name)
		if err != nil {
			return nil, err
		}
		h := sha256.Sum256(body)
		d := Descriptor{Path: prefix + name, SHA256: hex.EncodeToString(h[:]), Format: "bedrock_world_pack_refs"}
		value, err := strictJSON(body)
		if err == nil {
			entries, ok := value.([]any)
			if !ok || len(entries) > MaxComponents {
				err = errDescriptor
			} else {
				for _, value := range entries {
					entry, ok := object(value)
					if !ok || !uuid.MatchString(stringValue(entry["pack_id"])) {
						err = errDescriptor
						break
					}
					if _, ok := entry["version"].([]any); !ok {
						err = errDescriptor
						break
					}
					if _, ok := bedrockVersion(entry["version"]); !ok {
						err = errDescriptor
						break
					}
				}
			}
		}
		if err == nil {
			d.Raw = json.RawMessage(body)
			refs[item.key] = d.Raw
		} else {
			s.diagnostic(Diagnostic{"invalid_world_pack_reference", "error", d.Path, "The world pack reference list is malformed."})
		}
		if err := s.consumeReport(d); err != nil {
			return nil, err
		}
		s.report.Descriptors = append(s.report.Descriptors, d)
	}
	return refs, nil
}

func (s *inspector) readWorldName(ctx context.Context, p *input.Package, prefix, root string, names []string, metadata map[string]json.RawMessage) error {
	namePath := root + "levelname.txt"
	found := false
	for _, name := range names {
		if name == namePath {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	body, err := s.read(ctx, p, namePath)
	if err != nil {
		return err
	}
	if !utf8.Valid(body) || len(body) > maxWorldFieldBytes {
		s.diagnostic(Diagnostic{"invalid_world_name", "error", prefix + namePath, "The world name file is malformed."})
		return nil
	}
	name := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if name == "" {
		return nil
	}
	metadata["level_name_file"] = raw(name)
	if _, ok := metadata["level_name"]; !ok {
		metadata["level_name"] = raw(name)
	}
	return nil
}
