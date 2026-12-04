import type { MultiStepFormSchema } from "./types";

// SMTP connectors send report and alert emails through a project's own mail server.
// They're added from AddEmailConnectorDialog, not the add-data modal.
export const smtpSchema: MultiStepFormSchema = {
  $schema: "http://json-schema.org/draft-07/schema#",
  type: "object",
  title: "SMTP",
  "x-category": "email",
  properties: {
    host: {
      type: "string",
      title: "Host",
      description: "Host name of the SMTP server",
      "x-placeholder": "smtp.sendgrid.net",
    },
    port: {
      type: "number",
      title: "Port",
      default: 587,
    },
    tls_mode: {
      type: "string",
      title: "Encryption",
      enum: ["starttls", "tls"],
      "x-enum-labels": ["STARTTLS", "TLS"],
      default: "starttls",
      "x-display": "radio",
    },
    username: {
      type: "string",
      title: "Username",
    },
    password: {
      type: "string",
      title: "Password",
      description: "Password or API key, saved to .env",
      "x-secret": true,
    },
    from: {
      type: "string",
      title: "From address",
      "x-placeholder": "reports@example.com",
    },
    from_name: {
      type: "string",
      title: "From name",
    },
  },
  required: ["host", "from", "from_name"],
};
