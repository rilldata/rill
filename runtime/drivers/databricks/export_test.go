package databricks

import (
	"net/http"

	"github.com/rilldata/rill/runtime/drivers"
)

// SetOBOTokenEndpoint sends the token exchanges of a connection with 'auth: obo' to a test server.
func SetOBOTokenEndpoint(h drivers.Handle, tokenURL string, client *http.Client) {
	c := h.(*connection)
	c.obo.tokenURL = tokenURL
	c.obo.client = client
}
