---
note: GENERATED. DO NOT EDIT.
title: rill semantic export ossie
---
## rill semantic export ossie

Export metrics views as an Ossie semantic model (preview)

### Synopsis

Export metrics views as an Apache Ossie (Incubating) semantic model document (preview).

Each metrics view becomes one dataset of the document.
Settings that Ossie cannot express are kept in a versioned RILL extension, and security policies are never exported.
Every export is validated against the Ossie schema of the requested version.

The document goes to stdout as YAML, or to the file set with -o, as JSON if its name ends in .json.
The command reports what it could not map exactly and exits with an error if anything is reported as an error.
Use --strict to fail on any warning, and --format json to print the full report as JSON on stdout, which requires -o.


```
rill semantic export ossie [<project>] [flags]
```

### Examples

```
  # Export every metrics view of a Rill Cloud project
  rill semantic export ossie my-project -o sales.ossie.yaml

  # Export one metrics view of a locally running project as Ossie 0.1.1, for Snowflake
  rill semantic export ossie --local --metrics-view orders --ossie-version 0.1.1 -o orders.ossie.yaml

  # Export as JSON and keep the full report
  rill semantic export ossie --local -o sales.ossie.json --format json > ossie-report.json
```

### Flags

```
      --branch string          Target deployment by Git branch (default: primary deployment)
      --local                  Target local runtime instead of Rill Cloud
      --metrics-view strings   Metrics view to export; repeat for several (default: all valid metrics views)
      --name string            Name of the semantic model (default: the metrics view's name when --metrics-view names one, the project's name otherwise)
      --org string             Organization Name
      --ossie-version string   Ossie version of the document: 0.3.0.dev0 or 0.1.1 (default "0.3.0.dev0")
  -o, --output string          File to write the document to, as JSON if it ends in .json and as YAML otherwise (default: stdout, as YAML)
      --path string            Project directory (default ".")
      --project string         Project name
      --strict                 Fail on any warning
```

### Global flags

```
      --api-token string   Token for authenticating with the cloud API
      --format string      Output format (options: "human", "json", "csv") (default "human")
  -h, --help               Print usage
      --interactive        Prompt for missing required parameters (default true)
```

### SEE ALSO

* [rill semantic export](export.md)	 - Export metrics views as semantic models for other tools

