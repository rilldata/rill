---
note: GENERATED. DO NOT EDIT.
title: rill org edit
---
## rill org edit

Edit organization details

```
rill org edit [<org-name>] [flags]
```

### Flags

```
      --org string                      Organization name
      --display-name string             Display name
      --description string              Description
      --default-project-role string     Default role for members on new projects (options: admin, editor, viewer, none)
      --billing-email string            Billing email
      --disable-project-domain-access   Stop project admins from adding new email domain access rules; existing rules keep working (set to false to allow new rules again)
      --disable-public-urls             Stop anyone from creating new public URLs in the org's projects; existing public URLs keep working until deleted (set to false to allow them again)
```

### Global flags

```
      --api-token string   Token for authenticating with the cloud API
      --format string      Output format (options: "human", "json", "csv") (default "human")
  -h, --help               Print usage
      --interactive        Prompt for missing required parameters (default true)
```

### SEE ALSO

* [rill org](org.md)	 - Manage organizations

