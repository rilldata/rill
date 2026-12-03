package admin

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v71/github"
	"github.com/hashicorp/golang-lru/simplelru"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstallationTokenRepositoryRestriction(t *testing.T) {
	// Fake Github API that records the options of every installation token request.
	var mu sync.Mutex
	var requests []*github.InstallationTokenOptions
	tokenRequests := func() []*github.InstallationTokenOptions {
		mu.Lock()
		defer mu.Unlock()
		return requests
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/app/installations/10/access_tokens", r.URL.Path)
		opts := &github.InstallationTokenOptions{}
		if r.ContentLength != 0 {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(opts))
		}

		mu.Lock()
		requests = append(requests, opts)
		n := len(requests)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"token":      fmt.Sprintf("token-%d", n),
			"expires_at": time.Now().Add(time.Hour),
		}))
	}))
	defer srv.Close()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	atr := ghinstallation.NewAppsTransportFromPrivateKey(http.DefaultTransport, 1, key)
	atr.BaseURL = srv.URL

	lru, err := simplelru.NewLRU(100, nil)
	require.NoError(t, err)
	g := &githubClient{
		appID:             1,
		appTransport:      atr,
		installationCache: lru,
	}

	// A token for a repository must be restricted to exactly that repository.
	_, _, err = g.InstallationToken(t.Context(), 10, 100)
	require.NoError(t, err)
	_, _, err = g.InstallationToken(t.Context(), 10, 200)
	require.NoError(t, err)

	// A client without a repository is not restricted.
	_, _, err = g.token(t.Context(), g.InstallationClient(10, nil))
	require.NoError(t, err)

	reqs := tokenRequests()
	require.Len(t, reqs, 3)
	require.Equal(t, []int64{100}, reqs[0].RepositoryIDs)
	require.Equal(t, []int64{200}, reqs[1].RepositoryIDs)
	require.Empty(t, reqs[2].RepositoryIDs)

	// A cached client keeps its restriction and does not request a new token.
	_, _, err = g.InstallationToken(t.Context(), 10, 100)
	require.NoError(t, err)
	require.Len(t, tokenRequests(), 3)
}
