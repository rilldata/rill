package server

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRuntimeTokenTTLSeconds(t *testing.T) {
	// Expired tokens have no TTL left.
	require.Equal(t, uint32(0), runtimeTokenTTLSeconds(time.Now().Add(-time.Minute)))
	require.Equal(t, uint32(0), runtimeTokenTTLSeconds(time.Now().Add(500*time.Millisecond)))

	// The TTL is rounded down to the whole seconds left until the JWT's expiry claim, which is rounded down to whole seconds too.
	ttl := runtimeTokenTTLSeconds(time.Now().Add(time.Hour))
	require.LessOrEqual(t, ttl, uint32(3599))
	require.GreaterOrEqual(t, ttl, uint32(3598))
}
