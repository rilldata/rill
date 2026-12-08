---
description: Detailed instructions and examples for developing notification templates in Rill, which set the brand, wording and sender name of report and alert emails
---

# Instructions for developing a notification template in Rill

## Introduction

Notification templates are resources that design the emails that scheduled reports and alerts send.
A template sets the brand (logo, colors and footer), the wording (subject, title, body and button labels) and the sender's display name and reply-to address.
One template covers every kind of report (data exports, PDFs of canvas dashboards and analyses by the AI) and every alert email (triggered, recovered and failed).

Templates are lightweight resources with no reconciliation cost: saving one checks it, and the reports and alerts that use it send their next emails with it.
A template with errors keeps sending its last valid version.

Rill always adds the data (the alert's rows, the AI's summary, the export's link or attachment) and an unsubscribe line below the footer; templates can't remove them.
Emails are sent from Rill's address; a template changes the sender's display name and the reply-to address, not the address itself.

## When to create one

Create a notification template when the user wants report or alert emails to carry their brand or their wording, for example because they send reports to their own clients.
One template serves every report kind and alert state. Create another only for a different audience, language or brand, never for a small wording difference: branch on the variables instead (see the examples).

## How reports and alerts use a template

- `rill.yaml` sets the default template of each kind; reports and alerts without a template of their own use it:
  ```yaml
  reports:
    notify:
      template: acme
  alerts:
    notify:
      template: acme_internal
  ```
- A report or alert file picks its own with `notify.template: <name>`, and the report and alert dialogs in Rill Cloud let people pick one.
- Without a default or a template of its own, a report or alert uses Rill's standard design.
- A template only serves the kinds in its `applies_to`.

## Rules

- Put the file in `notification_templates/<name>.yaml` with `type: notification_template`. The template's name is its file name without the extension.
- Only use the variables and functions listed below. Unknown variables are errors, and copy can't read project variables (`.env`).
- Never set or change `reports.notify.template` or `alerts.notify.template` in `rill.yaml` unless the user asked for it in so many words. Changing a default changes the emails of every report or alert that doesn't pick its own template, so tell the user how many reports and alerts use the current default and Rill's standard design (your context lists the counts), and leave the change to them.
- Prefer `brand.theme` over hex colors, so emails match the project's dashboards. Always set `brand.logo_alt` when there's a logo.
- Only use the logo files, addresses and names the user gives you or that are in the project. Never invent a logo, a legal name or a postal address: leave the key out and tell the user what to add.
- Keep subjects under 60 characters with sample values. Start alert subjects with the state, so people can tell a recovery from a new alert in their inbox.
- Templates for reports that go to clients need a footer with the company's legal name, postal address and a support contact.
- Leave out keys whose default is fine. Copy you leave out uses Rill's standard copy, in the template's brand.
- When translating, translate every copy key (subject, title, body and buttons of each kind the template applies to), since keys you leave out stay in English. Keep the variables and template syntax unchanged, and use a date layout of the language.
- Never put secrets in a template.
- After writing the file, call `preview_notification_template` with the template's name, read the subjects and text of every email, and fix every error and warning before finishing.

## Format

Every key except `type` is optional.

```yaml
type: notification_template

# Shown in the report and alert dialogs
display_name: Acme Media
description: Client-facing design

# Kinds of notifications the template serves: reports, alerts or both (the default)
applies_to: [reports, alerts]

sender:
  # Display name of the sender; the address stays Rill's
  from_name: Acme Analytics
  # Address that replies go to
  reply_to: support@acme.com

brand:
  # A theme of the project; its primary color styles buttons, links and table headers
  theme: acme
  # A PNG, JPG or GIF project file of at most 200 KB, or an https:// URL; emails show it at most 160 × 48 px, so supply about 320 × 96 px
  logo: public/acme-logo.png
  logo_alt: Acme Media
  logo_link: https://acme.com
  # Hex colors; primary overrides the theme's primary color, header is the background behind the logo
  colors:
    primary: "#0F766E"
    header: "#0B3B36"
    background: "#F5F7F7"
    text: "#1F2933"
  # Markdown, at most 1,000 characters
  footer: |
    Acme Media, Inc. · 500 Market St, San Francisco, CA 94105
    [Contact support](mailto:support@acme.com)

# Copy of report emails; these are Rill's standard values
report:
  subject: "{{ .report.name }} · {{ .run_date }}"
  title: "{{ .report.name }}"
  # Markdown, at most 4,000 characters
  body: "Your report for **{{ .run_date }}** is ready."
  buttons:
    open: '{{ if eq .report.type "ai" }}View full analysis{{ else }}Open in browser{{ end }}'
    download: "Download {{ .report.format }} file"

# Copy of alert emails; alerts have no download button
alert:
  subject: "{{ if .alert.recovered }}Recovered: {{ else if .alert.failed }}Error: {{ end }}{{ .alert.name }}"
  title: "{{ .alert.name }}"
  body: '{{ if .alert.recovered }}The alert recovered on **{{ date "January 2, 2006 at 15:04 MST" .run_time }}**.{{ else if .alert.failed }}The alert failed to evaluate on **{{ date "January 2, 2006 at 15:04 MST" .run_time }}**.{{ else }}Your alert triggered on **{{ date "January 2, 2006 at 15:04 MST" .run_time }}**.{{ end }}'
  buttons:
    open: "{{ if .alert.ai }}View full analysis{{ else }}Open in browser{{ end }}"
```

Quote copy that starts with `{{` or contains `: `, so it stays valid YAML.

### Variables

Copy is a Go template. Every email has:
- `.dashboard.name`: display name of the dashboard the report or alert is about
- `.run_date`: date of the run in the report's or alert's time zone, like "March 3, 2025"
- `.run_time`: time of the run, for the `date` function
- `.recipient.email`, `.recipient.name`: the person the email goes to (Rill doesn't fill in the name yet, so always use it with `default`)
- `.owner.name`, `.owner.email`: the person who scheduled the report or alert (Rill doesn't fill these in yet, so they're empty)
- `.project.name`: display name of the project

Report emails also have:
- `.report.name`: display name of the report
- `.report.type`: `export` (a data export), `pdf` (a PDF of a canvas dashboard) or `ai` (an analysis by the AI)
- `.report.format`: `CSV`, `Excel`, `Parquet` or `PDF`; empty for AI reports
- `.report.attached`: true if the export is attached to the email. Rill's standard body says so, so a body of your own should too, for example `{{ if .report.attached }} The {{ .report.format }} file is attached.{{ end }}`

Alert emails also have:
- `.alert.name`: display name of the alert
- `.alert.triggered`, `.alert.recovered`, `.alert.failed`: the alert's state (`failed` means its check errored)
- `.alert.ai`: true for alerts that the AI checks

### Functions

- `date LAYOUT TIME` formats a time with a Go layout, for example `{{ date "02.01.2006" .run_time }}` or `{{ date "Mon, Jan 2" .run_time }}`
- `upper`, `lower`, `title`, `trim`, `trunc N`, `replace OLD NEW`, `contains`, `default VALUE`

### Markdown

`body` and `brand.footer` take a Markdown subset: `**bold**`, `_italics_`, `[links](https://example.com)` (http, https and mailto), paragraphs separated by blank lines, line breaks, and bullet lists with lines that start with `- `.
Everything else, including HTML, shows as text. Variable values are escaped, so a report name can't add formatting.

## Examples

A client-facing template in the project's theme, for reports and alerts:

```yaml
type: notification_template
display_name: Acme Media
description: Client-facing design
sender:
  from_name: Acme Analytics
  reply_to: support@acme.com
brand:
  theme: acme
  logo: public/acme-logo.png
  logo_alt: Acme Media
  logo_link: https://acme.com
  footer: |
    Acme Media, Inc. · 500 Market St, San Francisco, CA 94105
    Questions? [support@acme.com](mailto:support@acme.com)
report:
  subject: "{{ .report.name }} · {{ date \"Jan 2\" .run_time }}"
  buttons:
    open: '{{ if eq .report.type "ai" }}Read the full analysis{{ else }}View in Acme Analytics{{ end }}'
```

A plain template for internal alerts, with the state in brackets and Rill's standard body:

```yaml
type: notification_template
display_name: Acme internal alerts
applies_to: [alerts]
sender:
  from_name: Acme Data Team
brand:
  theme: acme
alert:
  subject: "[{{ if .alert.recovered }}Resolved{{ else if .alert.failed }}Error{{ else }}Alert{{ end }}] {{ .alert.name }}"
  buttons:
    open: Open dashboard
```

The same brand in German, with every copy key translated and a German date layout:

```yaml
type: notification_template
display_name: Acme Media (Deutsch)
applies_to: [reports]
sender:
  from_name: Acme Analytics
brand:
  theme: acme
  logo: public/acme-logo.png
  logo_alt: Acme Media
  footer: |
    Acme Media GmbH · Friedrichstraße 68, 10117 Berlin
    [Datenschutz](https://acme.com/de/datenschutz)
report:
  subject: "{{ .report.name }} · {{ date \"02.01.2006\" .run_time }}"
  title: "{{ .report.name }}"
  body: "Ihr Bericht **{{ .report.name }}** vom {{ date \"02.01.2006\" .run_time }} ist fertig."
  buttons:
    open: '{{ if eq .report.type "ai" }}Vollständige Analyse lesen{{ else }}In Acme Analytics öffnen{{ end }}'
    download: "{{ .report.format }}-Datei herunterladen"
```

## Common errors

- `unknown variable ".report.title" in report copy`: only use the variables listed above; the error lists the ones that are available.
- `copy can't use project variables (".env.…")`: copy can't read `.env`; write the value in the template.
- `logos must be PNG, JPG or GIF files`: Gmail and Outlook don't show SVG logos. Ask the user for a PNG.
- `the logo is … KB; logos can be at most 200 KB`: ask the user for a smaller file.
- `theme "…" not found (set in "brand.theme")`: use the name of a theme file in the project, or set `brand.colors.primary` instead.
- `invalid color "…": must be a hex color such as "#0F766E"`: colors in `brand.colors` are hex colors.
- `"report.body" is … characters; it can be at most 4000`: shorten the body.

## Reference documentation

Here is a full JSON schema for the notification template syntax:

```
{% json_schema_for_resource "notification_template" %}
```
