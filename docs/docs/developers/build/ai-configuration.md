---
title: "AI Configuration"
description: "Configure AI instructions for your Rill project"
sidebar_label: "AI Configuration"
sidebar_position: 55
---

# AI Configuration

Rill's AI capabilities, including [AI Chat](/guide/ai/ai-chat) and the [MCP Server](/guide/ai/mcp), rely on context to provide accurate and relevant answers. You can provide additional context using the `ai_instructions` field in your project configuration files.

LLMs give their best results when they have good context. For a conversation with Rill Data, this means things like clarifying project-specific terms, routing questions to the correct metrics view, or defining business rules. Rather than expecting the user to provide this context every time, you can add `ai_instructions` to your project. This adds the context automatically for every conversation.

There are two places to add `ai_instructions`:

1.  **`rill.yaml`**: Project-wide instructions that apply to all queries across your entire project.
2.  **`<metrics_view>.yaml`**: Metrics view-specific instructions for individual dashboards.

For longer, structured guidance — such as step-by-step analysis playbooks — use [skills](#skills) instead, which the AI loads on demand.

## Automatic Context Inclusion

In addition to `ai_instructions`, Rill automatically includes the following in the AI context:

- **Measure and dimension descriptions**: Any `description` fields you add to measures and dimensions in your metrics view YAML files are automatically included in the AI context. This helps the AI understand what each metric or dimension represents without requiring you to duplicate that information in `ai_instructions`.
- **Metrics view metadata**: The metrics view name, display name, and description are included to help route questions to the correct dashboard.

This means you can document your measures and dimensions directly in your metrics view YAML, and that documentation will be available to the AI automatically.

## Project-Level Instructions ([`rill.yaml`](/developers/build/project-configuration))

Use the `ai_instructions` field in `rill.yaml` to provide information that is **unique to your project**. This helps the AI agent deliver more relevant and actionable insights tailored to your specific needs.

**What to include:**
- Guidance on which metrics views are most important or should be prioritized for your project
- Any custom business logic, definitions, or terminology unique to your data or organization
- Preferences for aggregations, filters, or dimensions that are especially relevant to your use case
- Specific business context that helps the AI understand your domain

**Example:**

Here's an example of how you might configure `ai_instructions` in your `rill.yaml` to provide project context, metrics routing, and business definitions:

```yaml
ai_instructions: |
  # Project Context
  This project tracks e-commerce metrics for our multi-brand retail business.
  
  # Metrics View Routing
  - For questions about overall sales, revenue, or order volume → use `company_sales_metrics`
  - For questions about customer behavior, retention, or cohorts → use `customer_analytics`
  - For questions about product performance or inventory → use `product_metrics`
  - For questions about marketing campaigns or attribution → use `marketing_performance`
  - For questions about fulfillment, shipping, or logistics → use `operations_metrics`
  
  # Business Rules & Definitions
  - "Revenue" always refers to net revenue (after returns and discounts)
  - "Conversion rate" is calculated as orders/sessions, not users
  - Our fiscal year starts in February, not January
  - "Active customer" means a purchase within the last 90 days
  - Weekend traffic patterns are anomalous due to our B2B focus
  
  # Company Acronyms
  - GMV = Gross Merchandise Value
  - AOV = Average Order Value
  - ROAS = Return on Ad Spend
  - SKU = Stock Keeping Unit
  - NDR = Net Dollar Retention
  - CLTV = Customer Lifetime Value
  
  # Known Data Quirks
  - Mobile web data before March 2024 is incomplete due to tracking migration
  - European region data excludes VAT (use `revenue_with_vat` dimension if needed)
  - Refunds are processed with a 2-3 day delay, so recent data may shift
```

## Metrics View-Level Instructions ([`<metrics_view>.yaml`](/developers/build/metrics-view/what-are-metrics-views))

You can provide context and instructions for AI tools interacting with a specific metrics view using the `ai_instructions` field in the metrics view's YAML file. This is useful for clarifying specific metrics, dimensions, or data quirks that apply only to that specific view.

:::tip Use descriptions for measure and dimension documentation
Instead of (or in addition to) adding definitions in `ai_instructions`, you can use the `description` key in the measure and dimension definitions in your metrics view YAML to document what each metric or dimension represents. These descriptions are automatically included in the AI context, making your metrics view self-documenting.
:::

**Example:**

```yaml
ai_instructions: |
  # Analysis Guidance
  - When analyzing "Revenue", always breakdown by "Region" to see currency impacts.
  - For questions about user growth, prioritize the "monthly_active_users" measure over "daily_active_users".
  - When comparing time periods, account for the fact that data for the "Legacy Plan" is static and will not update after Dec 2023.

  # Data Context
  - Mobile web data before March 2024 is incomplete due to tracking migration.
  - Refunds are processed with a 2-3 day delay, so recent data may shift.
  - Weekend traffic patterns are anomalous due to our B2B focus.
```

## Suggested Prompts

You can give users a few clickable starter prompts when they open the AI chat, so they do not have to begin from a blank input. Prompts are configured with the `ai_prompts` list and shown verbatim, in the order you write them:

- On an explore or canvas dashboard, the dashboard's own `ai_prompts` are shown in the dashboard chat. If the dashboard has none, the project-level prompts from `rill.yaml` are shown instead.
- In `rill.yaml`, `ai_prompts` are shown in the project-wide AI chat.

If neither is configured, no prompts are shown.

Each entry is either a prompt string or an object with a `label` (at most 40 characters, shown on the button) and a `prompt` (the full question sent to the AI). When only a string is given, the label is derived from its first words. A list can hold at most 8 prompts, all of which are shown, and prompts within a list must be distinct. When a user picks a prompt on a dashboard, their current filters and time range are sent along with it.

**Example (explore or canvas YAML):**

```yaml
ai_prompts:
  - Which campaigns drove the biggest change in impressions this week?
  - label: CTR outliers
    prompt: Which publishers have a click-through rate far above or below the average, and why?
  - label: Weekly summary
    prompt: Summarize the key trends in this dashboard for the selected time range.
```

**Example (`rill.yaml`):**

```yaml
ai_prompts:
  - What data is available in this project?
  - label: Key metrics
    prompt: Give me an overview of the key metrics across the project.
```

## Skills

Skills teach Rill's AI project-specific practices, such as analysis playbooks (e.g. how to do root-cause analysis for a revenue drop) or business glossaries. Where `ai_instructions` is best for short guidance that always applies, skills hold longer, structured instructions that the AI loads only when they are relevant to the question at hand. Skills apply both in [AI Chat](/guide/ai/ai-chat) and to external AI clients connected via the [MCP Server](/guide/ai/mcp).

Skills follow the [Agent Skills](https://agentskills.io) format: a skill is a directory containing a `SKILL.md` file with YAML front matter followed by markdown instructions. Rill loads skills from `skills/<name>/SKILL.md`, and also from `.agents/skills/<name>/SKILL.md` for compatibility with skills authored for other agent clients (note that the Rill Developer file explorer hides dot-directories, so prefer `skills/` for skills you edit in Rill). For example, `skills/revenue-rca/SKILL.md`:

```markdown
---
name: revenue-rca
description: Playbook for diagnosing revenue drops. Use when asked why revenue or bookings declined.
---

# Revenue root-cause analysis

When asked why revenue declined:
1. Establish the comparison window and compute the total change.
2. Break the change down by `channel`, then `region`, then `plan_type`.
3. Account for known seasonality: B2B traffic drops on weekends.
4. State your confidence and call out data quirks that may affect the result.
```

The `description` is required: the AI sees the list of skills with their descriptions, and uses the description to decide when to load a skill. Phrase it as "what it does + when to use it". Always include the `name`, which the Agent Skills format requires and other clients reject when missing. It must match the skill's directory name (lowercase letters, numbers and hyphens). Rill is lenient and derives it from the directory if omitted.

In addition to the standard Agent Skills fields, Rill supports these extension properties:

```markdown
---
description: Business glossary for our e-commerce metrics.
metrics_views: [orders]      # Optional: the metrics views this skill is relevant to
agents: [analyst]            # Optional: which agents the skill applies to; defaults to [developer]
always_apply: true           # Optional: load the skill up front in every conversation instead of on demand
---
```

- **`metrics_views`** tells the AI which metrics views a skill is relevant to, so for example a marketing playbook is not used during a finance analysis. It is a relevance hint, not access control. Referencing a metrics view that doesn't exist shows an error on the skill file, and the skill is not offered to the AI until the error is fixed.
- **`agents`** selects the agents the skill applies to: `analyst` for answering questions about your data, `developer` for editing the project's files. It defaults to `[developer]`, so skills written for coding agents (such as the Rill development skills that `rill init` writes to `.agents/skills/`) are not offered to the analyst. Set `agents: [analyst]` on analysis skills.
- **`always_apply`** loads the skill up front in every conversation instead of on demand, like `ai_instructions`. Use it for short, broadly applicable guidance such as glossaries. For external MCP clients, always-apply skills are also appended to the `ai_instructions` returned by `list_metrics_views`, up to 32 KiB in total; a skill that doesn't fit must be loaded with `load_skill` and a warning is logged.

Users can also invoke a skill directly by typing `/` in [AI Chat](/guide/ai/ai-chat#using-project-skills) and picking it from a list. The AI then loads that skill before answering, instead of relying on the description to match the question. The list shows each skill's `name` and `description`, so choose a short, recognizable name and a description that reads well to people as well as to the AI. The `agents` field controls where a skill is listed:

- Skills with `analyst` are listed in the project chat, the Explore and Canvas dashboard chats, and chat in embedded dashboards.
- Skills with `developer` are listed in the developer chat in Rill Developer.

Skills with an error are not listed. In analysis chats, a skill that was already loaded earlier in the conversation is not loaded again. The developer chat loads a referenced skill on every message that references it, because the developer agent only sees the current message's tool calls. An `always_apply` skill is already loaded, so picking it has no additional effect.

Other agent clients ignore Rill's extension fields, so a Rill skill remains a valid Agent Skill and vice versa. A skill directory may also hold supporting files (such as `references/` or `scripts/`) as the format allows; Rill ignores everything in a skill directory except `SKILL.md`, so a SQL or YAML example inside a skill is not parsed as a project resource.

Skills are parsed into resources like the rest of your project: invalid skill files (e.g. a missing `description`) show an error on the file in Rill Developer. When the AI uses a skill, the chat response's activity trace shows a "Loaded skill" step, so you can verify a skill was applied and iterate on it: edit the file, ask a test question, and check the trace.

:::warning Skills are visible to all AI users
Skill contents are provided to every user who can use AI features in the project, including viewers and, on a public project, anonymous visitors. Never put secrets or sensitive data in a skill. Access to the underlying data is still governed by your metrics view security policies.
:::

## Models and Effort

When your project uses its own [AI connector](/developers/build/connectors/services) (Claude, OpenAI, Gemini, or Amazon Bedrock), you choose which models people can pick in [AI Chat](/guide/ai/ai-chat#choosing-the-model-and-effort) and which effort levels each one offers. The settings live on the AI connector:

```yaml
# connectors/claude.yaml
type: connector
driver: claude
api_key: "{{ .env.CLAUDE_API_KEY }}"

model: claude-sonnet-5-5   # Default model for new conversations
effort: medium             # Default effort
models:                    # Models people can pick in AI Chat
  - id: claude-opus-5-5
    name: Claude Opus 5.5
    efforts: [low, medium, high, max]
  - id: claude-sonnet-5-5
    name: Claude Sonnet 5.5
    efforts: [low, medium, high]
  - claude-haiku-4-5       # No effort setting
```

- **`model`** is the default model. If you list `models`, it must be one of them; if you leave it out, the first listed model is the default.
- **`effort`** is the default effort: how much the model reasons before answering. Higher effort gives more thorough answers but is slower and uses more tokens. The levels are `none`, `minimal`, `low`, `medium`, `high`, `xhigh` and `max`. A model that lists `efforts` defaults to this effort if it is in its list, and to its first listed effort otherwise, even when you leave `effort` out. A model without `efforts` uses this effort only if it is the default model. When no effort applies, Rill sends none and the provider's default applies, except that Gemini connectors think at `low`.
- **`models`** lists the models people can pick. Each entry is a model ID, or an object with an `id`, a display `name` (the ID by default) and the `efforts` people can pick for that model. Without `models`, only `model` is offered.

Only models that list `efforts` get an effort picker, and Rill sends the effort the picker shows. List only the levels your provider supports for each model, since the provider rejects the others.

The choice applies to AI Chat on dashboards and the project chat, and to the developer agent in Rill Developer; background tasks such as choosing which agent answers use the connector's defaults. Amazon Bedrock connectors support `models` but not an effort setting yet. Projects that use Rill's built-in AI don't show the picker.

The picker is hidden in [embedded dashboards](/developers/embed) by default. To show it there too, enable the `chat_model_picker` feature flag in `rill.yaml`:

```yaml
features:
  chat_model_picker: true
```

## User Memory

In addition to the project-wide `ai_instructions` you write, [AI Chat](/guide/ai/ai-chat#memory) learns per-user **memories**: short preferences and clarifications a user shares in chat, such as "prefers tables over charts" or "revenue means net revenue". The two layers are complementary:

| | `ai_instructions` | User memory |
|---|---|---|
| Written by | Project authors, in YAML | The AI, from what a user says in chat (or the user, in the memory manager) |
| Applies to | Everyone using the project | One user, in one project |
| Authority | Instructions the AI follows | Background context; never overrides `ai_instructions` or system rules |
| Good for | Business definitions, routing, data quirks | Personal formatting preferences, a user's role and focus, corrections |

If several users keep teaching the AI the same thing, add it to `ai_instructions` so everyone benefits. Memory never stores data values, secrets, or anything `ai_instructions` already say.

Memory is on by default for logged-in users. To turn it off for a project, disable the `chat_memory` feature flag in `rill.yaml`:

```yaml
features:
  chat_memory: false
```

Feature flags support the same templating as other project settings, so memory can also be enabled for a subset of users based on their attributes.

## Visualization Tips 

When using the [Rill MCP Server](/guide/ai/mcp) with external AI clients, how results are visualized depends on the client. Clients that support MCP Apps, such as Claude and ChatGPT, render Rill's own interactive charts inline when the AI calls `create_chart`; see [Interactive charts in Claude and ChatGPT](/guide/ai/mcp#interactive-charts-in-claude-and-chatgpt). The tips below only apply to text-only clients, which receive structured data and leave the rendering to the AI, so you can tell it how to present results as text.

:::note Visualization tips affect all AI interactions
Visualization instructions added to `rill.yaml` will affect both [Rill Chat](/guide/ai/ai-chat) responses and external AI clients via the MCP Server. If you only want visualization tips to apply to external AI clients (like Claude Desktop), consider adding them to your client-specific configuration files instead:
- **Claude Desktop**: Add to `claude_desktop_config.json` or `Claude.md` in your project
- **Cursor**: Add to `.cursorrules` or `AGENT.md` in your project
- **Other AI clients**: Check your client's documentation for where to add custom instructions

This way, visualization formatting will only apply when using external clients, while Rill Chat maintains its default formatting.
:::

You can add instructions to your `rill.yaml` to guide the AI in presenting data more effectively (note that this will affect both Rill Chat and MCP clients):

```yaml
ai_instructions: |
  # Visualization Guidelines
  - When presenting time series data, use sparklines or trend indicators (e.g. 📈/📉) to show direction.
  - For comparisons, clearly state the percentage change and absolute difference.
  - Use bar charts for categorical comparisons when there are fewer than 10 categories.
  - When showing tables, always include a header row and align numeric columns to the right.
  
  # Example Formatting
  - Bar Charts using block characters:
    Q1 ████████░░ 411
    Q2 ██████████ 514
    Q3 ██████░░░░ 300
    Q4 ████████░░ 400

  - Horizontal progress bars: Project Progress:
    Frontend ▓▓▓▓▓▓▓▓░░ 80%
    Backend ▓▓▓▓▓▓░░░░ 60%
    Testing ▓▓░░░░░░░░ 20%
  
  - Using different block densities: Trends:
    Jan ▁▂▃▄▅▆▇█ High
    Feb ▁▂▃▄▅░░░ Medium
    Mar ▁▂░░░░░░ Low
    
  - Sparklines with Unicode Basic sparklines:
    Stock prices: ▁▂▃▅▂▇▆▃▅▇
    Website traffic: ▁▁▂▃▅▄▆▇▆▅▄▂▁
    CPU usage: ▂▄▆█▇▅▃▂▄▆█▇▄▂
    
  - Trend indicators: 
    AAPL ▲ +2.3% 
    GOOG ▼ -1.2% 
    MSFT ► +0.5% 
    TSLA ▼ -3.1%
  
  - Simple trend arrows: 
    Sales ↗️ (+15%)
    Costs ↘️ (-8%)
    Profit ⤴️ (+28%)
```
