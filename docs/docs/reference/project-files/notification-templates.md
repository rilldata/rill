---
note: GENERATED. DO NOT EDIT.
title: Notification Template YAML
sidebar_position: 41
---

Notification templates set the design, wording and sender name of report and alert emails, so they carry your brand instead of Rill's.
Create a YAML file with `type: notification_template` anywhere in your project; `notification_templates/` is the convention.
Reports and alerts pick a template with `notify.template`, and `rill.yaml` can set a default for each with `reports.notify.template` and `alerts.notify.template`.

Copy keys (`subject`, `title`, `body`, `buttons`, `footer` and `slack`) are Go templates resolved for each recipient when a notification is sent.
They can use these variables:

| Variable | In | Value |
|---|---|---|
| `.report.name` | Reports | The report's title |
| `.report.type` | Reports | `export`, `pdf` or `ai` |
| `.report.format`, `.report.attached` | Reports | `CSV`, `Excel`, `Parquet` or `PDF`; whether the file is attached |
| `.alert.name` | Alerts | The alert's name |
| `.alert.triggered`, `.alert.recovered`, `.alert.failed` | Alerts | Which notification this is |
| `.alert.ai` | Alerts | True for AI alerts |
| `.dashboard.name` | Both | Display name of the dashboard the notification opens |
| `.run_date`, `.run_time` | Both | The run date, such as "December 1, 2026", and the run time for `date`, in the report's or alert's time zone |
| `.message` | Both | Reserved for a note from the person who scheduled the report or alert; empty for now |
| `.channel` | Both | `email`, since Slack posts don't use templates yet |
| `.recipient.email`, `.recipient.name` | Both | The recipient, for emails; the name isn't filled in yet |
| `.owner.name`, `.owner.email` | Both | Who created the report or alert; not filled in yet |
| `.project.name` | Both | The project's display name |

Copy can use the functions `date`, `upper`, `lower`, `title`, `trunc`, `default`, `trim`, `replace` and `contains`, and Go's built-in template functions such as `if`, `eq` and `printf`.
Unknown variables, project variables (`.env`) and the full template data (`.`) are errors.
`body` and `footer` support a Markdown subset: `**bold**`, `_italics_`, `[links](https://example.com)`, paragraphs, line breaks and `- ` bullet lists.

A template with errors keeps sending with its last valid version until the errors are fixed.


## Properties

### `type`

_[string]_ - Refers to the resource type and must be `notification_template` _(required)_

### `display_name`

_[string]_ - Name of the template shown in the report and alert dialogs. Defaults to a name derived from the file name.

### `description`

_[string]_ - Description shown in the report and alert dialogs.

### `applies_to`

_[array of string]_ - Kinds of notifications the template can be used for. Defaults to both.

### `sender`

_[object]_ - Sender of the emails.

  - **`connector`** - _[string]_ - Reserved for choosing an SMTP connector per template. Not used yet; emails are sent through the `email_connector` set in rill.yaml, or else from Rill's address.

  - **`from_name`** - _[string]_ - Sender name of the emails.

  - **`reply_to`** - _[string]_ - Address that replies go to.

### `brand`

_[object]_ - Design of the emails. Slack posts don't use it.

  - **`logo`** - _[string]_ - Logo shown in the email header, as a PNG, JPG or GIF project file of at most 200 KB (embedded in the email), or an https:// URL. It's shown at most 160 × 48 px; supply it at twice that size for sharp screens.

  - **`logo_alt`** - _[string]_ - Alt text of the logo, shown by email clients that block images.

  - **`logo_link`** - _[string]_ - Link opened by clicking the logo.

  - **`theme`** - _[string]_ - Name of a theme whose primary color styles buttons, links and tables.

  - **`colors`** - _[object]_ - Hex colors, such as `"#0F766E"`. They override the theme.

    - **`primary`** - _[string]_ - Color of buttons, links and table headers.

    - **`header`** - _[string]_ - Background color behind the logo.

    - **`background`** - _[string]_ - Background color of the email.

    - **`text`** - _[string]_ - Color of the text.

  - **`footer`** - _[string]_ - Footer in the Markdown subset, such as your company's legal name, postal address and support contact. At most 1,000 characters. An unsubscribe line is always added below it.

### `report`

_[object]_ - Copy for report emails. Keys you leave out use Rill's standard copy.

  - **`subject`** - _[string]_ - Subject line of report emails. Plain text; the rendered subject is cut at 150 characters (aim for 60).

  - **`title`** - _[string]_ - Heading of report emails. Plain text. Defaults to the report's name.

  - **`body`** - _[string]_ - Body text of report emails, in the Markdown subset. At most 4,000 characters. Defaults to Rill's standard copy.

  - **`buttons`** - _[object]_ - Labels of the buttons. Plain text; at most 40 characters are shown.

    - **`open`** - _[string]_ - Label of the button that opens the report's dashboard.

    - **`download`** - _[string]_ - Label of the button that downloads the report's file.

### `alert`

_[object]_ - Copy for alert emails, for every state (triggered, recovered and error). Keys you leave out use Rill's standard copy.

  - **`subject`** - _[string]_ - Subject line of alert emails. Plain text; the rendered subject is cut at 150 characters (aim for 60).

  - **`title`** - _[string]_ - Heading of alert emails. Plain text. Defaults to the alert's name.

  - **`body`** - _[string]_ - Body text of alert emails, in the Markdown subset. At most 4,000 characters. Defaults to Rill's standard copy.

  - **`buttons`** - _[object]_ - Labels of the buttons. Plain text; at most 40 characters are shown.

    - **`open`** - _[string]_ - Label of the button that opens the alert's dashboard.

### `slack`

_[object]_ - Reserved for the wording of Slack posts. Not used yet; Slack posts keep Rill's standard format.

  - **`username`** - _[string]_ - Name of the poster. Needs the Slack app's `chat:write.customize` scope.

  - **`icon_url`** - _[string]_ - Icon of the poster, as an https:// URL. Needs the Slack app's `chat:write.customize` scope.

  - **`subject`** - _[string]_ - First line of Slack posts.

  - **`body`** - _[string]_ - Text of Slack posts.

### `allow_message`

_[boolean]_ - Reserved for whether people who schedule a report or alert with the template can add a message. Not used yet. Defaults to `true`.

## Common Properties

### `name`

_[string]_ - Name is usually inferred from the filename, but can be specified manually.

### `refs`

_[array of string]_ - List of resource references

### `tags`

_[array of string]_ - Tags for organizing and filtering the resource (e.g. on the project dashboards list).

### `metadata`

_[object]_ - User-defined key-value metadata attached to the resource. Rill does not read or write it; it is exposed as-is on the resource's meta over the API for external tooling. Values are strings, with numbers and booleans coerced. Not supported in rill.yaml defaults.

### `dev`

_[object]_ - Overrides any properties in development environment.

### `prod`

_[object]_ - Overrides any properties in production environment.

## Examples

```yaml
# Example: client-facing template for reports and alerts
type: notification_template
display_name: Acme Media
description: Client-facing design
sender:
    from_name: Acme Analytics
    reply_to: support@acme.com
brand:
    logo: public/acme-logo.png
    logo_alt: Acme Media
    logo_link: https://acme.com
    theme: acme
    colors:
        header: "#0F766E"
    footer: |
        Acme Media · 500 Market St, San Francisco, CA
        [Privacy](https://acme.com/privacy) · [Support](mailto:support@acme.com)
report:
    subject: "{{ .report.name }} · {{ .run_date }}"
    body: |
        Your **{{ .report.name }}** report for {{ .run_date }} is ready.
    buttons:
        open: View in Acme Analytics
        download: Download {{ .report.format }}
alert:
    subject: "{{ if .alert.recovered }}Resolved: {{ end }}{{ .alert.name }}"
    buttons:
        open: Investigate in Acme Analytics
```

```yaml
# Example: plain template for internal alerts
type: notification_template
display_name: Acme Media, internal
applies_to: [alerts]
brand:
    theme: acme
alert:
    subject: '[{{ if .alert.recovered }}Resolved{{ else if .alert.failed }}Error{{ else }}Alert{{ end }}] {{ .alert.name }}'
```
