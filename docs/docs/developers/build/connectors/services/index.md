---
title: "Service Integrations"
description: Connect Rill to external services like OpenAI, Slack and SMTP servers
sidebar_position: 7
---

import ConnectorIcon from '@site/src/components/ConnectorIcon';

Service Integrations extend Rill's capabilities by connecting to third-party services. Unlike data connectors that import data into Rill, these integrations enable features like AI-powered analytics and notifications.

## AI Integrations

### Amazon Bedrock
### Claude
### Gemini
### OpenAI



<div className="connector-icon-grid">
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Bedrock.svg" alt="Amazon Bedrock" className="sheets-icon" />}
    header="Amazon Bedrock"
    content="Route AI features to models hosted in your own AWS account."
    link="/developers/build/connectors/services/bedrock"
    linkLabel="Learn more"
    referenceLink="bedrock"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Claude.svg" alt="Claude" className="sheets-icon" />}
    header="AI"
    content="Create and define a Claude Connector with your own API key."
    link="/developers/build/connectors/services/claude"
    linkLabel="Learn more"
    referenceLink="claude"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Gemini.svg" alt="Gemini" className="sheets-icon" />}
    header="Gemini"
    content="Create and define a Gemini Connector with your own API key."
    link="/developers/build/connectors/services/gemini"
    linkLabel="Learn more"
    referenceLink="gemini"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-AI.svg" alt="OpenAI" className="sheets-icon" />}
    header="AI"
    content="Create and define an OpenAI Connector with your own API key."
    link="/developers/build/connectors/services/openai"
    linkLabel="Learn more"
    referenceLink="openai"
  />

</div>


## Notifications

### Slack
### SMTP

<div className="connector-icon-grid">
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-Slack.svg" alt="Slack" className="slack-icon" />}
    header="Slack"
    content="Connect to Slack to send alerts and messages from Rill."
    link="/developers/build/connectors/services/slack"
    linkLabel="Learn more"
    referenceLink="slack"
  />
  <ConnectorIcon
    icon={<img src="/img/build/connectors/icons/Logo-SMTP.svg" alt="SMTP" className="sheets-icon" />}
    header="SMTP"
    content="Send report and alert emails from your own domain through your SMTP server."
    link="/developers/build/connectors/services/smtp"
    linkLabel="Learn more"
    referenceLink="smtp"
  />
</div>
