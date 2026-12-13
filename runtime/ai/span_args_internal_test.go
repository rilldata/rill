package ai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpanArgs(t *testing.T) {
	tt := []struct {
		tool string
		args string
		want string
	}{
		{WriteFileName, `{"path":"/.env","contents":"connector.x.api=v"}`, `{"path":"/.env","contents":"***"}`},
		{WriteFileName, `{"path":"/.dev.env","contents":"x=v"}`, `{"path":"/.dev.env","contents":"***"}`},
		{WriteFileName, `{"path":"/models/m.sql","contents":"SELECT 1"}`, `{"path":"/models/m.sql","contents":"SELECT 1"}`},
		{WriteFileName, `{"path":"/.env","remove":true}`, `{"path":"/.env","remove":true}`},
		{ReadFileName, `{"path":"/.env"}`, `{"path":"/.env"}`},
	}
	for _, tc := range tt {
		require.Equal(t, tc.want, spanArgs(tc.tool, []byte(tc.args)), tc.args)
	}
}
