package pinot

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestLookupEscapesTableName checks that Lookup sends the request's table name as one path segment,
// so a name with slashes or a query string cannot make it call another controller endpoint.
func TestLookupEscapesTableName(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"schemaName":"s","dimensionFieldSpecs":[{"name":"a","dataType":"STRING"}]}`))
	}))
	t.Cleanup(srv.Close)
	c := &connection{schemaURL: srv.URL, logger: zap.NewNop()}

	names := []string{
		"plain_table",
		"../../users",
		"x/schema?y=",
		"a b#c",
		"%2e%2e",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			tbl, err := c.Lookup(t.Context(), "", "", name)
			require.NoError(t, err)
			require.Equal(t, name, tbl.Name)
			require.Equal(t, "/tables/"+url.PathEscape(name)+"/schema", gotPath)
			require.Empty(t, gotQuery)
		})
	}
}
