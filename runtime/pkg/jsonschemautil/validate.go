package jsonschemautil

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

// Validator checks JSON values against a compiled JSON schema (draft 2020-12 or earlier)
// and reports every violation with its location in the value.
type Validator struct {
	schema *jsonschema.Schema
}

// ValidationError is one violation of a JSON schema.
type ValidationError struct {
	// Pointer is the JSON pointer (RFC 6901) of the offending value, such as "/datasets/0/name".
	// It is empty for the root value.
	Pointer string
	// Message describes the violation.
	Message string
}

// NewValidator compiles a JSON schema.
// The schema must be self-contained: references can only point inside it.
func NewValidator(schemaJSON string) (*Validator, error) {
	c := jsonschema.NewCompiler()
	c.Draft = jsonschema.Draft2020
	if err := c.AddResource("schema.json", strings.NewReader(schemaJSON)); err != nil {
		return nil, fmt.Errorf("failed to load JSON schema: %w", err)
	}
	s, err := c.Compile("schema.json")
	if err != nil {
		return nil, fmt.Errorf("failed to compile JSON schema: %w", err)
	}
	return &Validator{schema: s}, nil
}

// Validate checks a value against the schema.
// The value can be anything encoding/json can marshal; it is normalized through JSON before validation.
// It returns the most specific violations, sorted by pointer, or nil if the value is valid.
// The error is only non-nil if the value cannot be represented as JSON.
func (v *Validator) Validate(value any) ([]ValidationError, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal value to JSON: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("failed to decode value as JSON: %w", err)
	}

	err = v.schema.Validate(doc)
	if err == nil {
		return nil, nil
	}
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) {
		return nil, err
	}

	// Report the leaves of the error tree: the inner nodes only say that a subschema failed.
	var res []ValidationError
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			res = append(res, ValidationError{Pointer: e.InstanceLocation, Message: e.Message})
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(verr)

	slices.SortStableFunc(res, func(a, b ValidationError) int {
		if c := strings.Compare(a.Pointer, b.Pointer); c != 0 {
			return c
		}
		return strings.Compare(a.Message, b.Message)
	})
	return slices.Compact(res), nil
}
