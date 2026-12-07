---
note: GENERATED. DO NOT EDIT.
title: rill chat
---
## rill chat

Chat with the Rill AI

```
rill chat [<project-name>] [flags]
```

### Flags

```
      --project string   Project name
      --path string      Project directory (default ".")
      --branch string    Target deployment by Git branch (default: primary deployment)
      --local            Target locally running Rill
      --model string     Model to answer with, from the models the project's AI connector offers (default: the connector's model)
      --effort string    How much the model reasons before answering: none, minimal, low, medium, high, xhigh or max, depending on the model (default: the model's default)
```

### Global flags

```
      --api-token string   Token for authenticating with the cloud API
      --format string      Output format (options: "human", "json", "csv") (default "human")
  -h, --help               Print usage
      --interactive        Prompt for missing required parameters (default true)
```

### SEE ALSO

* [rill](cli.md)	 - A CLI for Rill

