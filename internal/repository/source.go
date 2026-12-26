package repository

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Retained sources are data only; upstream MIME types never become executable responses.
func sourceType(body []byte, declared string) (string, error) {
	kind, _, err := mime.ParseMediaType(declared)
	if err != nil {
		return "", errors.New("invalid source content type")
	}
	if kind == "application/json" || strings.HasSuffix(kind, "+json") {
		if !json.Valid(body) {
			return "", errors.New("invalid source JSON")
		}
		return "application/json", nil
	}
	if kind == "text/plain" || kind == "text/html" {
		if len(body) == 0 || len(body) > 16<<20 || !utf8.Valid(body) || (kind == "text/html" && !bytes.HasPrefix(bytes.TrimSpace(body), []byte("<"))) {
			return "", errors.New("invalid text source")
		}
		for _, r := range string(body) {
			if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
				return "", errors.New("invalid text source")
			}
		}
		// Keep the upstream bytes and MIME in source metadata, but only serve
		// the raw source as inert text to avoid executing retained HTML.
		return "text/plain", nil
	}
	if kind != "application/xml" && kind != "text/xml" && !strings.HasSuffix(kind, "+xml") {
		return "", errors.New("source must be JSON or XML")
	}
	d := xml.NewDecoder(bytes.NewReader(body))
	depth, roots := 0, 0
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", errors.New("invalid source XML")
		}
		switch v := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.Directive:
			return "", errors.New("XML directives refused")
		case xml.ProcInst:
			if v.Target != "xml" {
				return "", errors.New("XML processing instruction refused")
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(v)) != 0 {
				return "", errors.New("invalid XML text")
			}
		}
	}
	if roots != 1 || depth != 0 {
		return "", errors.New("invalid source XML root")
	}
	return "application/xml", nil
}

// Raw text is only retained for the two known documentation sources. It is
// always published as text/plain with nosniff, regardless of upstream MIME.
func allowedTextSource(provider, sourceURL, declared string) bool {
	kind, _, err := mime.ParseMediaType(declared)
	if err != nil {
		return false
	}
	switch kind {
	case "text/html":
		return provider == "endstone" && sourceURL == "https://next.endstone.dev/docs/server/versions"
	case "text/plain":
		return provider == "levilamina" && sourceURL == "https://raw.githubusercontent.com/LiteLDev/LeviLamina/main/docs/main/contents/versions.md"
	default:
		return true
	}
}
