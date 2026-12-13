---
title: OpenAI
description: Connect to OpenAI services for AI-powered features
sidebar_label: OpenAI
sidebar_position: 30
---

[OpenAI](https://openai.com/) provides powerful AI services including language models, embeddings, and other machine learning capabilities. Rill supports connecting to OpenAI services using your own API key and configuration parameters to enable AI-powered conversations and data analysis features.

## API Key

Rill will use your configured OpenAI connector if available, or fall back to its built-in LLM service if no custom configuration is provided. Once configured, your API key will be used for AI features in both Rill Developer and Rill Cloud, including the AI Agent builder. You can configure your API key in your project's `.env` file and reference the [credentials in a connector YAML](/reference/project-files/connectors#openai).

### OpenAI API Key

To configure OpenAI access, you'll need to obtain an API key and configure it in your project.

1. **Obtain your OpenAI API key** from the [OpenAI Platform](https://platform.openai.com/api-keys).

2. **Create the connector YAML:**

   Create `connectors/openai.yaml` in your project:

   ```yaml
   type: connector
   driver: openai
   api_key: "{{ .env.OPENAI_API_KEY }}"
   ```

3. **Set up environment variable:**

   If configuring manually, ensure your project's `.env` file contains the key before starting Rill:

   ```env
   OPENAI_API_KEY=sk-...
   ```
   
4. **Configure OpenAI as the default AI connector:**

   Add the following to your `rill.yaml` to use OpenAI as the AI provider for your project:

   ```yaml
   ai_connector: openai
   ```
For details on managing credentials across environments, see [Configure Local Credentials](/developers/build/connectors/credentials).

## Configuration Options

For additional configuration options (model, base URL, API type, etc.), see the [OpenAI connector reference](/reference/project-files/connectors#openai). To let people pick the model and effort in AI Chat, see [Models and Effort](/developers/build/ai-configuration#models-and-effort).

:::note Reasoning models

Rill sends a `temperature` of `0.1` unless an effort is set. OpenAI's reasoning models reject `temperature` unless the effort is `none`, so if you use a model that reasons by default, set `effort` (e.g., `medium`) in the connector:

```yaml
type: connector
driver: openai
api_key: "{{ .env.openai_api_key }}"
model: gpt-5.6
effort: medium
```

`effort` replaces `reasoning_effort`, which still works.

:::

## Deploy to Rill Cloud

Rill requires you to explicitly provide an OpenAI API key to use the OpenAI connector. See the [connector reference](/reference/project-files/connectors#openai) for details.

For details on pushing and pulling credentials between environments, see [Configure Local Credentials](/developers/build/connectors/credentials#rill-env-push).
