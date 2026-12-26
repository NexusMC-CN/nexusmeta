package resource

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

func decode(format string, b []byte) (any, json.RawMessage, error) {
	if !utf8.Valid(b) {
		return nil, nil, errDescriptor
	}
	if format == "forge_toml" {
		var m map[string]any
		if err := toml.Unmarshal(b, &m); err != nil {
			return nil, nil, errDescriptor
		}
		encoded, err := json.Marshal(m)
		if err != nil {
			return nil, nil, errDescriptor
		}
		v, err := strictJSON(encoded)
		return v, encoded, err
	}
	if format == "bukkit" || format == "paper" || format == "bungee" || format == "nukkit" || format == "pmmp" {
		dec := yaml.NewDecoder(bytes.NewReader(b))
		var n yaml.Node
		if dec.Decode(&n) != nil {
			return nil, nil, errDescriptor
		}
		var extra yaml.Node
		if dec.Decode(&extra) != io.EOF {
			return nil, nil, errDescriptor
		}
		count := 0
		v, err := yamlValue(&n, 0, &count)
		if err != nil {
			return nil, nil, err
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return nil, nil, errDescriptor
		}
		return v, encoded, nil
	}
	v, err := strictJSON(b)
	if err != nil {
		return nil, nil, err
	}
	return v, bytes.Clone(b), nil
}

// Token traversal rejects duplicate keys before decoding into maps. Both node
// count and nesting are bounded independently of the input byte limit.
func strictJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	count := 0
	if err := jsonValue(dec, 0, &count); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errDescriptor
	}
	dec = json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errDescriptor
	}
	return v, nil
}

func jsonValue(d *json.Decoder, depth int, count *int) error {
	*count++
	if depth > 48 || *count > 100000 {
		return errDescriptor
	}
	t, err := d.Token()
	if err != nil {
		return errDescriptor
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return errDescriptor
			}
			k, ok := key.(string)
			if !ok || seen[k] {
				return errDescriptor
			}
			seen[k] = true
			if err := jsonValue(d, depth+1, count); err != nil {
				return err
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return errDescriptor
		}
	case '[':
		for d.More() {
			if err := jsonValue(d, depth+1, count); err != nil {
				return err
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return errDescriptor
		}
	default:
		return errDescriptor
	}
	return nil
}

func yamlValue(n *yaml.Node, depth int, count *int) (any, error) {
	*count++
	if depth > 48 || *count > 100000 || n.Anchor != "" || n.Kind == yaml.AliasNode {
		return nil, errDescriptor
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return nil, errDescriptor
		}
		return yamlValue(n.Content[0], depth+1, count)
	case yaml.MappingNode:
		if n.Tag != "!!map" || len(n.Content)%2 != 0 {
			return nil, errDescriptor
		}
		m := map[string]any{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || k.Anchor != "" || k.Value == "<<" {
				return nil, errDescriptor
			}
			if _, ok := m[k.Value]; ok {
				return nil, errDescriptor
			}
			v, e := yamlValue(n.Content[i+1], depth+1, count)
			if e != nil {
				return nil, e
			}
			m[k.Value] = v
		}
		return m, nil
	case yaml.SequenceNode:
		if n.Tag != "!!seq" {
			return nil, errDescriptor
		}
		a := []any{}
		for _, c := range n.Content {
			v, e := yamlValue(c, depth+1, count)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		return a, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str", "!!timestamp":
			return n.Value, nil
		case "!!bool":
			v, e := strconv.ParseBool(n.Value)
			if e != nil {
				return nil, errDescriptor
			}
			return v, nil
		case "!!null":
			return nil, nil
		case "!!int", "!!float":
			// Preserve numeric spelling such as version: 1.20. YAML-specific
			// number spellings remain strings, never nonfinite JSON values.
			if json.Valid([]byte(n.Value)) {
				var num any
				d := json.NewDecoder(bytes.NewBufferString(n.Value))
				d.UseNumber()
				if d.Decode(&num) == nil {
					if x, ok := num.(json.Number); ok {
						return x, nil
					}
				}
			}
			return n.Value, nil
		default:
			return nil, errDescriptor
		}
	}
	return nil, errDescriptor
}
