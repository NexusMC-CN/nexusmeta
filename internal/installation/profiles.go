package installation

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
)

type upstreamDownload struct {
	URL    string `json:"url"`
	Path   string `json:"path"`
	SHA1   string `json:"sha1"`
	SHA256 string `json:"sha256"`
	SHA512 string `json:"sha512"`
	Size   *int64 `json:"size"`
}
type upstreamProfile struct {
	ID           string `json:"id"`
	InheritsFrom string `json:"inheritsFrom"`
	MainClass    string `json:"mainClass"`
	Jar          string `json:"jar"`
	JavaVersion  struct {
		MajorVersion int    `json:"majorVersion"`
		Component    string `json:"component"`
	} `json:"javaVersion"`
	Arguments struct {
		Game           []json.RawMessage `json:"game"`
		JVM            []json.RawMessage `json:"jvm"`
		DefaultUserJVM []json.RawMessage `json:"default-user-jvm"`
	} `json:"arguments"`
	MinecraftArguments string                      `json:"minecraftArguments"`
	Downloads          map[string]upstreamDownload `json:"downloads"`
	Libraries          []json.RawMessage           `json:"libraries"`
	AssetIndex         json.RawMessage             `json:"assetIndex"`
	Logging            json.RawMessage             `json:"logging"`
}

func parseProfile(body []byte) (upstreamProfile, error) {
	var p upstreamProfile
	if !jsonObject(body) || json.Unmarshal(body, &p) != nil || p.ID == "" {
		return p, errMetadata
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return p, errMetadata
	}
	if raw, ok := fields["arguments"]; ok {
		var arguments map[string]json.RawMessage
		if !jsonObject(raw) || json.Unmarshal(raw, &arguments) != nil {
			return p, errMetadata
		}
		for _, key := range []string{"game", "jvm", "default-user-jvm"} {
			if value, exists := arguments[key]; exists && (len(value) == 0 || bytes.TrimSpace(value)[0] != '[') {
				return p, errMetadata
			}
		}
	}
	return p, nil
}
func jsonObject(b []byte) bool {
	b = bytes.TrimSpace(b)
	return len(b) > 1 && b[0] == '{' && strictJSON(b)
}
func asDownload(id string, d upstreamDownload) Download {
	return Download{ID: id, URL: d.URL, Path: d.Path, SHA1: d.SHA1, SHA256: d.SHA256, SHA512: d.SHA512, Size: d.Size}
}
func validHash(s string, n int) bool {
	if s == "" {
		return true
	}
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == n
}
func validateDownload(d Download) error {
	if d.Size != nil && *d.Size < 0 || !validHash(d.SHA1, 20) || !validHash(d.SHA256, 32) || !validHash(d.SHA512, 64) {
		return errMetadata
	}
	return nil
}
func diagnoseDownload(p *Plan, d Download, field string) {
	if d.URL == "" {
		p.reason("download_location_missing", field)
	} else {
		u, e := url.Parse(d.URL)
		if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			p.reason("download_url_requires_review", field)
		}
	}
	if d.Size == nil || d.SHA1 == "" && d.SHA256 == "" && d.SHA512 == "" {
		p.reason("download_integrity_missing", field)
	}
}

// Java requirements are independent of whether client launch metadata is merged.
func applyJavaRequirement(p *Plan, u upstreamProfile) error {
	if u.JavaVersion.MajorVersion < 0 {
		return errMetadata
	}
	if u.JavaVersion.MajorVersion > 0 {
		p.Java = JavaRequirement{MajorVersion: u.JavaVersion.MajorVersion, Component: u.JavaVersion.Component}
		p.reason("java_requirement_override", "java")
	}
	return nil
}

func applyProfile(p *Plan, u upstreamProfile, overlay bool) error {
	if u.MainClass != "" {
		p.Launch.MainClass = u.MainClass
	}
	if p.Launch.MainClass == "" {
		p.reason("main_class_missing", "launch.main_class")
	}
	if u.Jar != "" {
		p.Launch.Jar = u.Jar
	}
	if u.MinecraftArguments != "" {
		p.Launch.LegacyArguments = u.MinecraftArguments
		p.Launch.GameArguments = []json.RawMessage{}
		p.reason("legacy_arguments", "launch.legacy_arguments")
	}
	for _, set := range []struct {
		field string
		args  []json.RawMessage
	}{{"game_arguments", u.Arguments.Game}, {"jvm_arguments", u.Arguments.JVM}, {"default_user_jvm_arguments", u.Arguments.DefaultUserJVM}} {
		for _, arg := range set.args {
			if len(arg) == 0 {
				return errMetadata
			}
			var literal string
			if json.Unmarshal(arg, &literal) != nil {
				if !jsonObject(arg) {
					return errMetadata
				}
				p.reason("conditions_preserved", "launch."+set.field)
			}
			if bytes.Contains(arg, []byte("${")) {
				p.reason("launch_placeholders_preserved", "launch."+set.field)
			}
		}
	}
	p.Launch.GameArguments = append(p.Launch.GameArguments, u.Arguments.Game...)
	p.Launch.JVMArguments = append(p.Launch.JVMArguments, u.Arguments.JVM...)
	p.Launch.DefaultUserJVMArguments = append(p.Launch.DefaultUserJVMArguments, u.Arguments.DefaultUserJVM...)
	libraries, e := parseLibraries(p, u.Libraries, "libraries")
	if e != nil {
		return e
	}
	if overlay && len(libraries) > 0 && len(p.Libraries) > 0 {
		p.reason("library_overlay_requires_resolution", "libraries")
	}
	p.Libraries = append(p.Libraries, libraries...)
	return nil
}

func parseLibraries(p *Plan, items []json.RawMessage, field string) ([]Library, error) {
	result := make([]Library, 0, len(items))
	if len(items) > 20000 {
		return nil, errMetadata
	}
	for _, raw := range items {
		var flagFields map[string]json.RawMessage
		if !jsonObject(raw) || json.Unmarshal(raw, &flagFields) != nil {
			return nil, errMetadata
		}
		classpath, err := booleanLibraryFlag(flagFields, "include_in_classpath", "includeInClasspath")
		if err != nil {
			return nil, err
		}
		downloadable, err := booleanLibraryFlag(flagFields, "downloadable", "")
		if err != nil {
			return nil, err
		}
		var src struct {
			Name      string `json:"name"`
			URL       string `json:"url"`
			Downloads struct {
				Artifact    *upstreamDownload           `json:"artifact"`
				Classifiers map[string]upstreamDownload `json:"classifiers"`
			} `json:"downloads"`
			SHA1    string          `json:"sha1"`
			SHA256  string          `json:"sha256"`
			SHA512  string          `json:"sha512"`
			Size    *int64          `json:"size"`
			Rules   json.RawMessage `json:"rules"`
			Natives json.RawMessage `json:"natives"`
			Extract json.RawMessage `json:"extract"`
		}
		if !jsonObject(raw) || json.Unmarshal(raw, &src) != nil || src.Name == "" {
			return nil, errMetadata
		}
		l := Library{Name: src.Name, RepositoryURL: src.URL, Raw: bytes.Clone(raw), Rules: src.Rules, Natives: src.Natives, Extract: src.Extract, IncludeInClasspath: classpath, Downloadable: downloadable}
		if len(src.Rules) > 0 || len(src.Natives) > 0 {
			p.reason("conditions_preserved", field)
		}
		if src.Downloads.Artifact != nil {
			d := asDownload("artifact", *src.Downloads.Artifact)
			if e := validateDownload(d); e != nil {
				return nil, e
			}
			diagnoseDownload(p, d, field)
			l.Artifact = &d
		} else if len(src.Downloads.Classifiers) == 0 {
			d := Download{ID: "artifact", SHA1: src.SHA1, SHA256: src.SHA256, SHA512: src.SHA512, Size: src.Size}
			if src.URL != "" {
				if path, ok := mavenPath(src.Name); ok {
					d.Path = path
					d.URL = strings.TrimRight(src.URL, "/") + "/" + path
				} else {
					p.reason("maven_coordinate_requires_resolution", field)
				}
			}
			if e := validateDownload(d); e != nil {
				return nil, e
			}
			diagnoseDownload(p, d, field)
			l.Artifact = &d
		}
		if len(src.Downloads.Classifiers) > 0 {
			l.Classifiers = make(map[string]Download, len(src.Downloads.Classifiers))
			classifierNames := make([]string, 0, len(src.Downloads.Classifiers))
			for name := range src.Downloads.Classifiers {
				classifierNames = append(classifierNames, name)
			}
			sort.Strings(classifierNames)
			for _, name := range classifierNames {
				item := src.Downloads.Classifiers[name]
				d := asDownload(name, item)
				if e := validateDownload(d); e != nil {
					return nil, e
				}
				diagnoseDownload(p, d, field)
				l.Classifiers[name] = d
			}
		}
		result = append(result, l)
	}
	return result, nil
}

// Omitted flags default to true in upstream metadata; explicit null and
// conflicting spellings are invalid rather than silently selecting a value.
func booleanLibraryFlag(fields map[string]json.RawMessage, canonical, alternate string) (bool, error) {
	value := true
	seen := false
	for _, key := range []string{canonical, alternate} {
		if key == "" {
			continue
		}
		if raw, ok := fields[key]; ok {
			var current bool
			if string(raw) != "true" && string(raw) != "false" || json.Unmarshal(raw, &current) != nil {
				return false, errMetadata
			}
			if seen && value != current {
				return false, errMetadata
			}
			value, seen = current, true
		}
	}
	return value, nil
}

// Maven coordinates are parsed only to describe a path. No library URL is fetched.
func mavenPath(coordinate string) (string, bool) {
	ext := "jar"
	if i := strings.IndexByte(coordinate, '@'); i >= 0 {
		ext = coordinate[i+1:]
		coordinate = coordinate[:i]
	}
	parts := strings.Split(coordinate, ":")
	if len(parts) != 3 && len(parts) != 4 {
		return "", false
	}
	for _, part := range append(parts, ext) {
		if part == "" || strings.ContainsAny(part, "/\\?# \t\r\n") || strings.Contains(part, "..") {
			return "", false
		}
	}
	name := parts[1] + "-" + parts[2]
	if len(parts) == 4 {
		name += "-" + parts[3]
	}
	return strings.ReplaceAll(parts[0], ".", "/") + "/" + parts[1] + "/" + parts[2] + "/" + name + "." + ext, true
}
