package bigquery

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestToBigQueryLabels(t *testing.T) {
	manyAttrs := make(map[string]string)
	for i := range 70 {
		manyAttrs[fmt.Sprintf("key_%02d", i)] = "v"
	}

	tests := []struct {
		name  string
		attrs map[string]string
		want  map[string]string
	}{
		{
			name:  "sanitizes keys and values",
			attrs: map[string]string{"Rill.User": "Jane.Doe@Example.com", "team-id": "a_b-9", "dept": "<no value>", "empty": ""},
			want:  map[string]string{"rill_user": "jane_doe_example_com", "team-id": "a_b-9", "dept": "_no_value_", "empty": ""},
		},
		{
			name:  "truncates to 63 characters",
			attrs: map[string]string{strings.Repeat("k", 70): strings.Repeat("v", 70)},
			want:  map[string]string{strings.Repeat("k", 63): strings.Repeat("v", 63)},
		},
		{
			name:  "skips keys not starting with a letter",
			attrs: map[string]string{"1st": "a", "_x": "b", "ok": "c"},
			want:  map[string]string{"ok": "c"},
		},
		{
			name:  "first key in sorted order wins a collision",
			attrs: map[string]string{"User": "a", "user": "b"},
			want:  map[string]string{"user": "a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, toBigQueryLabels(tt.attrs))
		})
	}

	labels := toBigQueryLabels(manyAttrs)
	require.Len(t, labels, 64)
	require.Contains(t, labels, "key_63")
	require.NotContains(t, labels, "key_64")
}
