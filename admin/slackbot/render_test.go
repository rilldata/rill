package slackbot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rilldata/rill/runtime/ai"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/require"
)

func TestSplitMarkdown(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		limit int
		want  []string
	}{
		{"short text is kept", "hello", 10, []string{"hello"}},
		{"paragraphs are packed into parts", "aaaa\n\nbbbb\n\ncccc", 10, []string{"aaaa\n\nbbbb", "cccc"}},
		{"code blocks are not split at blank lines", "intro\n\n```\nx\n\ny\n```", 14, []string{"intro", "```\nx\n\ny\n```"}},
		{"long paragraphs are split at line ends", "aaa\nbbb\nccc", 7, []string{"aaa\nbbb", "ccc"}},
		{"long lines are cut", strings.Repeat("x", 25), 10, []string{strings.Repeat("x", 10), strings.Repeat("x", 10), strings.Repeat("x", 5)}},
		{"characters are counted, not bytes", strings.Repeat("é", 10) + "\n\n" + strings.Repeat("é", 10), 22, []string{strings.Repeat("é", 10) + "\n\n" + strings.Repeat("é", 10)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, splitMarkdown(tt.text, tt.limit))
		})
	}
}

func TestAnswerReplies(t *testing.T) {
	// An answer is a markdown block with the footer under it, and can't notify anyone.
	replies := answerReplies("**Top countries**\n\n| Country | Orders |\n| - | - |\n| Denmark | 1 |\n\nPing <!channel> and <@U1>", "Answered from *sales*")
	require.Len(t, replies, 1)
	require.Len(t, replies[0].blocks, 2)
	md, ok := replies[0].blocks[0].(*slack.MarkdownBlock)
	require.True(t, ok)
	require.Contains(t, md.Text, "| Denmark | 1 |")
	require.NotContains(t, md.Text, "<!channel>")
	require.NotContains(t, md.Text, "<@U1>")
	require.NotContains(t, replies[0].text, "<!channel>")
	footer, ok := replies[0].blocks[1].(*slack.ContextBlock)
	require.True(t, ok)
	data, err := json.Marshal(footer)
	require.NoError(t, err)
	require.Contains(t, string(data), "Answered from *sales*")

	// A long answer is split into several messages, and only the last has the footer.
	para := strings.Repeat("word ", answerPartChars/12) // Two paragraphs fit in a message, three don't
	replies = answerReplies(strings.Repeat(para+"\n\n", 4), "footer")
	require.Len(t, replies, 2)
	require.Len(t, replies[0].blocks, 1)
	require.Len(t, replies[1].blocks, 2)
	require.LessOrEqual(t, len([]rune(replies[0].text)), notificationChars)

	// An empty answer still gets a reply.
	replies = answerReplies("  ", "")
	require.Len(t, replies, 1)
	require.Contains(t, replies[0].text, "couldn't come up with an answer")
}

func TestProgressText(t *testing.T) {
	require.Equal(t, "Querying `orders`", progressStep(ai.QueryMetricsViewName, `{"metrics_view":"orders"}`))
	require.Equal(t, "Reading the definition of `a&lt;b`", progressStep(ai.GetMetricsViewName, `{"metrics_view":"a<b"}`))
	require.Equal(t, "Loading the skill `weekly`", progressStep(ai.LoadSkillName, `{"name":"weekly"}`))
	require.Equal(t, "", progressStep(ai.AnalystAgentName, `{}`))

	steps := []string{"1", "2", "3", "4", "5", "6", "7"}
	text := progressText(steps)
	require.True(t, strings.HasPrefix(text, "_Working on it…_"))
	require.NotContains(t, text, "• 2")
	require.Contains(t, text, "• 3")
	require.Contains(t, text, "• 7")
}

func TestFooterText(t *testing.T) {
	require.Equal(t, "Answered from *sales* · <https://ui.example.com/org/sales/-/ai/c1|Continue in Rill>", footerText("sales", "https://ui.example.com/org/sales/-/ai/c1"))
	require.Equal(t, "Answered from *a&amp;b*", footerText("a&b", ""))
}

func TestOpenQueryLinks(t *testing.T) {
	answer := "Orders grew [12%](https://ui.example.com/org/sales/-/ai/c1/message/m1/-/open), see also [this](https://ui.example.com/org/sales/-/ai/c1/message/m2/-/open)."
	got := openQueryLinks(answer, map[string]string{"m1": `{"metrics_view":"orders","measures":[{"name":"total"}]}`})
	require.Contains(t, got, "[12%](https://ui.example.com/org/sales/-/open-query?query=%7B%22metrics_view%22%3A%22orders%22")
	require.NotContains(t, got, "/message/m1/")
	// A citation of a call that isn't known is kept.
	require.Contains(t, got, "[this](https://ui.example.com/org/sales/-/ai/c1/message/m2/-/open)")
}
