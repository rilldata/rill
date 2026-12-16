package server

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateRuntimeVersion(t *testing.T) {
	hash := "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		version string
		valid   bool
	}{
		{"latest", true},
		{"0.50.1", true},
		{"v0.50.1", true},
		{"v0.50.1-rc1", true},
		{hash, true},
		{"", false},
		{"latest\n", false},
		{"0.50.1\n", false},
		{"0.50.1 ", false},
		{"abcdef0123", false},
		// A full hash followed or preceded by text that would alter a YAML template.
		{hash + "\"\n        command: [\"sh\", \"-c\", \"id\"]\n        image: \"attacker/image:latest", false},
		{hash + "\nfoo: bar", false},
		{"x\n" + hash, false},
		{hash + " " + hash, false},
		// Values that aren't valid Docker image tags or don't match the documented forms.
		{"v0.50.1+build", false},
		{"~0.50.1", false},
		{"0.50", false},
		{"v1", false},
		{"0.50.1.2", false},
		{"0.50.1-", false},
		{"V0.50.1", false},
		{"0.50.1~rc1", false},
		{"0123456789abcdef0123456789abcdef01234567-amd64", false},
		{"0123456789ABCDEF0123456789ABCDEF01234567", false},
		{"v0.50.1-" + strings.Repeat("a", 121), false},
		{"v0.50.1-" + strings.Repeat("a", 120), true},
	}
	for _, tt := range tests {
		err := validateRuntimeVersion(tt.version)
		if tt.valid {
			require.NoError(t, err, "version %q", tt.version)
		} else {
			require.Error(t, err, "version %q", tt.version)
		}
	}
}
