package slackbot

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/rilldata/rill/runtime/ai"
	"github.com/slack-go/slack"
)

const (
	// answerPartChars is the size of the parts a long answer is split into, one message each.
	// Slack allows 12,000 characters in the markdown blocks of a message; this leaves room for the footer.
	answerPartChars = 11000
	// notificationChars is the length of the plain text Slack shows in notifications for a message.
	notificationChars = 300
	// maxProgressSteps is the number of steps shown while an answer is in progress.
	maxProgressSteps = 5
)

// reply is a message the app posts.
// Its text is what Slack shows in notifications, and in clients that can't render the blocks.
type reply struct {
	text   string
	blocks []slack.Block
}

// options returns the options to post or update a message with the reply.
func (r reply) options() []slack.MsgOption {
	opts := []slack.MsgOption{slack.MsgOptionText(r.text, false)}
	if len(r.blocks) > 0 {
		opts = append(opts, slack.MsgOptionBlocks(r.blocks...))
	}
	return opts
}

// textReply is a reply with a single paragraph of Slack mrkdwn.
func textReply(mrkdwn string) reply {
	return reply{
		text:   mrkdwn,
		blocks: []slack.Block{slack.NewSectionBlock(slack.NewTextBlockObject(slack.MarkdownType, mrkdwn, false, false), nil, nil)},
	}
}

// answerReplies renders the analyst's answer, which is standard Markdown, as one or more Slack messages.
// The answer is put in markdown blocks, which Slack renders with headings, lists, links and tables.
// A long answer is split at paragraph boundaries into several messages; the footer goes on the last one.
func answerReplies(answer, footer string) []reply {
	answer = neutralizeMentions(strings.TrimSpace(answer))
	if answer == "" {
		answer = "I couldn't come up with an answer. Try asking in a different way."
	}

	parts := splitMarkdown(answer, answerPartChars)
	res := make([]reply, len(parts))
	for i, part := range parts {
		res[i] = reply{
			text:   notificationText(part),
			blocks: []slack.Block{slack.NewMarkdownBlock("", part)},
		}
	}
	if footer != "" {
		last := &res[len(res)-1]
		last.blocks = append(last.blocks, slack.NewContextBlock("", slack.NewTextBlockObject(slack.MarkdownType, footer, false, false)))
	}
	return res
}

// plainAnswerReplies renders an answer as plain text messages.
// It is the fallback for when Slack rejects the markdown blocks of answerReplies.
func plainAnswerReplies(answer, footer string) []reply {
	answer = neutralizeMentions(strings.TrimSpace(answer))
	parts := splitMarkdown(answer, answerPartChars)
	res := make([]reply, len(parts))
	for i, part := range parts {
		res[i] = reply{text: part}
	}
	if footer != "" {
		res[len(res)-1].text += "\n\n" + footer
	}
	return res
}

// footerText is the line under an answer: the project it came from and a link to continue the conversation in Rill.
func footerText(projectName, conversationURL string) string {
	footer := fmt.Sprintf("Answered from *%s*", escapeMrkdwn(projectName))
	if conversationURL != "" {
		footer += fmt.Sprintf(" · <%s|Continue in Rill>", conversationURL)
	}
	return footer
}

// citationURLRegexp matches the links the analyst cites queries with.
// They open a query of the conversation in Rill (see the runtime's aiMessageOpenURL): <frontend URL>/-/ai/<conversation>/message/<call>/-/open.
var citationURLRegexp = regexp.MustCompile(`(https?://[^\s()<>]+?)/-/ai/[^/\s()<>]+/message/([^/\s()<>]+)/-/open`)

// openQueryLinks replaces the analyst's citation links with links that open the cited queries without the conversation.
// A link to a conversation only works for the user who owns it, while an open-query link opens the query as an Explore or pivot
// with the access of whoever clicks it, so it suits answers that several people see.
// queries holds the arguments of the cited query_metrics_view calls by the ID of the call's message; other links are kept.
func openQueryLinks(answer string, queries map[string]string) string {
	return citationURLRegexp.ReplaceAllStringFunc(answer, func(link string) string {
		m := citationURLRegexp.FindStringSubmatch(link)
		args, ok := queries[m[2]]
		if !ok {
			return link
		}
		return m[1] + "/-/open-query?" + url.Values{"query": {args}}.Encode()
	})
}

// progressText describes an answer in progress with the latest steps the analyst took.
func progressText(steps []string) string {
	var b strings.Builder
	b.WriteString("_Working on it…_")
	if len(steps) > maxProgressSteps {
		steps = steps[len(steps)-maxProgressSteps:]
	}
	for _, s := range steps {
		b.WriteString("\n• ")
		b.WriteString(s)
	}
	return b.String()
}

// progressStep describes a tool call of the analyst for the progress text, or returns an empty string for calls that aren't shown.
// It only uses the tool's name and arguments, never its results.
func progressStep(tool, args string) string {
	var parsed struct {
		MetricsView string `json:"metrics_view"`
		Name        string `json:"name"`
	}
	_ = json.Unmarshal([]byte(args), &parsed)
	mv := "a metrics view"
	if parsed.MetricsView != "" {
		mv = "`" + escapeMrkdwn(parsed.MetricsView) + "`"
	}

	switch tool {
	case ai.ListMetricsViewsName:
		return "Looking up the metrics views"
	case ai.GetMetricsViewName:
		return "Reading the definition of " + mv
	case ai.QueryMetricsViewSummaryName:
		return "Checking the data available in " + mv
	case ai.QueryMetricsViewName:
		return "Querying " + mv
	case ai.LoadSkillName:
		if parsed.Name != "" {
			return "Loading the skill `" + escapeMrkdwn(parsed.Name) + "`"
		}
		return "Loading a skill"
	case ai.ListSkillsName:
		return "Looking up the project's skills"
	case ai.RouterAgentName, ai.AnalystAgentName, ai.UpdateMemoryName:
		return ""
	default:
		return "Using `" + escapeMrkdwn(tool) + "`"
	}
}

// splitMarkdown splits Markdown text into parts of at most limit characters.
// It splits at blank lines outside code blocks, then at line ends if a paragraph is too long, and only cuts lines that are too long on their own.
func splitMarkdown(text string, limit int) []string {
	if utf8.RuneCountInString(text) <= limit {
		return []string{text}
	}

	var parts []string
	var cur strings.Builder
	curLen := 0
	for _, para := range markdownParagraphs(text) {
		for _, piece := range splitLines(para, limit) {
			n := utf8.RuneCountInString(piece)
			if curLen > 0 && curLen+2+n > limit {
				parts = append(parts, cur.String())
				cur.Reset()
				curLen = 0
			}
			if curLen > 0 {
				cur.WriteString("\n\n")
				curLen += 2
			}
			cur.WriteString(piece)
			curLen += n
		}
	}
	if curLen > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

// markdownParagraphs splits Markdown text at blank lines that are outside fenced code blocks.
func markdownParagraphs(text string) []string {
	var res []string
	var cur []string
	inFence := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
		}
		if !inFence && strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				res = append(res, strings.Join(cur, "\n"))
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		res = append(res, strings.Join(cur, "\n"))
	}
	return res
}

// splitLines splits text that is longer than limit characters at line ends, and cuts lines that are longer than limit.
func splitLines(text string, limit int) []string {
	if utf8.RuneCountInString(text) <= limit {
		return []string{text}
	}
	var res []string
	var cur []string
	curLen := 0
	for _, line := range strings.Split(text, "\n") {
		for utf8.RuneCountInString(line) > limit {
			if len(cur) > 0 {
				res = append(res, strings.Join(cur, "\n"))
				cur, curLen = nil, 0
			}
			r := []rune(line)
			res = append(res, string(r[:limit]))
			line = string(r[limit:])
		}
		n := utf8.RuneCountInString(line)
		if len(cur) > 0 && curLen+1+n > limit {
			res = append(res, strings.Join(cur, "\n"))
			cur, curLen = nil, 0
		}
		if len(cur) > 0 {
			curLen++
		}
		cur = append(cur, line)
		curLen += n
	}
	if len(cur) > 0 {
		res = append(res, strings.Join(cur, "\n"))
	}
	return res
}

// notificationText shortens Markdown text for notifications.
func notificationText(markdown string) string {
	text := strings.Join(strings.Fields(markdown), " ")
	if utf8.RuneCountInString(text) <= notificationChars {
		return text
	}
	return string([]rune(text)[:notificationChars-1]) + "…"
}

// neutralizeMentions keeps text from notifying people:
// Slack treats sequences like <!channel>, <!here>, <@U123> and <#C123> as mentions,
// and answers can contain any text from the data they're computed from.
// It inserts an invisible word joiner after the "<".
func neutralizeMentions(s string) string {
	return mentionReplacer.Replace(s)
}

var mentionReplacer = strings.NewReplacer("<!", "<\u2060!", "<@", "<\u2060@", "<#", "<\u2060#")

// escapeMrkdwn escapes the characters with a special meaning in Slack's mrkdwn format.
func escapeMrkdwn(s string) string {
	return mrkdwnReplacer.Replace(s)
}

var mrkdwnReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
