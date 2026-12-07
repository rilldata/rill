# `runtime/pkg/email`

This package contains logic and templates for sending transactional emails. 

## How templating works

We use [MJML](https://mjml.io/) to generate the email layout HTML. The MJML templates are found in the `templates` directory. 

To inject content into the email layout HTML, we use Go's built-in [`html/template`](https://pkg.go.dev/html/template) library.

We currently have just one template:

- `call_to_action.mjml` shows a title, body and button

## Branded report and alert emails

Reports and alerts that use a notification template are sent with `branded_report.mjml` and `branded_alert.mjml` instead of Rill's standard emails.
The layout is fixed: a header with the logo, the title, the body, content blocks rendered by Rill (AI summary, alert rows or reason, attachment notes), buttons, the footer and a line with the unsubscribe link.
The `Template` passed in `ScheduledReport` or `AlertStatus` sets the colors and the copy; the copy is already rendered for the recipient.

- The body and footer use a small Markdown subset rendered by `RenderMarkdown` (`markdown.go`), which escapes everything else, including HTML.
- Branded emails have a plain-text part, and logos from project files are embedded as inline images.
- `generate.sh` warns that the color placeholders such as `{{ .PrimaryColor }}` aren't colors; that's expected.
- `branded_test.go` compares the output with golden files in `testdata/branded`; run it with `-update` after changing a layout.

## Adding/updating an MJML template

1. Add or edit the `.mjml` file in `templates` (we recommend using the [MJML online IDE](https://mjml.io/try-it-live/))
2. Run `./runtime/pkg/email/templates/generate.sh`
3. Add a util function in `email.go` for loading and populating the template

## Senders

A `Sender` delivers composed emails. The runtime and admin service send through one SMTP sender configured with `RILL_RUNTIME_EMAIL_SMTP_*` (or a console sender in development).
Projects can also send report and alert emails through their own SMTP server with an `smtp` connector (`runtime/drivers/smtp`), which uses the same SMTP sender.
`Runtime.EmailClient` picks the sender for a report or alert: the connector named by `email_connector` in rill.yaml, else the runtime's sender.
It doesn't fall back to the runtime's sender when the connector fails, and `Client.WithSender` reuses the parsed templates for the connector's sender.

`SMTPOptions.TLSMode` sets how the connection is encrypted: required STARTTLS, implicit TLS, none (local test servers only), or STARTTLS when the server offers it (the default, used by Rill's own sender).
Send errors are returned as `*SMTPError`, which names the step of the SMTP conversation that failed (connect, TLS, login, sender, recipient or data).
`MaybeDelivered` tells from the step whether a failed email may have reached the server anyway, so a cancelled report or alert isn't retried after it may have sent emails.

## Domain checks

`CheckDMARC` looks up the DMARC record of a From domain for the runtime's `SendTestEmail` API.
SPF and DKIM aren't checked: SPF applies to the envelope sender's domain, which providers such as SES, SendGrid and Postmark set to their own, and DKIM's selector is provider-specific.
The receiving server's verdict is in the test email's `Authentication-Results` header.
