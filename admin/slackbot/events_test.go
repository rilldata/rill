package slackbot

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStripMentions(t *testing.T) {
	require.Equal(t, "top countries last week", stripMentions("<@UBOT> top countries  last week <@UBOT>", "UBOT"))
	require.Equal(t, "ask <@U2> too", stripMentions("<@UBOT>ask <@U2> too", "UBOT"))
}
