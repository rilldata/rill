import { describe, expect, it } from "vitest";
import { makeTestEnvEditSession } from "@rilldata/web-common/features/env-management/test/test-env-store.ts";
import {
  generateSmtpConnectorYAML,
  replaceEmailConnectorInYAML,
  smtpConnectorProperties,
  type SmtpConnectorValues,
} from "./smtp-connector";

const values: SmtpConnectorValues = {
  host: " smtp.sendgrid.net ",
  port: "587",
  tlsMode: "starttls",
  username: "apikey",
  password: "SG.secret",
  from: "reports@acme.com",
  fromName: "Acme: Analytics",
};

describe("generateSmtpConnectorYAML", () => {
  it("writes the password to .env and quotes values YAML would misread", async () => {
    const { testEnvs, envEditSession } = await makeTestEnvEditSession(
      "acme_smtp",
      undefined,
      {},
      { ACME_SMTP_PASSWORD: "taken" },
    );
    const yaml = generateSmtpConnectorYAML(values, envEditSession);
    expect(yaml).toBe(`# Connector YAML
# Reference documentation: https://docs.rilldata.com/developers/build/connectors/services/smtp

type: connector

driver: smtp
host: smtp.sendgrid.net
port: 587
tls_mode: starttls
username: apikey
password: "{{ .env.ACME_SMTP_PASSWORD_1 }}"
from: reports@acme.com
from_name: "Acme: Analytics"
`);
    await envEditSession.commit();
    expect(testEnvs).toEqual({
      ACME_SMTP_PASSWORD: "taken",
      ACME_SMTP_PASSWORD_1: "SG.secret",
    });
  });

  it("leaves out empty optional values", async () => {
    const { envEditSession } = await makeTestEnvEditSession("smtp", undefined);
    const yaml = generateSmtpConnectorYAML(
      { ...values, username: "", password: "", port: "" },
      envEditSession,
    );
    expect(yaml).toContain("port: 587\n");
    expect(yaml).not.toContain("username:");
    expect(yaml).not.toContain("password:");
  });
});

describe("smtpConnectorProperties", () => {
  it("builds the driver properties of an unsaved connector", () => {
    expect(smtpConnectorProperties(values)).toEqual({
      host: "smtp.sendgrid.net",
      port: 587,
      tls_mode: "starttls",
      username: "apikey",
      password: "SG.secret",
      from: "reports@acme.com",
      from_name: "Acme: Analytics",
    });
  });
});

describe("replaceEmailConnectorInYAML", () => {
  it("adds the key to an empty file", () => {
    expect(replaceEmailConnectorInYAML("", "acme_smtp")).toBe(
      "email_connector: acme_smtp\n",
    );
  });

  it("appends the key after other keys", () => {
    expect(
      replaceEmailConnectorInYAML(
        "# comment\nolap_connector: duckdb",
        "acme_smtp",
      ),
    ).toBe("# comment\nolap_connector: duckdb\n\nemail_connector: acme_smtp\n");
  });

  it("quotes names YAML would read as another type", () => {
    expect(replaceEmailConnectorInYAML("", "null")).toBe(
      'email_connector: "null"\n',
    );
    expect(
      replaceEmailConnectorInYAML("email_connector: old_smtp\n", "true"),
    ).toBe('email_connector: "true"\n');
  });

  it("replaces an existing key", () => {
    expect(
      replaceEmailConnectorInYAML(
        "email_connector: old_smtp\nai_connector: claude\n",
        "acme_smtp",
      ),
    ).toBe("email_connector: acme_smtp\nai_connector: claude\n");
  });
});
