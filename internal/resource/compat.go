// Package resource keeps the historical NexusMeta generator import path
// working. New consumers should import the public nexusmeta-inspect-go/
// resource package.
package resource

import public "github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/resource"

const (
	MaxDescriptors    = public.MaxDescriptors
	MaxMetadataBytes  = public.MaxMetadataBytes
	MaxComponents     = public.MaxComponents
	MaxNestedPackages = public.MaxNestedPackages
	MaxNestedBytes    = public.MaxNestedBytes
	MaxDiagnostics    = public.MaxDiagnostics
	MaxReportBytes    = public.MaxReportBytes
)

var ErrLimit = public.ErrLimit

type Report = public.Report
type Component = public.Component
type Descriptor = public.Descriptor
type Diagnostic = public.Diagnostic

var Inspect = public.Inspect
var InspectPackage = public.InspectPackage
