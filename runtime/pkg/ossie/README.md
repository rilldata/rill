# `runtime/pkg/ossie`

Package `ossie` reads, validates and models [Apache Ossie (Incubating)](https://github.com/apache/ossie) semantic model documents.
Ossie is an open standard for semantic models: datasets, fields, dimensions, metrics and relationships.
Rill imports Ossie documents into metrics views (`rill semantic import ossie`) and exports metrics views as Ossie documents (`rill semantic export ossie`).

The spec is not released yet. The model follows the development version in `SpecVersion`, at the apache/ossie commit in `SchemaCommit`.
Older documents (0.1.x, 0.2.0.dev0) are normalized into that shape when they are read.

## Files

Shared foundation, used by import and export:

- `ossie.go`: the spec version and well-known dialect and vendor tokens.
- `model.go`: the typed model (`Model`, `Dataset`, `Field`, `Metric`, `Relationship`, `Expression`, `AIContext`, extensions and extended metadata).
  The YAML and JSON tags use the spec's property names, so a `0.3.0.dev0` document decodes into `Model` and encodes back unchanged.
- `schema.go` and `schema/`: the JSON schemas vendored from apache/ossie (with their notices) and `Validate`, which checks a document against the schema of `SpecVersion`. `Write` checks `0.1.1` documents against theirs.
- `issues.go`: `Issue`, the finding type every Ossie feature reports through, with its codes, severities, actions and path helpers.

Import (`rill semantic import ossie`):

- `parse.go`: `Parse` reads YAML or JSON documents of any supported version (0.1.x, 0.2.0.dev0, 0.3.x) and normalizes them into `Model`, with size limits.
- `parse_producer.go`: detects the producer (dbt's own export, the dbt converter) and flags its known defects.
- `sqltoken.go`: a minimal quote-aware SQL lexer (`Tokenize`) and `SplitSource`, which only accepts plain table references.

Export (`rill semantic export ossie`):

- `write*.go`: encoding `Model` as `0.3.0.dev0` or `0.1.1` documents, and mapping Rill metrics views to it.

The import conversion from Ossie to Rill metrics views lives in `runtime/semanticimport`.

## Issues

Every element of an input document ends up in a report as an `Issue` with an action:
`kept`, `approximated`, `lost` or `refused`.
Elements that map cleanly are reported too (code `MAPPED`, severity `info`), so a report accounts for the whole document.
Codes are stable because users allow-list them in CI; add new codes rather than renaming existing ones.

Issue paths name elements by their `name`, such as `datasets[orders].fields[amount].expression`, and use indexes only for unnamed elements.

## Tests

`testdata/apache-ossie/` holds documents copied unchanged from apache/ossie at the pinned commit:
the spec's `examples/` (semantic models, ontologies and mappings) and the portability ladder in `compliance/portability/`.
They are licensed under the Apache License 2.0; their notice is in `testdata/apache-ossie/NOTICE`.
To update them, copy the files from a new pinned commit with `git show <sha>:<path>` and update `SchemaCommit`.
