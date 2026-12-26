package nexusmeta

import (
	"context"
	"encoding/json"
)

// ResourceReport reads a listed content-addressed report. Partial, invalid and
// unrecognized are normal report statuses; this method never executes content.
func (s *Snapshot) ResourceReport(ctx context.Context, id string) (ResourceReport, error) {
	var report ResourceReport
	b, e := s.document(ctx, "resources", id, "resource_report", &report)
	if e != nil {
		return ResourceReport{}, e
	}
	report.Raw = b
	return report, nil
}

// InstallationPlan retains declarative processors and conditional arguments as
// raw JSON. They are not verified executable installation instructions.
func (s *Snapshot) InstallationPlan(ctx context.Context, id string) (InstallationPlan, error) {
	var plan InstallationPlan
	b, e := s.document(ctx, "installations", id, "installation_plan", &plan)
	if e != nil {
		return InstallationPlan{}, e
	}
	plan.Raw = b
	return plan, nil
}
func (s *Snapshot) document(ctx context.Context, kind, id, documentType string, out any) ([]byte, error) {
	if !digestID(id) {
		return nil, ErrInvalid
	}
	b, e := s.Read(ctx, kind+"/"+id+".json")
	if e != nil {
		return nil, e
	}
	if e = decode(b, out); e != nil {
		return nil, e
	}
	if !header(b, "schema_version", 1, "document_type", documentType) {
		return nil, ErrInvalid
	}
	return b, nil
}

type ResourceReport struct {
	Raw           json.RawMessage      `json:"-"`
	SchemaVersion int                  `json:"schema_version"`
	DocumentType  string               `json:"document_type"`
	InputSHA256   string               `json:"input_sha256"`
	InputSize     int64                `json:"input_size"`
	Status        string               `json:"status"`
	Components    []Component          `json:"components"`
	Descriptors   []Descriptor         `json:"descriptors"`
	Diagnostics   []ResourceDiagnostic `json:"diagnostics"`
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

type ResourceDiagnostic struct {
	Code           string `json:"code"`
	Severity       string `json:"severity"`
	DescriptorPath string `json:"descriptor_path,omitempty"`
	Message        string `json:"message"`
}

type Target struct {
	OS   string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
}
type JavaRequirement struct {
	MajorVersion int    `json:"major_version,omitempty"`
	Component    string `json:"component,omitempty"`
}
type Launch struct {
	Mode            string            `json:"mode"`
	MainClass       string            `json:"main_class,omitempty"`
	InheritsFrom    string            `json:"inherits_from,omitempty"`
	GameArguments   []json.RawMessage `json:"game_arguments"`
	JVMArguments    []json.RawMessage `json:"jvm_arguments"`
	LegacyArguments string            `json:"legacy_arguments,omitempty"`
	Jar             string            `json:"jar,omitempty"`
}
type Download struct {
	ID     string `json:"id"`
	URL    string `json:"url,omitempty"`
	Path   string `json:"path,omitempty"`
	SHA1   string `json:"sha1,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	SHA512 string `json:"sha512,omitempty"`
	Size   *int64 `json:"size,omitempty"`
}
type Library struct {
	Name          string              `json:"name"`
	RepositoryURL string              `json:"repository_url,omitempty"`
	Artifact      *Download           `json:"artifact,omitempty"`
	Classifiers   map[string]Download `json:"classifiers,omitempty"`
	Rules         json.RawMessage     `json:"rules,omitempty"`
	Natives       json.RawMessage     `json:"natives,omitempty"`
	Extract       json.RawMessage     `json:"extract,omitempty"`
	Raw           json.RawMessage     `json:"raw"`
}
type Profile struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}
type InstallationSource struct {
	URL          string `json:"url"`
	SHA256       string `json:"sha256"`
	SHA1         string `json:"sha1,omitempty"`
	SHA1Verified bool   `json:"sha1_verified,omitempty"`
}
type Installer struct {
	Format            string            `json:"format"`
	Spec              *int              `json:"spec,omitempty"`
	Minecraft         string            `json:"minecraft"`
	Version           string            `json:"version"`
	InputSHA256       string            `json:"input_sha256"`
	InputSize         int64             `json:"input_size"`
	ExecutionRequired bool              `json:"execution_required"`
	Processors        []json.RawMessage `json:"processors"`
	Data              json.RawMessage   `json:"data,omitempty"`
	Libraries         []Library         `json:"libraries"`
	RawProfile        json.RawMessage   `json:"raw_profile"`
	EmbeddedFiles     []string          `json:"embedded_files,omitempty"`
}
type InstallationDiagnostic struct {
	Code  string `json:"code"`
	Field string `json:"field,omitempty"`
}
type InstallationPlan struct {
	Raw           json.RawMessage          `json:"-"`
	SchemaVersion int                      `json:"schema_version"`
	DocumentType  string                   `json:"document_type"`
	GameID        string                   `json:"game_id"`
	GameVersion   string                   `json:"game_version"`
	Loader        string                   `json:"loader"`
	LoaderVersion string                   `json:"loader_version,omitempty"`
	Side          string                   `json:"side"`
	Target        Target                   `json:"target"`
	Status        string                   `json:"status"`
	Java          JavaRequirement          `json:"java"`
	Launch        Launch                   `json:"launch"`
	Downloads     []Download               `json:"downloads"`
	Libraries     []Library                `json:"libraries"`
	AssetIndex    json.RawMessage          `json:"asset_index,omitempty"`
	Logging       json.RawMessage          `json:"logging,omitempty"`
	Profiles      []Profile                `json:"profiles"`
	Installer     *Installer               `json:"installer,omitempty"`
	Sources       []InstallationSource     `json:"sources"`
	Diagnostics   []InstallationDiagnostic `json:"diagnostics"`
}
