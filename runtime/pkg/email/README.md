# `runtime/pkg/email`

This package contains logic and templates for sending transactional emails. 

## How templating works

We use [MJML](https://mjml.io/) to generate the email layout HTML. The MJML templates are found in the `templates` directory. 

To inject content into the email layout HTML, we use Go's built-in [`html/template`](https://pkg.go.dev/html/template) library.

We currently have just one template:

- `call_to_action.mjml` shows a title, body and button

## Adding/updating an MJML template

1. Add or edit the `.mjml` file in `templates` (we recommend using the [MJML online IDE](https://mjml.io/try-it-live/))
2. Run `./runtime/pkg/email/templates/generate.sh`
3. Add a util function in `email.go` for loading and populating the template

## Senders

A `Sender` delivers composed emails. The runtime and admin service send through one SMTP sender configured with `RILL_RUNTIME_EMAIL_SMTP_*` (or a console sender in development).
Projects can also send report and alert emails through their own SMTP server with an `smtp` connector (`runtime/drivers/smtp`), which uses the same SMTP sender.
`Runtime.EmailClient` picks the sender for a report or alert: a connector passed by the caller, else the connector named by `email_connector` in rill.yaml, else the runtime's sender.
It doesn't fall back to the runtime's sender when the connector fails, and `Client.WithSender` reuses the parsed templates for the connector's sender.

`SMTPOptions.TLSMode` sets how the connection is encrypted: required STARTTLS, implicit TLS, none (local test servers only), or STARTTLS when the server offers it (the default, used by Rill's own sender).
Send errors are returned as `*SMTPError`, which names the step of the SMTP conversation that failed (connect, TLS, login, sender, recipient or data).

## Domain checks

`CheckSPF` and `CheckDMARC` look up the SPF and DMARC records of a From domain for the runtime's `SendTestEmail` API.
`CheckSPF` follows includes and redirects up to the SPF lookup limit to see whether the domain allows the SMTP provider (`ProviderSPFInclude` maps common providers' hosts to their includes).
DKIM can't be checked because its selector is provider-specific.
