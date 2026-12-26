package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/NexusMC-CN/nexusmeta/sdk/inspect-go/input"
)

var bedrockLocale = regexp.MustCompile(`^[A-Za-z]{2,8}_[A-Za-z0-9]{2,8}$`)

func likelyBedrockLangKey(value string) bool {
	return strings.Contains(value, ".") && !strings.ContainsAny(value, " \t\r\n")
}

func bedrockLangEntries(body []byte, nameKey, descriptionKey string) (map[string]string, error) {
	if !utf8.Valid(body) {
		return nil, errDescriptor
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSuffix(line, "\r")
		line = strings.TrimPrefix(line, "\ufeff")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		index := strings.IndexByte(line, '=')
		if index < 1 {
			continue
		}
		key := strings.TrimSpace(line[:index])
		if key != nameKey && key != descriptionKey {
			continue
		}
		value := strings.TrimSpace(line[index+1:])
		if value == "" || len(value) > maxWorldFieldBytes {
			return nil, errDescriptor
		}
		if _, exists := values[key]; exists {
			return nil, errDescriptor
		}
		values[key] = value
	}
	return values, nil
}

func (s *inspector) localizeBedrock(ctx context.Context, p *input.Package, name, full string, names []string, components []Component) error {
	if len(components) == 0 {
		return nil
	}
	nameKey := components[0].DisplayName
	descriptionKey := ""
	_ = json.Unmarshal(components[0].Metadata["description"], &descriptionKey)
	base := path.Dir(name)
	if base == "." {
		base = ""
	} else {
		base += "/"
	}
	langBase := base + "texts/"
	available := map[string]string{}
	for _, candidate := range names {
		relative := strings.TrimPrefix(candidate, langBase)
		if relative != candidate && strings.HasSuffix(relative, ".lang") && !strings.Contains(relative, "/") && bedrockLocale.MatchString(strings.TrimSuffix(relative, ".lang")) {
			available[strings.TrimSuffix(relative, ".lang")] = candidate
		}
	}
	files := []string{}
	languagesPath := langBase + "languages.json"
	hasLanguages := false
	for _, candidate := range names {
		if candidate == languagesPath {
			hasLanguages = true
			break
		}
	}
	if hasLanguages {
		body, err := s.read(ctx, p, languagesPath)
		if err != nil {
			return err
		}
		h := sha256.Sum256(body)
		d := Descriptor{Path: strings.TrimSuffix(full, name) + languagesPath, SHA256: hex.EncodeToString(h[:]), Format: "bedrock_languages"}
		value, err := strictJSON(body)
		locales, ok := value.([]any)
		if err == nil && (!ok || len(locales) > MaxDescriptors) {
			err = errDescriptor
		}
		declared := []string{}
		seen := map[string]bool{}
		if err == nil {
			for _, value := range locales {
				locale, ok := value.(string)
				if !ok || !bedrockLocale.MatchString(locale) || seen[locale] {
					err = errDescriptor
					break
				}
				seen[locale] = true
				declared = append(declared, locale)
			}
		}
		if err == nil {
			d.Raw = json.RawMessage(body)
		} else {
			s.diagnostic(Diagnostic{"invalid_bedrock_languages", "error", d.Path, "The Bedrock language declaration is malformed."})
		}
		if err := s.consumeReport(d); err != nil {
			return err
		}
		s.report.Descriptors = append(s.report.Descriptors, d)
		if err != nil {
			return nil
		}
		if seen["en_US"] && available["en_US"] != "" {
			files = append(files, available["en_US"])
		}
		for _, locale := range declared {
			if locale != "en_US" && available[locale] != "" {
				files = append(files, available[locale])
			}
		}
	} else {
		for _, candidate := range available {
			files = append(files, candidate)
		}
		sort.SliceStable(files, func(i, j int) bool {
			rank := func(name string) int {
				switch path.Base(name) {
				case "en_US.lang":
					return 0
				case "zh_CN.lang":
					return 1
				}
				return 2
			}
			if rank(files[i]) == rank(files[j]) {
				return files[i] < files[j]
			}
			return rank(files[i]) < rank(files[j])
		})
	}
	if len(files) > 8 {
		s.warn("language_limit_reached", full, "Only the first eight Bedrock language files were inspected.")
		files = files[:8]
	}
	for _, file := range files {
		if file == "" {
			continue
		}
		body, err := s.read(ctx, p, file)
		if err != nil {
			return err
		}
		values, err := bedrockLangEntries(body, nameKey, descriptionKey)
		h := sha256.Sum256(body)
		d := Descriptor{Path: strings.TrimSuffix(full, name) + file, SHA256: hex.EncodeToString(h[:]), Format: "bedrock_lang"}
		if err == nil {
			d.Raw = raw(values)
		} else {
			s.diagnostic(Diagnostic{"invalid_bedrock_lang", "error", d.Path, "The Bedrock language file is malformed."})
		}
		if err := s.consumeReport(d); err != nil {
			return err
		}
		s.report.Descriptors = append(s.report.Descriptors, d)
		if err != nil {
			continue
		}
		translatedName, nameFound := values[nameKey]
		translatedDescription, descriptionFound := values[descriptionKey]
		if !nameFound && !descriptionFound {
			continue
		}
		if !hasLanguages {
			s.warn("undeclared_bedrock_language", full, "A language file was used without a languages.json declaration.")
		}
		if !nameFound && likelyBedrockLangKey(nameKey) || !descriptionFound && likelyBedrockLangKey(descriptionKey) {
			s.warn("unresolved_bedrock_translation", full, "A Bedrock localization key could not be resolved from bundled language files.")
		}
		locale := strings.TrimSuffix(path.Base(file), ".lang")
		for i := range components {
			c := &components[i]
			if c.Metadata == nil {
				c.Metadata = map[string]json.RawMessage{}
			}
			if nameFound {
				c.Metadata["name_key"] = raw(nameKey)
				c.Metadata["display_name_locale"] = raw(locale)
				c.DisplayName = translatedName
			}
			if descriptionFound {
				c.Metadata["localized_description"] = raw(translatedDescription)
				c.Metadata["description_key"] = raw(descriptionKey)
				c.Metadata["description_locale"] = raw(locale)
			}
		}
		return nil
	}
	if likelyBedrockLangKey(nameKey) || likelyBedrockLangKey(descriptionKey) {
		s.warn("unresolved_bedrock_translation", full, "A Bedrock localization key could not be resolved from bundled language files.")
	}
	return nil
}
