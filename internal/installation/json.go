package installation

import (
	"bytes"
	"encoding/json"
	"io"
)

// strictJSON rejects ambiguous duplicate members and deeply nested declarations
// before Go's permissive object unmarshalling can discard conflicting values.
func strictJSON(b []byte) bool {
	if len(b) > maxMetadata {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	count := 0
	if !jsonValue(d, 0, &count) {
		return false
	}
	_, e := d.Token()
	return e == io.EOF
}
func jsonValue(d *json.Decoder, depth int, count *int) bool {
	*count++
	if depth > 64 || *count > 200000 {
		return false
	}
	t, e := d.Token()
	if e != nil {
		return false
	}
	delimiter, ok := t.(json.Delim)
	if !ok {
		return true
	}
	switch delimiter {
	case '{':
		seen := map[string]struct{}{}
		for d.More() {
			key, e := d.Token()
			if e != nil {
				return false
			}
			s, ok := key.(string)
			if !ok {
				return false
			}
			if _, exists := seen[s]; exists {
				return false
			}
			seen[s] = struct{}{}
			if !jsonValue(d, depth+1, count) {
				return false
			}
		}
		end, e := d.Token()
		return e == nil && end == json.Delim('}')
	case '[':
		for d.More() {
			if !jsonValue(d, depth+1, count) {
				return false
			}
		}
		end, e := d.Token()
		return e == nil && end == json.Delim(']')
	default:
		return false
	}
}
