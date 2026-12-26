// Package input keeps the historical NexusMeta generator import path working.
// New consumers should import the public nexusmeta-inspect-go/input package.
package input

import public "github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"

const (
	MaxArchiveSize  = public.MaxArchiveSize
	MaxExpandedSize = public.MaxExpandedSize
	MaxMetadataSize = public.MaxMetadataSize
	MaxNestedSize   = public.MaxNestedSize
	MaxEntries      = public.MaxEntries
)

var ErrInput = public.ErrInput

type Package = public.Package

var Open = public.Open
var OpenBytes = public.OpenBytes
var OpenNamedBytes = public.OpenNamedBytes
