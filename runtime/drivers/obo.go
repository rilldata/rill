package drivers

import (
	"context"
	"errors"
)

// ErrOBOUserRequired is returned when a connector runs queries on behalf of the signed-in user,
// but there is no signed-in user to run them as, such as for anonymous viewers, embeds, alerts and reports.
var ErrOBOUserRequired = errors.New("the connector runs queries as the signed-in user, but there is no signed-in user")

// OBOCaller is the user that a request's queries run as, on connectors that query on behalf of the signed-in user (OBO).
type OBOCaller struct {
	// Email identifies the user in the external system. It is empty if the request has no user.
	Email string
	// ServiceFallback lets requests without a user query with the connector's service credential.
	// It is only set where auth is disabled (Rill Developer), which has no signed-in users.
	ServiceFallback bool
}

type oboCallerKey struct{}

// WithOBOCaller returns a context whose queries run as the caller on connectors that query on behalf of the signed-in user.
func WithOBOCaller(ctx context.Context, c *OBOCaller) context.Context {
	return context.WithValue(ctx, oboCallerKey{}, c)
}

// OBOCallerFromContext returns the caller set with WithOBOCaller, or nil.
// Background work, such as reconciling resources, alerts and reports, has none.
func OBOCallerFromContext(ctx context.Context) *OBOCaller {
	c, _ := ctx.Value(oboCallerKey{}).(*OBOCaller)
	return c
}

// OBOStore is implemented by handles whose connector can query on behalf of the signed-in user.
type OBOStore interface {
	// UsesOBO reports whether queries run on behalf of the signed-in user.
	UsesOBO() bool
}

// UsesOBO reports whether a handle queries on behalf of the signed-in user.
// The results of its queries depend on the user, so they must never be cached or shared across users.
func UsesOBO(h any) bool {
	s, ok := h.(OBOStore)
	return ok && s.UsesOBO()
}
