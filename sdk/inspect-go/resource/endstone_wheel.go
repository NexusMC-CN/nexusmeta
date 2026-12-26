package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
)

// A Python wheel is installable as an Endstone plugin only when its own
// distribution metadata and [endstone] entry point agree. No Python is loaded.
func (s *inspector) inspectEndstoneWheel(ctx context.Context, p *input.Package, prefix string, names []string) error {
	var metadata, entryPoints string
	for _, name := range names {
		if !strings.HasSuffix(name, ".dist-info/METADATA") {
			continue
		}
		root := strings.TrimSuffix(name, "METADATA")
		if !strings.HasPrefix(strings.ToLower(root), "endstone_") && !strings.HasPrefix(strings.ToLower(root), "endstone-") {
			continue
		}
		if metadata != "" {
			s.diagnostic(Diagnostic{"invalid_descriptor", "error", prefix + name, "Multiple wheel distribution metadata directories were found."})
			return nil
		}
		metadata = name
		entryPoints = root + "entry_points.txt"
	}
	if metadata == "" {
		return nil
	}
	if !hasName(names, entryPoints) {
		s.diagnostic(Diagnostic{"unsupported_schema", "error", prefix + metadata, "Wheel has no Endstone entry points file."})
		return nil
	}
	mb, err := s.read(ctx, p, metadata)
	if err != nil {
		return err
	}
	eb, err := s.read(ctx, p, entryPoints)
	if err != nil {
		return err
	}
	mh := sha256.Sum256(mb)
	eh := sha256.Sum256(eb)
	md := Descriptor{Path: prefix + metadata, SHA256: hex.EncodeToString(mh[:]), Format: "endstone_wheel_metadata"}
	ed := Descriptor{Path: prefix + entryPoints, SHA256: hex.EncodeToString(eh[:]), Format: "endstone_entry_points"}
	for _, d := range []Descriptor{md, ed} {
		if err := s.consumeReport(d); err != nil {
			return err
		}
		s.report.Descriptors = append(s.report.Descriptors, d)
	}
	components, err := parseEndstoneWheel(mb, eb)
	if err != nil {
		if errors.Is(err, errSchema) {
			s.diagnostic(Diagnostic{"unsupported_schema", "error", md.Path, "Wheel metadata schema is unsupported."})
		} else {
			s.diagnostic(Diagnostic{"invalid_descriptor", "error", md.Path, "Wheel Endstone metadata is malformed or inconsistent."})
		}
		return nil
	}
	if len(s.report.Components)+len(components) > MaxComponents {
		return ErrLimit
	}
	for _, c := range components {
		c.DescriptorPath = md.Path
		c.DescriptorSHA256 = md.SHA256
		if err := s.consumeReport(c); err != nil {
			return err
		}
		s.report.Components = append(s.report.Components, c)
	}
	return nil
}
