// Package nexusmetainspect provides a bounded, read-only local resource inspector.
//
// The package accepts caller-owned bytes or a local path and returns the
// existing NexusMeta resource report. It never executes package contents,
// extracts archives to disk, accesses the network, or reads application
// databases. Use the input and resource subpackages when a caller needs to
// inspect an already-open package or consume the lower-level report model.
package nexusmetainspect

import (
	"context"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/resource"
)

// Report is the stable JSON report returned by Inspect and InspectBytes.
type Report = resource.Report

// Component, Descriptor, and Diagnostic are report model aliases.
type Component = resource.Component
type Descriptor = resource.Descriptor
type Diagnostic = resource.Diagnostic

// ErrInput indicates an invalid or bounded input.
var ErrInput = input.ErrInput

// ErrLimit indicates a report or nested-resource limit was reached.
var ErrLimit = resource.ErrLimit

// Inspect reads filename using the same bounded parser used by the command
// and Wasm entry points.
func Inspect(ctx context.Context, filename string) (Report, error) {
	return resource.Inspect(ctx, filename)
}

// InspectBytes inspects an archive or a single descriptor held in bytes.
// name is a safe relative filename used for dispatch and report paths; the
// input bytes are copied before the returned package is read.
func InspectBytes(ctx context.Context, name string, b []byte) (Report, error) {
	p, err := input.OpenNamedBytes(ctx, name, b)
	if err != nil {
		return Report{}, err
	}
	defer p.Close()
	return resource.InspectPackage(ctx, p)
}

// InspectPackage inspects an already-open input package. The caller retains
// ownership of p and remains responsible for closing it.
func InspectPackage(ctx context.Context, p *input.Package) (Report, error) {
	return resource.InspectPackage(ctx, p)
}
