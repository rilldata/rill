# Vendored Apache Ossie schemas

`ossie-schema.json` is the JSON schema of an Apache Ossie (Incubating) semantic model document,
copied unchanged from `core-spec/ossie-schema.json` in [apache/ossie](https://github.com/apache/ossie)
at the commit in `SchemaCommit` (`../ossie.go`), which declares the version in `SpecVersion`.
`NOTICE` is apache/ossie's notice file at the same commit.

`ossie-schema-0.1.1.json` is the JSON schema of Ossie 0.1.1 documents (`Version011` in `../write.go`), which exports can be written as.
It is copied unchanged from `core-spec/osi-schema.json` at tag `osi-0.1.1-rc1` (commit `faf581054dcf7964d5fe0ceae7d6f415c8ce32a5`),
when the project was still named Open Semantic Interchange.
`NOTICE-0.1.1` is the notice file at that commit.

Both are licensed under the Apache License, Version 2.0 (the same license as Rill, see `LICENSE.md` at the repository root).

To update `ossie-schema.json`, copy the file from a pinned commit (`git show <sha>:core-spec/ossie-schema.json`),
update `SchemaCommit` in `../ossie.go`,
and update the typed model in `../model.go` to match.
