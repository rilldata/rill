---
note: GENERATED. DO NOT EDIT.
title: rill import ossie
---
## rill import ossie

Generate metrics views from an Apache Ossie document (preview)

### Synopsis

Generate Rill metrics views from an Apache Ossie semantic model document (YAML or JSON).
Ossie 0.1.x, 0.2.0.dev0 and 0.3.x documents are supported.
This command is in preview until Ossie 0.3.0 is released.

Each dataset becomes one metrics view in --out, a directory relative to the project (by default metrics/ossie/ followed by the semantic model's name).
Every element of the document is reported as kept, approximated, lost or refused; --report writes the full report as JSON.
The command runs offline. Run "rill validate" afterwards to check the generated expressions against your data.

Generated files start with a "Code generated" header.
Running the command again updates them and deletes the ones the semantic model no longer generates.
Other files at the same paths are conflicts, handled by --on-conflict.
Name the document *.ossie.yaml to keep it in the project: the parser skips such files.

Exit codes:
  0  The import is clean.
  1  The document has errors, lost or refused elements whose codes are not in --allow (any warning with --strict),
     conflicts, or, with --check, generated files that differ from the project. Files are still written unless --check is set or there are conflicts.
  2  Usage errors, such as an unknown flag, a missing document or an unknown connector.

```
rill import ossie <file> [flags]
```

### Examples

```
  # Generate metrics views in metrics/ossie/<semantic model>/
  rill import ossie sales.ossie.yaml

  # Target a Snowflake connector and keep the full report
  rill import ossie sales.ossie.yaml --connector snowflake --report ossie-report.json

  # In CI: fail if the generated files are out of date
  rill import ossie sales.ossie.yaml --check
```

### Flags

```
      --allow strings           Issue codes that never fail the import (comma-separated)
      --check                   Write nothing; exit 1 if any generated file would change or be deleted
      --connector string        Connector of the generated metrics views (default: the project's OLAP connector)
      --model string            Semantic model to import, when the document has several
      --on-conflict string      What to do with existing files that were not generated from this semantic model: fail, replace or skip (default "fail")
      --out string              Output directory, relative to the project (default: metrics/ossie/<semantic model>)
      --path string             Project directory (default ".")
      --prefix string           Prefix for the names of the generated metrics views
      --report string           Write the full issue report as JSON to this file ("-" for stdout, with the summary on stderr)
      --source-dialect string   Dialect of expressions labelled ANSI_SQL, for producers that mislabel warehouse SQL (e.g. SNOWFLAKE)
      --strict                  Fail on any warning
      --timeseries string       Field to use as the time dimension of every metrics view that has it
```

### Global flags

```
      --api-token string   Token for authenticating with the cloud API
      --format string      Output format (options: "human", "json", "csv") (default "human")
  -h, --help               Print usage
      --interactive        Prompt for missing required parameters (default true)
```

### SEE ALSO

* [rill import](import.md)	 - Generate metrics views from semantic models defined in other tools (preview)

