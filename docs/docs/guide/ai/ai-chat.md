---
title: "Contextual AI Chat"
description: Chat with your data using natural language in Rill Cloud
sidebar_label: "AI Chat"
sidebar_position: 01
---

## Overview

AI Chat in Rill Cloud allows you to have natural language conversations with your data directly in your browser. Instead of building queries or navigating through dashboards, simply ask questions using everyday conversational language and get instant insights backed by your metrics views—complete with **interactive charts and visualizations** that render right in the chat interface, plus **direct links** to your existing dashboards for deeper exploration.

AI Chat is powered by [Rill's Model Context Protocol (MCP)](/guide/ai/mcp) integration, which ensures that responses are accurate, governed, and consistent with the metrics displayed in your dashboards. By querying data with **predefined measures and dimensions**, you can trust that the answers you receive are as reliable as the data in your Rill dashboards. 

**What makes AI Chat different?** Every response includes direct links to your Explore dashboards with filters pre-applied, so you can always **verify where the numbers came from**. No black box—just transparent, trustworthy analytics.

![Project Chat](/img/explore/chat/project-chat.png)

## How It Works 

AI Chat uses the same [Rill MCP Server](/guide/ai/mcp) technology that powers external AI integrations with tools like Claude Desktop. This means:

- **Fast!** - Get instant answers powered by Rill's optimized query engine 
- **Accurate Responses** - The Agent only queries [metrics views](/developers/build/metrics-view) you've already defined, ensuring accuracy and consistency
- **Secure Data Access** - Respects your [project's access](/developers/build/metrics-view/security) controls and user permissions

## Accessing AI Chat

### Access AI Chat from Project Home

1. Navigate to your [Rill Cloud](https://ui.rilldata.com) project home page
2. Click on the **AI** tab in the project navigation
3. Start typing your question in the chat interface

### Access AI Chat from a Dashboard

You can also access AI Chat directly while exploring a dashboard, making it easy to ask questions about what you're currently viewing:

1. While viewing any [Explore dashboard](/guide/dashboards/explore), look for the **AI Chat icon** in the top navigation bar
2. Click the AI Chat icon to open the chat panel alongside your dashboard
3. Ask questions about the data you're currently viewing
![Dashboard Chat](/img/explore/chat/dashboard-chat.png)

When you open AI Chat from a dashboard, the AI is automatically aware of:
- **Current dashboard context** - The metrics view you're viewing
- **Applied filters** - Any dimension or measure filters you've set
- **Time range** - The time period currently selected
- **Comparison settings** - Any active time comparisons

This context-aware functionality means you can ask questions like:
- "Why did this measure spike?" (referring to what's visible on screen)
- "What's driving this change?" (analyzing the current time period)
- "Show me more details about these results" (diving deeper into filtered data)

:::tip Context-Aware Queries
Opening AI Chat from within a dashboard allows for more natural, context-aware questions. The AI understands what you're looking at, so you don't need to repeat filters or time ranges in your questions.
:::

### Resize the Chat Panel

The chat panel opens beside your dashboard. To give long answers, tables and charts more room, make it wider:

- **Drag** the grip on the panel's left edge. The panel can grow to three quarters of the page's width, while leaving the dashboard room to show its content.
- **Double-click** the edge to go back to the default width.
- **With the keyboard**, press `Tab` until the edge is focused, then press the Left and Right arrow keys. `Home` and `End` jump to the narrowest and widest size.

Rill remembers the width in your browser, so the panel opens at the same size next time. If the window is too narrow for that width, the panel shrinks to fit and returns to your width when the window grows again. This works the same way on Explore and Canvas dashboards, in embedded dashboards and in Rill Developer.

### Suggested Prompts

If the project administrator has configured starter prompts for a dashboard or for the project, a new chat shows them as clickable suggestions. Click one to send it with your current filters and time range applied. Prompts are configured with the `ai_prompts` key; see [AI Configuration](/developers/build/ai-configuration#suggested-prompts).

## Using Project Skills

Skills are playbooks that your project's developers write for the AI, such as how to investigate a revenue drop or what your company's business terms mean. The AI loads a skill on its own when your question matches the skill's description. To make sure the AI follows a specific skill, invoke it yourself with `/`:

1. In the chat input, type `/` at the start of a line or after a space, or click the **/** button next to **@** below the input.
2. Pick a skill from the list. Each entry shows the skill's name and description. Keep typing to narrow the list, and use the arrow keys and **Enter** to select.
3. Type your question after the skill and send the message.

![Skill picker in AI Chat](/img/explore/chat/skill-picker.png)

The list shows the skills that apply to the chat you're in:

| Chat | Skills listed |
|------|---------------|
| Project chat (the **AI** tab), dashboard chat on Explore and Canvas dashboards, and chat in embedded dashboards | Skills written for data analysis (`agents: [analyst]`) |
| Developer chat, which edits your project files in Rill Developer | Skills written for project development (`agents: [developer]`) |

The **/** button appears only when the project has skills for that chat. Skills with errors in their file are not listed.

When the AI uses a skill, whether you picked it or the AI chose it, the response's activity trace shows a **Loaded skill** step. In an analysis chat, a skill is loaded once per conversation, so referencing it again in a later message does not add it a second time.

:::tip Writing skills
Skills are files in your project. To create or change one, see [Skills](/developers/build/ai-configuration#skills) in the AI Configuration guide.
:::

## Choosing the Model and Effort

When your project uses its own AI connector, the chat input shows the model and effort it will answer with, such as **Claude Sonnet 5.5 · Medium**, next to the send button. Click it to pick:

- **Model**: one of the models your project offers.
- **Effort**: how much the model reasons before answering. Higher effort gives more thorough answers to hard questions, but is slower. The levels depend on the model.

The choice applies from your next message and stays with the conversation, so you can switch to a more capable model for a harder follow-up. A newly picked model starts at its default effort. New conversations start with your last choice.

Project developers decide which models are offered and the defaults; see [Models and Effort](/developers/build/ai-configuration#models-and-effort). Projects that use Rill's built-in AI don't show the picker.

## Understanding Responses

AI Chat provides rich, multi-layered responses to help you understand your data quickly while maintaining easy access to deeper exploration:

### What's Included in Responses

1. **Summary** - A concise answer to your question with key findings and insights
2. **Interactive Visualizations** - Charts and graphs that help you see patterns at a glance. The AI automatically chooses the most appropriate visualization based on your data and question, including:
   - **Line charts** - Show trends and changes over time
   - **Area charts** - Highlight cumulative trends and patterns
   - **Bar charts** - Compare values across categories or dimensions
   - **Stacked bar charts** - Show part-to-whole relationships across categories
   - **Donut charts** - Display proportional breakdowns of a total
   - **Combo charts** - Combine multiple measures with different scales
   - **Heatmaps** - Visualize distribution across two dimensions

3. **Detailed Results** - Tables or lists with specific numbers and breakdowns
4. **Dashboard Links** - Direct links to your existing [Explore dashboards](/guide/dashboards/explore) with filters and time ranges pre-applied based on your question
5. **Suggested Follow-ups** - Related questions or areas to investigate further

### Visual Components

AI Chat automatically generates interactive visualizations to complement answers when appropriate. The AI intelligently selects chart types based on your data structure, question context, and visualization best practices—while skipping charts when a table or text-only response is more suitable.

### Linking Back to Dashboards

**Trust the numbers.** The most powerful feature of AI Chat is its transparency. When the AI answers your question, it automatically generates links to your Explore dashboards, allowing you to **see exactly where the numbers came from**. 

Every AI response includes dashboard links that:

- **Pre-apply relevant filters** - The dashboard opens with filters matching your question context
- **Set appropriate time ranges** - Time periods from your question are automatically selected
- **Enable comparison periods** - When you ask about changes, comparison views are activated

This means you can **verify every answer** by clicking through to the full dashboard. No black box—just transparent, trustworthy analytics. Start with a quick AI summary, then explore the underlying data with full confidence in its accuracy.


## Improving AI Chat with Instructions

To get the most accurate and contextual responses from AI Chat, you can add custom `ai_instructions` to your project files. These instructions provide the AI with additional context about your data, business logic, and preferred response formats.

### Why Add AI Instructions?

AI instructions help the AI:
- Understand your specific business context and terminology
- Format responses in ways that match your team's preferences
- Focus on the metrics and dimensions most relevant to your use case

### Where to Add Instructions

You can add `ai_instructions` in two places:

1. **`rill.yaml`** - Project-wide instructions that apply to all queries across your entire project
2. **`<metrics_view>.yaml`** - Metrics view-specific instructions for individual dashboards

For detailed examples and best practices on writing effective AI instructions, see the [AI Configuration guide](/developers/build/ai-configuration).

## Memory

AI Chat remembers durable preferences and clarifications you share with it, and uses them in later conversations in the same project. Each user has their own memory, and memories never cross users or projects.

### What is remembered

Memory only holds what you tell the AI about yourself and how you want it to work, for example:

- Preferences such as tables instead of charts, units, a default time range or comparison
- Definitions such as "revenue means net revenue" or "active means 30-day active"
- Context such as your role, your team, and which metrics views you care about
- Feedback such as "do not use the legacy metrics view"

You can ask the AI directly ("remember that I always want week-over-week comparisons", "forget that") or just state a preference in passing. When the AI saves, changes or removes a memory, it shows a **Memory updated** notice under its reply. Open **Manage memory** from the notice to edit or delete it.

Memories are kept per agent: what the AI learns while analyzing data is used when it analyzes data, and what it learns while developing the project is used when it develops the project. When you add a memory yourself, you choose whether it applies to one of them or to both.

### What is never remembered

- Data values, query results, or anything about what the data showed
- Credentials, tokens, connection details, or file contents
- Sensitive personal details such as health, ethnicity, religion, politics, identification numbers, or account numbers
- One-off requests that only apply to the current question
- Anything the project's `ai_instructions` already say

### Managing memory

Open **Manage memory** from the chat sidebar (or **Settings > AI memory** in Rill Cloud) to see everything the AI remembers, edit or delete individual memories, or add your own. Each memory links to the conversation it was learned from. Deleting a memory is permanent.

Turn **Use memory** off to keep your memories but stop the AI from using or updating them until you turn it back on.

Memory is available in Rill Cloud for logged-in users and in Rill Developer, where it is stored locally and never committed to git. It is not used by AI reports, shared conversations viewed by other users, or external AI clients connected through MCP. Project administrators can turn memory off for a project with the `chat_memory` feature flag; see [AI Configuration](/developers/build/ai-configuration#user-memory).

## Use in Your Favorite AI Client

Prefer to chat with your data in Claude Desktop, ChatGPT, or another AI assistant? You can connect your Rill projects to external AI clients using the **[Rill MCP Server](/guide/ai/mcp)**. This gives you the same governed, accurate analytics experience—powered by your predefined metrics—but integrated into your preferred AI workflow. Perfect for data teams who want deep analysis sessions, local development access, or integration with other tools. See the **[Rill MCP Server documentation](/guide/ai/mcp)** to learn more.

<!-- 
### Start Broad, Then Narrow
Begin with general questions to understand the data, then ask follow-up questions to dive deeper:

1. "What are my top performing products?"
2. "Show me the revenue trend for Product X over the last quarter"
3. "Which regions drive the most revenue for Product X?"

### Use Follow-Up Questions
The AI maintains context within a conversation, so you can ask follow-up questions without repeating information:

- Initial: "What was total revenue last month?"
- Follow-up: "How does that compare to the previous month?"
- Follow-up: "Which product categories drove the increase?"

### Leverage Explore Links
When the AI provides an Explore link, click through to the dashboard for:
- Interactive filtering and drilling down
- Applying additional comparisons
- Creating bookmarks or scheduled reports
- Exporting data

### Combine with Dashboards
Use AI Chat for quick answers and discovery, then switch to [interactive dashboards](/guide/dashboards/explore) when you need:
- Fine-grained control over filters
- Multiple simultaneous comparisons
- Visual exploration of dimension relationships
- Creating alerts or scheduled reports -->

## Need Help?

[Contact our team](/contact) if you have questions or feedback about AI Chat!
