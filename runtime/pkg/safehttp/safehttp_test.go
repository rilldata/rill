package safehttp

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSafeDialRejectsPrivateAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")

	// The test server listens on 127.0.0.1, which hosted services must never reach
	_, err := NewTransport(false, time.Second).DialContext(t.Context(), "tcp", addr)
	require.ErrorContains(t, err, "private address")

	// Rill Developer may reach local servers
	conn, err := NewTransport(true, time.Second).DialContext(t.Context(), "tcp", addr)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

}

func TestIsPrivateIP(t *testing.T) {
	for ip, private := range map[string]bool{
		"169.254.169.254":      true,
		"::1":                  true,
		"fd00::1":              true,
		"10.1.2.3":             true,
		"100.64.0.1":           true, // Carrier-grade NAT, used for pods
		"0.0.0.0":              true,
		"198.18.0.1":           true,
		"::ffff:127.0.0.1":     true, // IPv4-mapped
		"::a9fe:a9fe":          true, // IPv4-compatible 169.254.169.254
		"64:ff9b::a9fe:a9fe":   true, // NAT64 of 169.254.169.254
		"2002:a9fe:a9fe::1":    true, // 6to4 of 169.254.169.254
		"2001::1":              true, // Teredo
		"93.184.216.34":        false,
		"64:ff9b::5db8:d822":   false, // NAT64 of 93.184.216.34
		"2606:4700::6810:84e5": false,
	} {
		require.Equal(t, private, isPrivateIP(net.ParseIP(ip)), ip)
	}

	// Deployments can deny internal ranges that look public, and allow private ranges, but denied ranges take precedence.
	t.Cleanup(func() {
		require.NoError(t, SetDeniedPrefixes(nil))
		require.NoError(t, SetAllowedPrefixes(nil))
	})
	require.NoError(t, SetDeniedPrefixes([]string{"34.118.224.0/20"}))
	require.True(t, isPrivateIP(net.ParseIP("34.118.230.1")))
	require.NoError(t, SetAllowedPrefixes([]string{"10.0.0.0/8", "34.118.224.0/20"}))
	require.False(t, isPrivateIP(net.ParseIP("10.1.2.3")))
	require.True(t, isPrivateIP(net.ParseIP("34.118.230.1")))
	require.True(t, isPrivateIP(net.ParseIP("169.254.169.254")))
	require.Error(t, SetAllowedPrefixes([]string{"10.0.0.0"}))
}

// TestProxy checks the proxy that DuckDB's HTTP requests go through in hosted deployments.
func TestProxy(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("plain " + r.Host))
	}))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("tls"))
	}))
	defer tls.Close()

	addr, err := ProxyAddress()
	require.NoError(t, err)
	proxyURL := &url.URL{Scheme: "http", Host: addr}
	transport := tls.Client().Transport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(proxyURL)
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	get := func(u string) (int, string) {
		res, err := client.Get(u)
		require.NoError(t, err, u)
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res.StatusCode, string(body)
	}

	// The test servers listen on 127.0.0.1, so the proxy refuses to connect to them, for plain requests and CONNECT tunnels.
	status, body := get(plain.URL)
	require.Equal(t, http.StatusForbidden, status)
	require.Contains(t, body, "private")
	_, err = client.Get(tls.URL)
	require.ErrorContains(t, err, "Forbidden")

	// It only acts as a proxy.
	res, err := http.Get(proxyURL.String() + "/x")
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	require.Equal(t, http.StatusBadRequest, res.StatusCode)

	// Once the deployment allows the address, both kinds of requests reach it.
	require.NoError(t, SetAllowedPrefixes([]string{"127.0.0.1/32"}))
	t.Cleanup(func() { require.NoError(t, SetAllowedPrefixes(nil)) })
	status, body = get(plain.URL)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "plain "+strings.TrimPrefix(plain.URL, "http://"), body)
	status, body = get(tls.URL)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "tls", body)
}

func TestTransportProxy(t *testing.T) {
	// A proxy would be dialed instead of the destination, so hosted services must not use one
	require.Nil(t, NewTransport(false, time.Second).Proxy)

	// Rill Developer keeps honoring the HTTP(S)_PROXY environment variables
	require.NotNil(t, NewTransport(true, time.Second).Proxy)
}
