---
title: SMTP
description: Send report and alert emails from your own domain through your SMTP server
sidebar_label: SMTP
sidebar_position: 50
---

<!-- WARNING: There are links to this page in source code. If you move it, find and replace the links and consider adding a redirect in docusaurus.config.js. -->

By default, Rill sends report and alert emails from its own address. An SMTP connector sends them through your own email service instead, such as SendGrid, Amazon SES, Postmark, Mailgun, Google Workspace, Microsoft 365, or any other SMTP server, so recipients see your address and your domain.

## Create an SMTP connector

In Rill Developer, click **Add**, then **More**, then **Email connector**. Pick your provider to fill in its host, port and encryption, enter your credentials and the address to send from, and use **Send test** to check them before you save. Rill writes the password to `.env`, and the connector file references it.

You can also create the connector file yourself, for example `connectors/acme_smtp.yaml`:

```yaml
type: connector
driver: smtp

host: smtp.sendgrid.net
port: 587
username: apikey
password: "{{ .env.ACME_SMTP_PASSWORD }}"

from: reports@acme.com
from_name: Acme Analytics # Defaults to "Rill"
```

And add the password to your project's `.env` file:

```bash
ACME_SMTP_PASSWORD=<your API key or password>
```

For all properties, see the [SMTP connector reference](/reference/project-files/connectors#smtp).

## Send report and alert emails through it

An SMTP connector does nothing until the project names it. Set `email_connector` in `rill.yaml` to send every report and alert email of the project through it:

```yaml
email_connector: acme_smtp
```

The **Send all report and alert emails through this connector** option of the Rill Developer dialog sets it for you. Slack notifications are not affected.

If the SMTP server doesn't accept an email, Rill does not send it through its own address instead. The report or alert page shows which connector failed and why, and its run history shows the result of each channel. Once the problem is fixed, use **Run now** to send a report again; an alert sends its email again at its next check if it is still triggered.

## Provider settings

| Provider | Host | Port | Username | Password |
| --- | --- | --- | --- | --- |
| SendGrid | `smtp.sendgrid.net` | 587 | `apikey` | API key |
| Amazon SES | `email-smtp.<region>.amazonaws.com` | 587 | SMTP username | SMTP password |
| Postmark | `smtp.postmarkapp.com` | 587 | Server API token | Server API token |
| Mailgun | `smtp.mailgun.org` | 587 | SMTP login, such as `postmaster@mg.example.com` | Password of the SMTP login |
| Google Workspace | `smtp.gmail.com` | 587 | Address of the mailbox | App password of the mailbox |
| Microsoft 365 | `smtp.office365.com` | 587 | Address of the mailbox | Password of the mailbox |

- Amazon SES needs SMTP credentials, which you create in the SES console; AWS access keys don't work.
- Microsoft 365 needs SMTP AUTH turned on for the mailbox.
- Port 587 uses STARTTLS and port 465 uses TLS. Set `tls_mode` to `starttls` or `tls` if your server differs.

## Check deliverability

**Send test**, in the dialog or in the side panel of an SMTP connector file, sends a test email and shows:

- The server's answer and how long it took, or the step that failed: connecting, encrypting the connection, logging in, or a refused sender or recipient address.
- Whether the SPF record of the From address's domain includes your provider.
- The DMARC policy of that domain.

DKIM is set up in your provider's sender authentication, and Rill can't check it. If test emails land in spam, start there.

The side panel also shows whether Rill can connect to the server, and whether the project sends its report and alert emails through the connector.

## Deploy to Rill Cloud

Rill Cloud only connects to SMTP servers on public addresses, so a server on `localhost` or a private network works in Rill Developer but not in Rill Cloud.

Rill Cloud needs the SMTP password too. Push your `.env` with `rill env push`, or set the variable directly:

```bash
rill env set ACME_SMTP_PASSWORD <your API key or password>
```

For details on pushing and pulling credentials between environments, see [Configure Local Credentials](/developers/build/connectors/credentials#rill-env-push).
