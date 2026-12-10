package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v4"
	grpc_middleware "github.com/grpc-ecosystem/go-grpc-middleware"
	"github.com/grpc-ecosystem/go-grpc-middleware/util/metautils"
	gateway "github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/observability"
	semconv "go.opentelemetry.io/otel/semconv/v1.21.0"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// claimsContextKey is used to set and get Claims on a request context.
type claimsContextKey struct{}

// GetClaims retrieves Claims from a request context.
// The instanceID is optional, but if provided, the permissions in the result will be scoped to that instance.
// It should only be used in handlers intercepted by UnaryServerInterceptor or StreamServerInterceptor.
func GetClaims(ctx context.Context, instanceID string) *runtime.SecurityClaims {
	cp, ok := ctx.Value(claimsContextKey{}).(ClaimsProvider)
	if !ok {
		return nil
	}

	return cp.Claims(instanceID)
}

// WithClaims wraps a context with the given claims.
// It mimics the result of parsing a JWT using a middleware. It should only be used in tests.
// NOTE: We should remove this when the server tests support interceptors.
func WithClaims(ctx context.Context, claims *runtime.SecurityClaims) context.Context {
	return withClaimsProvider(ctx, wrappedClaims{claims: claims}, true)
}

// withClaimsProvider adds a ClaimsProvider to the context, for later retrieval with GetClaims.
// It also sets who the request's queries run as on connectors that query on behalf of the signed-in user.
func withClaimsProvider(ctx context.Context, cp ClaimsProvider, authEnabled bool) context.Context {
	ctx = context.WithValue(ctx, claimsContextKey{}, cp)
	return WithOBOCaller(ctx, cp.Claims(""), authEnabled)
}

// WithOBOCaller returns a context whose queries run as the claims' user on connectors that query on behalf of the signed-in user (OBO).
// With auth enabled, that is the user whose own access the claims carry, if any.
// With auth disabled (Rill Developer), there are no signed-in users,
// so queries run as the user mocked with "View as", or else with the connector's service credential.
func WithOBOCaller(ctx context.Context, claims *runtime.SecurityClaims, authEnabled bool) context.Context {
	if !authEnabled {
		email, _ := claims.UserAttributes["email"].(string)
		return drivers.WithOBOCaller(ctx, &drivers.OBOCaller{Email: email, ServiceFallback: true})
	}
	if claims.OBOEmail == "" {
		// Overrides any caller set on ctx before.
		return drivers.WithOBOCaller(ctx, nil)
	}
	return drivers.WithOBOCaller(ctx, &drivers.OBOCaller{Email: claims.OBOEmail})
}

// UnaryServerInterceptor is a middleware for setting claims on runtime server requests.
// The assigned claims can be retrieved using GetClaims. If the interceptor succeeds, a Claims value is guaranteed to be set on the ctx.
// The claim parsing logic is as follows
// - When aud is nil, auth is considered disabled. We set a Claims that allows all actions (openClaims).
// - When aud is not nil, we set a Claims based on a JWT set as a bearer token in the authorization header (jwtClaims).
// - When aud is not nil and no authorization header is passed, we set a Claims that denies any action (anonClaims).
func UnaryServerInterceptor(aud *Audience) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
		authHeader := metautils.ExtractIncoming(ctx).Get("authorization")
		newCtx, err := parseClaims(ctx, aud, authHeader)
		if err != nil {
			return nil, status.Error(codes.Unauthenticated, err.Error())
		}

		return handler(newCtx, req)
	}
}

// StreamServerInterceptor is the streaming variant of UnaryServerInterceptor.
func StreamServerInterceptor(aud *Audience) grpc.StreamServerInterceptor {
	return func(srv interface{}, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		authHeader := metautils.ExtractIncoming(ss.Context()).Get("authorization")
		newCtx, err := parseClaims(ss.Context(), aud, authHeader)
		if err != nil {
			return status.Error(codes.Unauthenticated, err.Error())
		}

		wrapped := grpc_middleware.WrapServerStream(ss)
		wrapped.WrappedContext = newCtx

		return handler(srv, wrapped)
	}
}

// GatewayMiddleware is a gRPC-gateway middleware variant of UnaryServerInterceptor.
// It should be used for non-gRPC HTTP endpoints mounted directly on the gRPC-gateway mux.
func GatewayMiddleware(aud *Audience, next gateway.HandlerFunc) gateway.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request, pathParams map[string]string) {
		authHeader := r.Header.Get("Authorization")
		newCtx, err := parseClaims(r.Context(), aud, authHeader)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}

		next(w, r.WithContext(newCtx), pathParams)
	}
}

// HTTPMiddleware is a HTTP middleware variant of UnaryServerInterceptor.
// It should be used for non-gRPC HTTP endpoints.
func HTTPMiddleware(aud *Audience, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		newCtx, err := parseClaims(r.Context(), aud, authHeader)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r.WithContext(newCtx))
	})
}

func parseClaims(ctx context.Context, aud *Audience, authorizationHeader string) (context.Context, error) {
	// When aud == nil, it means auth is disabled.
	if aud == nil {
		// Requests without a Rill dev JWT get open claims since auth is disabled.
		openClaims := wrappedClaims{
			claims: &runtime.SecurityClaims{
				UserAttributes: map[string]any{"admin": true, "email": "", "name": ""},
				Permissions:    runtime.AllPermissions,
				SkipChecks:     true,
			},
		}
		if authorizationHeader == "" {
			return withClaimsProvider(ctx, openClaims, false), nil
		}

		// If auth header is set when auth is disabled, parse it as a devJWTClaims without verifying the signature.
		bearerToken := ""
		if len(authorizationHeader) >= 6 && strings.EqualFold(authorizationHeader[0:6], "bearer") {
			bearerToken = strings.TrimSpace(authorizationHeader[6:])
		}
		if bearerToken == "" {
			return nil, errors.New("no bearer token found in authorization header")
		}
		claims := &devJWTClaims{}
		_, _, err := jwt.NewParser().ParseUnverified(bearerToken, claims)
		if err != nil {
			return nil, err
		}

		// Auth proxies in front of Rill Developer can add an Authorization header with their own (non-Rill) JWT.
		// Dev JWTs issued by IssueDevJWT always have permissions, so a JWT without any is not ours: treat it as if no header was set.
		// Otherwise the user isn't an admin, and admin-only resources (models, connectors, the project parser) are hidden from them.
		if len(claims.Permissions) == 0 {
			return withClaimsProvider(ctx, openClaims, false), nil
		}
		return withClaimsProvider(ctx, claims, false), nil
	}

	// If authorization header is not set, it's an anonymous user so we set empty claims with no permissions.
	if authorizationHeader == "" {
		ctx = withClaimsProvider(ctx, wrappedClaims{
			claims: &runtime.SecurityClaims{
				UserAttributes: map[string]any{},
			},
		}, true)
		return ctx, nil
	}

	// Extract bearer token
	bearerToken := ""
	if len(authorizationHeader) >= 6 && strings.EqualFold(authorizationHeader[0:6], "bearer") {
		bearerToken = strings.TrimSpace(authorizationHeader[6:])
	}
	if bearerToken == "" {
		return nil, errors.New("no bearer token found in authorization header")
	}

	// Parse, validate and set claims from JWT
	claims, err := aud.ParseAndValidate(bearerToken)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			// The JWT library appends the expiration duration to the error message, which looks messy/ungrouped in observability.
			// This is a workaround to remove the expiration duration from the error message.
			return nil, status.Error(codes.Unauthenticated, "jwt is expired")
		}
		return nil, err
	}

	// Set user ID in span and request log
	observability.AddRequestAttributes(ctx, semconv.EnduserID(claims.Claims("").UserID))

	ctx = withClaimsProvider(ctx, claims, true)
	return ctx, nil
}
