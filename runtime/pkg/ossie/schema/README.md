# Vendored Apache Ossie schema

`ossie-schema.json` is the JSON schema of an Apache Ossie (Incubating) semantic model document,
copied unchanged from `core-spec/ossie-schema.json` in [apache/ossie](https://github.com/apache/ossie)
at commit `9ae04f7554e9f28b4d57f291db048bd29003408f` (2026-12-05), which declares version `0.3.0.dev0`.

It is licensed under the Apache License, Version 2.0 (the same license as Rill, see `LICENSE.md` at the repository root).
`NOTICE` is apache/ossie's notice file at the same commit.

To update it, copy the file from a pinned commit (`git show <sha>:core-spec/ossie-schema.json`),
update the commit in this file and in `SchemaCommit` in `../ossie.go`,
and update the typed model in `../model.go` to match.
