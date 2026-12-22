package ossie

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v5"

	_ "embed"
)

// schemaJSON is the JSON schema of SpecVersion documents, vendored from apache/ossie at SchemaCommit.
//
//go:embed schema/ossie-schema.json
var schemaJSON string

// schema is the compiled schemaJSON.
var schema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	return compileSchema(schemaJSON)
})

// Validate checks a document against the embedded JSON schema of SpecVersion.
// The document is a *Model, or a document decoded into generic values (maps with string keys, slices, strings, numbers and booleans).
// Each violation is an error issue with code CodeSchemaViolation and action ActionRefused,
// with a path that names elements by their `name` where they have one.
// Only the most specific violations are reported, sorted by their location in the document.
// The error is non-nil only if the document cannot be represented as JSON.
func Validate(doc any) ([]Issue, error) {
	s, err := schema()
	if err != nil {
		return nil, err
	}
	return validateAgainst(s, doc)
}

// validateAgainst checks a document against a compiled schema and reports its violations as Validate describes.
// Write also uses it for 0.1.1 documents, which have a schema of their own.
func validateAgainst(s *jsonschema.Schema, doc any) ([]Issue, error) {
	// Normalize the document to generic JSON values, which both the schema and the path naming need.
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

	issues := []Issue{}
	err = s.Validate(generic)
	if err == nil {
		return issues, nil
	}
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) {
		return nil, err
	}

	// Report the leaves of the error tree: the inner nodes only say that a subschema failed.
	type violation struct{ pointer, message string }
	var violations []violation
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			violations = append(violations, violation{e.InstanceLocation, e.Message})
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(verr)
	slices.SortStableFunc(violations, func(a, b violation) int {
		if c := strings.Compare(a.pointer, b.pointer); c != 0 {
			return c
		}
		return strings.Compare(a.message, b.message)
	})
	for _, v := range slices.Compact(violations) {
		issues = append(issues, Issue{
			Code:     CodeSchemaViolation,
			Severity: SeverityError,
			Path:     namedPath(generic, v.pointer),
			Action:   ActionRefused,
			Message:  v.message,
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

// compileSchema compiles a JSON schema of draft 2020-12.
// The schema must be self-contained: its references can only point inside it.
func compileSchema(src string) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.Draft = jsonschema.Draft2020
	if err := c.AddResource("schema.json", strings.NewReader(src)); err != nil {
		return nil, fmt.Errorf("failed to load JSON schema: %w", err)
	}
	s, err := c.Compile("schema.json")
	if err != nil {
		return nil, fmt.Errorf("failed to compile JSON schema: %w", err)
	}
	return s, nil
}
