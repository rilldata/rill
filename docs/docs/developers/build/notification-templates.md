---
title: Notification Templates
description: Brand the emails of scheduled reports and alerts with your logo, colors, wording and sender name
sidebar_label: Notification Templates
sidebar_position: 47
---

## Overview

Notification templates set the design and wording of the emails that [scheduled reports](/guide/reports/exports) and [alerts](/developers/build/alerts) send: the logo, colors and footer, the subject, title, body and button labels, and the sender's display name and reply-to address.
Use them when reports and alerts should carry your brand instead of Rill's, for example because you send them to your own clients or from an [embedded dashboard](/developers/embed/iframe#brand-report-and-alert-emails).

One template covers every kind of report (data exports, PDFs of canvas dashboards and analyses by the AI) and every alert email (triggered, recovered and failed).
Rill always adds the content itself, such as the attached file, the AI's summary or the alert's rows, and an unsubscribe line below your footer.

:::note Sender address
Emails are sent from Rill's address, or from the [SMTP connector](/developers/build/connectors/services/smtp) named by `email_connector` in rill.yaml. A template changes the sender's display name and where replies go, not the address itself.
:::

## Create a template

A template is a YAML file with `type: notification_template`; `notification_templates/` is the convention, and the template's name is the file name.
In Rill Developer, select **Add › Notification template** to create one with every key listed and the optional ones commented out.

This template styles emails with the project's `acme` [theme](/developers/build/dashboards/customization#changing-themes--colors), adds a logo and a footer, and sets the sender's name:

```yaml
# notification_templates/acme.yaml
type: notification_template
display_name: Acme Media

sender:
  from_name: Acme Analytics
  reply_to: support@acme.com

brand:
  theme: acme
  logo: public/acme-logo.png
  logo_alt: Acme Media
  footer: |
    Acme Media, Inc. · 500 Market St, San Francisco, CA 94105
    [Contact support](mailto:support@acme.com)
```

Keys you leave out use Rill's standard values, so this template keeps Rill's standard subjects and copy in Acme's design.

- `brand.theme` uses the theme's primary color for buttons, links and table headers. Set `brand.colors` to override it, or to set the header, background and text colors.
- `brand.logo` is a PNG, JPG or GIF file in the project of at most 200 KB, which Rill embeds in the email, or an `https://` URL. Emails show it at most 160 × 48 px, so supply it at about 320 × 96 px for sharp screens.

Opening the file shows a preview next to the YAML, with a tab for each email the template produces: **Report**, **Alert**, **Recovered** and **Error**.
**Sample** renders the preview with the values of one of the project's reports or alerts instead of sample values.
In [Rill Cloud's editor](/developers/deploy/cloud-editing), **Send test** sends the selected email to you.

## Use a template

### Project defaults

Set the default template of reports and alerts in `rill.yaml`. Reports and alerts that don't pick their own template use it, including the ones people create in Rill Cloud:

```yaml
# rill.yaml
reports:
  notify:
    template: acme
alerts:
  notify:
    template: acme_internal
```

You can also set them from the template's editor: the button in its header shows what the template is the default for, and its menu saves your choice to `rill.yaml`.

Reports and alerts have separate defaults because they often go to different audiences.
Without a default, they use Rill's standard design.
If a default names a template that doesn't exist or doesn't apply to its kind, `rill.yaml` shows a warning and those reports or alerts use Rill's standard design.

Changing a default changes the emails of every report or alert that doesn't pick its own template, so preview each email before you set it.

### A template for one report or alert

A report or alert file picks its own template with `notify.template`:

```yaml
# reports/weekly_spend.yaml
type: report
display_name: Weekly spend
# ...
notify:
  template: acme_internal
  email:
    recipients: [ops@acme.com]
```

When a project has templates, the report and alert dialogs in Rill Cloud have a **Template** field with the project default preselected, a **Preview email** button, and **Send me a test**.
A template only appears there for the kinds in its `applies_to`, which defaults to both:

```yaml
type: notification_template
display_name: Acme internal alerts
applies_to: [alerts]
```

If the template a report or alert names is deleted, has no valid version, or doesn't apply to its kind, its emails use the project's default template or Rill's standard design, and the run records a warning.

## Write the copy

The `report` and `alert` keys set the copy of each kind of email. Copy is a Go template that Rill renders for each recipient when it sends the email:

```yaml
report:
  subject: "{{ .report.name }} · {{ .run_date }}"
  title: "{{ .report.name }}"
  body: "Your **{{ .report.name }}** report for {{ .run_date }} is ready."
  buttons:
    open: View in Acme Analytics
    download: "Download {{ .report.format }}"

alert:
  subject: "{{ if .alert.recovered }}Resolved: {{ else if .alert.failed }}Error: {{ end }}{{ .alert.name }}"
  buttons:
    open: Investigate in Acme Analytics
```

Quote copy that starts with `{{` or contains `: ` so it stays valid YAML.
Alerts have no download button, and Rill only shows the buttons that have a link for the recipient.

### Variables

| Variable | In | Value |
|---|---|---|
| `.report.name` | Reports | The report's name |
| `.report.type` | Reports | `export` (a data export), `pdf` (a PDF of a canvas dashboard) or `ai` (an analysis by the AI) |
| `.report.format` | Reports | `CSV`, `Excel`, `Parquet` or `PDF`; empty for AI reports |
| `.report.attached` | Reports | Whether the file is attached to the email. Rill's standard body says so; mention it in your own body with `{{ if .report.attached }}…{{ end }}` |
| `.alert.name` | Alerts | The alert's name |
| `.alert.triggered`, `.alert.recovered`, `.alert.failed` | Alerts | The alert's state; `failed` means its check errored |
| `.alert.ai` | Alerts | True for alerts the AI checks |
| `.dashboard.name` | Both | Display name of the dashboard the email opens |
| `.run_date` | Both | The run's date, such as "December 1, 2026", in the report's or alert's time zone |
| `.run_time` | Both | The run's time, for the `date` function |
| `.recipient.email`, `.recipient.name` | Both | The person the email goes to. Rill doesn't fill in the name yet, so use it with `default` |
| `.owner.name`, `.owner.email` | Both | The person who created the report or alert. Rill doesn't fill these in yet, so they're empty |
| `.project.name` | Both | The project's display name |

An unknown variable is an error. Copy can't read [project variables](/developers/build/project-configuration#variable-management).

### Functions

Copy can use Go's template actions, such as `if`, `else`, `eq`, `and`, `or`, `not` and `printf`, and these functions:

| Function | Example |
|---|---|
| `date` | `{{ date "Jan 2" .run_time }}` formats a time with a [Go layout](https://pkg.go.dev/time#pkg-constants) |
| `upper`, `lower`, `title` | `{{ upper .report.format }}` |
| `trunc` | `{{ trunc 40 .report.name }}` |
| `default` | `{{ default "there" .recipient.name }}` |
| `trim`, `replace`, `contains` | `{{ replace "_" " " .alert.name }}` |

Branch on the variables instead of creating a template for a small difference. For example, one template can label the open button of AI reports differently:

```yaml
report:
  buttons:
    open: '{{ if eq .report.type "ai" }}Read the full analysis{{ else }}View in Acme Analytics{{ end }}'
```

### Markdown

`body` and `brand.footer` support a Markdown subset: `**bold**`, `_italics_`, `[links](https://example.com)` with `http`, `https` and `mailto` links, paragraphs separated by blank lines, line breaks, and bullet lists of lines that start with `- `.
Everything else, including HTML, shows as plain text. Values such as report names are escaped, so they can't add formatting.
Subjects, titles and button labels are plain text.

### Other languages

Create one template per language and translate every copy key of the kinds it applies to, since keys you leave out use Rill's standard English copy.
Use a date layout of the language, for example `{{ date "02.01.2006" .run_time }}` for German.
Rill always writes the unsubscribe line in English, as well as the note it adds when a file is too large to attach.

## Errors and warnings

Rill checks a template when you save it: copy is compiled against the variables of its kind, the logo is loaded and measured, and the theme must exist.
Errors show in the editor and the project's status. **A template with errors keeps sending its last valid version**, so a typo never stops delivery.

Warnings flag what doesn't follow the [guidelines](#guidelines) without blocking:
- a subject longer than 60 characters with sample values
- text or buttons with less than 4.5:1 contrast against their background
- a template for reports without a footer
- a logo without `logo_alt`
- a logo wider than 600 px

## Limits

| Item | Limit |
|---|---|
| Rendered subject | Cut at 150 characters with "…"; aim for 60 |
| Title, button label | 120 and 40 characters shown |
| `body`, `brand.footer` | 4,000 and 1,000 characters before rendering |
| Logo | PNG, JPG or GIF, at most 200 KB |
| Colors | Hex values, such as `"#0F766E"` |

## Guidelines

### Writing

- Keep subjects under 60 characters and include the date for reports. Phones cut longer subjects.
- Start alert subjects with the state, such as "Resolved:" or "[Alert]", so people can triage from their inbox.
- Write one to three short sentences in the body. The data is in the attachment, the summary or the dashboard.
- Start button labels with a verb and name the destination: "View in Acme Analytics", not "Click here".
- Keep personal data and internal jargon out of copy that goes to clients.

### Trust and compliance

- Give templates for client-facing reports a footer with your company's legal name, postal address and a support contact.
- Set `sender.reply_to` to an address someone reads.

### Design

- Use the project's theme with `brand.theme`, so emails match your dashboards.
- Set `brand.colors.header` when the logo is white or transparent. Some email clients switch to dark mode, where a transparent logo can disappear.
- Always set `brand.logo_alt`. Many email clients block images until the reader allows them.
- Emails use a system font stack, since web fonts aren't reliable in email clients.

### Before making a template the default

- Check every tab of the preview, with sample values and with your own reports and alerts.
- Send tests to a Gmail and an Outlook address. Outlook renders HTML differently from browsers.
- Check how many reports and alerts use the current default, since they all change.

## Reference

See the [notification template YAML reference](/reference/project-files/notification-templates) for every property, and the [`rill.yaml` reference](/reference/project-files/rill-yaml) for the `reports` and `alerts` defaults.
