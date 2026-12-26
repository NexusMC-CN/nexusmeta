// Package installation describes installation inputs without executing them.
// Conditional arguments, installer tokens and upstream profiles remain declarations.
package installation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"time"
)

type Options struct{ GameVersion, Loader, LoaderVersion, Side, OS, Arch, Installer string }
type Target struct {
	OS   string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
}
type JavaRequirement struct {
	MajorVersion int    `json:"major_version,omitempty"`
	Component    string `json:"component,omitempty"`
}
type Launch struct {
	Mode                    string            `json:"mode"`
	MainClass               string            `json:"main_class,omitempty"`
	InheritsFrom            string            `json:"inherits_from,omitempty"`
	GameArguments           []json.RawMessage `json:"game_arguments"`
	JVMArguments            []json.RawMessage `json:"jvm_arguments"`
	DefaultUserJVMArguments []json.RawMessage `json:"default_user_jvm_arguments"`
	LegacyArguments         string            `json:"legacy_arguments,omitempty"`
	Jar                     string            `json:"jar,omitempty"`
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
	Name               string              `json:"name"`
	RepositoryURL      string              `json:"repository_url,omitempty"`
	Artifact           *Download           `json:"artifact,omitempty"`
	Classifiers        map[string]Download `json:"classifiers,omitempty"`
	Rules              json.RawMessage     `json:"rules,omitempty"`
	Natives            json.RawMessage     `json:"natives,omitempty"`
	Extract            json.RawMessage     `json:"extract,omitempty"`
	IncludeInClasspath bool                `json:"include_in_classpath"`
	Downloadable       bool                `json:"downloadable"`
	Raw                json.RawMessage     `json:"raw"`
}
type Profile struct {
	Kind        string          `json:"kind"`
	Data        json.RawMessage `json:"data"`
	SourceIndex *int            `json:"source_index,omitempty"`
}
type Source struct {
	Kind         string    `json:"kind,omitempty"`
	URL          string    `json:"url"`
	SHA256       string    `json:"sha256"`
	SHA1         string    `json:"sha1,omitempty"`
	SHA1Verified bool      `json:"sha1_verified,omitempty"`
	FetchedAt    time.Time `json:"fetched_at,omitempty"`
}
type Installer struct {
	Format            string            `json:"format"`
	Spec              *int              `json:"spec,omitempty"`
	Minecraft         string            `json:"minecraft"`
	Version           string            `json:"version"`
	InputSHA256       string            `json:"input_sha256"`
	SourceIndex       *int              `json:"source_index,omitempty"`
	InputSize         int64             `json:"input_size"`
	ExecutionRequired bool              `json:"execution_required"`
	Processors        []json.RawMessage `json:"processors"`
	Data              json.RawMessage   `json:"data,omitempty"`
	Libraries         []Library         `json:"libraries"`
	RawProfile        json.RawMessage   `json:"raw_profile"`
	EmbeddedFiles     []string          `json:"embedded_files,omitempty"`
}
type Diagnostic struct {
	Code  string `json:"code"`
	Field string `json:"field,omitempty"`
}
type Plan struct {
	SchemaVersion int             `json:"schema_version"`
	DocumentType  string          `json:"document_type"`
	GameID        string          `json:"game_id"`
	GameVersion   string          `json:"game_version"`
	Loader        string          `json:"loader"`
	LoaderVersion string          `json:"loader_version,omitempty"`
	Side          string          `json:"side"`
	Target        Target          `json:"target"`
	Status        string          `json:"status"`
	Java          JavaRequirement `json:"java"`
	Launch        Launch          `json:"launch"`
	Downloads     []Download      `json:"downloads"`
	Libraries     []Library       `json:"libraries"`
	AssetIndex    json.RawMessage `json:"asset_index,omitempty"`
	Logging       json.RawMessage `json:"logging,omitempty"`
	Profiles      []Profile       `json:"profiles"`
	Installer     *Installer      `json:"installer,omitempty"`
	Sources       []Source        `json:"sources"`
	Diagnostics   []Diagnostic    `json:"diagnostics"`
}

func (p *Plan) reason(code, field string) {
	for _, d := range p.Diagnostics {
		if d.Code == code && d.Field == field {
			return
		}
	}
	p.Diagnostics = append(p.Diagnostics, Diagnostic{Code: code, Field: field})
	p.Status = "needs_resolution"
}

type Adapter interface {
	ID() string
	Resolve(context.Context, Options) (Plan, error)
}

// Registry contains only explicitly registered Go adapters. It does not load code.
type Registry struct {
	mu       sync.RWMutex
	adapters map[string]Adapter
}

func (r *Registry) Register(a Adapter) error {
	if a == nil || (reflect.ValueOf(a).Kind() == reflect.Ptr && reflect.ValueOf(a).IsNil()) || !identifier(a.ID()) {
		return errors.New("invalid_adapter")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.adapters == nil {
		r.adapters = make(map[string]Adapter)
	}
	if _, ok := r.adapters[a.ID()]; ok {
		return errors.New("duplicate_adapter")
	}
	r.adapters[a.ID()] = a
	return nil
}
func (r *Registry) Resolve(ctx context.Context, game string, o Options) (Plan, error) {
	if e := ctx.Err(); e != nil {
		return Plan{}, e
	}
	r.mu.RLock()
	a := r.adapters[game]
	r.mu.RUnlock()
	if a == nil {
		return Plan{}, errors.New("unsupported_game")
	}
	return a.Resolve(ctx, o)
}

type MinecraftJavaAdapter struct{ Resolver *Resolver }

func (MinecraftJavaAdapter) ID() string { return "minecraft-java" }
func (a MinecraftJavaAdapter) Resolve(ctx context.Context, o Options) (Plan, error) {
	r := a.Resolver
	if r == nil {
		r = &Resolver{}
	}
	return r.Resolve(ctx, o)
}
