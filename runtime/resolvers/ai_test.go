package resolvers

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAlertReason(t *testing.T) {
	// The summary is the reason
	require.Equal(t, "Revenue dropped 40%.", alertReason("<summary>Revenue dropped 40%.</summary>\n\nIn detail, ..."))

	// Without a summary, a short analysis is the reason as is
	require.Equal(t, "Revenue dropped 40%.", alertReason("\nRevenue dropped 40%.\n"))

	// and a long one is cut, without splitting a character
	reason := alertReason(strings.Repeat("é", 600))
	require.Equal(t, strings.Repeat("é", alertReasonMaxRunes-3)+"...", reason)
	require.Len(t, []rune(reason), alertReasonMaxRunes)
}
