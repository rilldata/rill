package ossie

import (
	"bytes"
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

// Version011 is the Ossie release that Snowflake's SYSTEM$CREATE_SEMANTIC_VIEW_FROM_OSSIE_YAML and dbt 1.12 read.
const Version011 = "0.1.1"

// Encodings of written documents.
const (
	FormatYAML = "yaml"
	FormatJSON = "json"
)

// WriteOptions configures Write.
type WriteOptions struct {
	// Version is the Ossie version of the document: SpecVersion (the default) or Version011.
	Version string
	// Format is the encoding of the document: FormatYAML (the default) or FormatJSON.
	Format string
}

// Write encodes a model as a document of the requested version and validates it against that version's schema.
// For Version011, it first downgrades the model, reporting what 0.1.1 cannot hold (see toV011).
// Schema violations are error issues; the document is still returned so it can be inspected.
// The model is not modified, and the output is deterministic.
func Write(m *Model, opts WriteOptions) ([]byte, []Issue, error) {
	var doc any
	var issues []Issue
	switch opts.Version {
	case "", SpecVersion:
		cp := *m
		cp.Version = SpecVersion
		doc = &cp
		vi, err := Validate(doc)
		if err != nil {
			return nil, nil, err
		}
		issues = vi
	case Version011:
		d, di := toV011(m)
		s, err := v011Schema()
		if err != nil {
			return nil, nil, err
		}
		vi, err := validateAgainst(s, d)
		if err != nil {
			return nil, nil, err
		}
		doc = d
		issues = append(issues, di...)
		issues = append(issues, vi...)
	default:
		return nil, nil, fmt.Errorf("unsupported Ossie version %q: supported versions are %q and %q", opts.Version, SpecVersion, Version011)
	}

	var buf bytes.Buffer
	switch opts.Format {
	case "", FormatYAML:
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(doc); err != nil {
			return nil, nil, fmt.Errorf("failed to encode document as YAML: %w", err)
		}
		if err := enc.Close(); err != nil {
			return nil, nil, fmt.Errorf("failed to encode document as YAML: %w", err)
		}
	case FormatJSON:
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		// Expressions often contain <, > and &, which should stay readable.
		enc.SetEscapeHTML(false)
		if err := enc.Encode(doc); err != nil {
			return nil, nil, fmt.Errorf("failed to encode document as JSON: %w", err)
		}
	default:
		return nil, nil, fmt.Errorf("unsupported format %q: supported formats are %q and %q", opts.Format, FormatYAML, FormatJSON)
	}

	SortIssues(issues)
	return buf.Bytes(), issues, nil
}
