package ossie

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/rilldata/rill/runtime/pkg/jsonschemautil"

	_ "embed"
)

// schemaJSON is the JSON schema of SpecVersion documents, vendored from apache/ossie at SchemaCommit.
//
//go:embed schema/ossie-schema.json
var schemaJSON string

var schemaValidator = sync.OnceValues(func() (*jsonschemautil.Validator, error) {
	return jsonschemautil.NewValidator(schemaJSON)
})

// Validate checks a document against the embedded JSON schema of SpecVersion.
// The document is a *Model, or a document decoded into generic values (maps with string keys, slices, strings, numbers and booleans).
// Each violation is an error issue with code CodeSchemaViolation and action ActionRefused,
// with a path that names elements by their `name` where they have one.
// The error is non-nil only if the document cannot be represented as JSON.
func Validate(doc any) ([]Issue, error) {
	v, err := schemaValidator()
	if err != nil {
		return nil, err
	}

	// Normalize the document to generic JSON values, which both the validator and the path naming need.
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal document to JSON: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, fmt.Errorf("failed to decode document as JSON: %w", err)
	}

	verrs, err := v.Validate(generic)
	if err != nil {
		return nil, err
	}
	issues := make([]Issue, 0, len(verrs))
	for _, e := range verrs {
		issues = append(issues, Issue{
			Code:     CodeSchemaViolation,
			Severity: SeverityError,
			Path:     namedPath(generic, e.Pointer),
			Action:   ActionRefused,
			Message:  e.Message,
		})
	}
	return issues, nil
}

// namedPath converts a JSON pointer into doc to an issue path.
// Array elements that are objects with a string `name` are written as `key[name]`, other elements as `key[index]`,
// so `/datasets/0/fields/2/expression` becomes `datasets[orders].fields[amount].expression`.
func namedPath(doc any, pointer string) string {
	if pointer == "" {
		return ""
	}
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	var b strings.Builder
	cur := doc
	for _, tok := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		tok = unescape.Replace(tok)
		switch v := cur.(type) {
		case map[string]any:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(tok)
			cur = v[tok]
		case []any:
			idx, err := strconv.Atoi(tok)
			if err != nil || idx < 0 || idx >= len(v) {
				b.WriteString("[" + tok + "]")
				cur = nil
				continue
			}
			cur = v[idx]
			if obj, ok := cur.(map[string]any); ok {
				if name, ok := obj["name"].(string); ok && name != "" {
					b.WriteString("[" + name + "]")
					continue
				}
			}
			b.WriteString("[" + tok + "]")
		default:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(tok)
			cur = nil
		}
	}
	return b.String()
}
