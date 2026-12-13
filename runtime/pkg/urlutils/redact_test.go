package urlutils

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedactURL(t *testing.T) {
	require.Equal(t, "https://bucket.s3.amazonaws.com/x.csv", RedactURL("https://user:pw@bucket.s3.amazonaws.com/x.csv?X-Amz-Signature=sig#frag"))
	require.Equal(t, "https://h/path", RedactURL("https://token@h/path"))
	require.Equal(t, "***", RedactURL("clickhouse://default:p%zz@host"))
	require.Equal(t, "***", RedactURL("not a url"))
}

func TestRedactError(t *testing.T) {
	require.NoError(t, RedactError(nil))

	// A parse error quotes the URL, and its reason can quote part of the password.
	_, err := url.Parse("clickhouse://default:p@ss%word@host:9440/db")
	err = RedactError(fmt.Errorf("failed to parse DSN: %w", err))
	require.NotContains(t, err.Error(), "ss%word")
	require.Contains(t, err.Error(), `failed to parse DSN: parse "***": invalid URL`)

	_, err = url.Parse("https://user:pa/ss@host")
	require.Contains(t, err.Error(), `invalid port ":pa"`)
	err = RedactError(err)
	require.NotContains(t, err.Error(), `":pa"`)
	require.NotContains(t, err.Error(), "pa/ss")

	// A request error keeps the host, which helps to debug it.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://storage.example.com/archive.tar.gz?X-Goog-Signature=sig-value", http.NoBody)
	require.NoError(t, err)
	_, err = http.DefaultClient.Do(req) //nolint:bodyclose // The request fails
	require.Error(t, err)
	err = RedactError(fmt.Errorf("download failed: %w", err))
	require.NotContains(t, err.Error(), "sig-value")
	require.Contains(t, err.Error(), `download failed: Get "https://storage.example.com": context canceled`)
	require.True(t, errors.Is(err, context.Canceled))
}
