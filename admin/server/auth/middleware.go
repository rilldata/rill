package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	grpc_middleware "github.com/grpc-ecosystem/go-grpc-middleware"
	"github.com/grpc-ecosystem/go-grpc-middleware/util/metautils"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/authtoken"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.21.0"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// embedTokenAllowedMethods are the gRPC methods that embed tokens are allowed to call.
// Embed users are untrusted outside users, but many handlers only check the ReadProject or ReadProd permissions that embed tokens have.
// So we deny embed tokens by default, and handlers on this list must do their own checks for embed users.
var embedTokenAllowedMethods = map[string]bool{
	adminv1.AdminService_CreateReport_FullMethodName:       true,
	adminv1.AdminService_EditReport_FullMethodName:         true,
	adminv1.AdminService_DeleteReport_FullMethodName:       true,
	adminv1.AdminService_TriggerReport_FullMethodName:      true,
	adminv1.AdminService_UnsubscribeReport_FullMethodName:  true,
	adminv1.AdminService_CreateAlert_FullMethodName:        true,
	adminv1.AdminService_EditAlert_FullMethodName:          true,
	adminv1.AdminService_DeleteAlert_FullMethodName:        true,
	adminv1.AdminService_ListPersonalFiles_FullMethodName:  true,
	adminv1.AdminService_CreatePersonalFile_FullMethodName: true,
	adminv1.AdminService_GetPersonalFile_FullMethodName:    true,
	adminv1.AdminService_EditPersonalFile_FullMethodName:   true,
	adminv1.AdminService_DeletePersonalFile_FullMethodName: true,
	adminv1.AdminService_ListBookmarks_FullMethodName:      true,
	adminv1.AdminService_GetBookmark_FullMethodName:        true,
	adminv1.AdminService_CreateBookmark_FullMethodName:     true,
	adminv1.AdminService_UpdateBookmark_FullMethodName:     true,
	adminv1.AdminService_RemoveBookmark_FullMethodName:     true,
}

// Annotator is a gRPC-gateway annotator that moves access tokens in HTTP cookies to the "authorization" gRPC metadata.
func (a *Authenticator) Annotator(ctx context.Context, r *http.Request) metadata.MD {
	// Get auth cookie
	sess := a.cookies.Get(r, cookieName)
	// Get access token from cookie and pretend it's a bearer token
	token, ok := sess.Values[cookieFieldAccessToken].(string)
	if ok && token != "" {
		return metadata.Pairs("authorization", fmt.Sprintf("Bearer %s", token))
	}

	return metadata.Pairs()
}

// UnaryServerInterceptor is a middleware for setting claims on runtime server requests.
// It authenticates the user and acquires the claims using the bearer token in the "authorization" request metadata field.
// If no bearer token is found, it will still succeed, setting anonClaims on the request.
// The assigned claims can be retrieved using GetClaims. If the interceptor succeeds, a Claims value is guaranteed to be set on the ctx.
func (a *Authenticator) UnaryServerInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
		authHeader := metautils.ExtractIncoming(ctx).Get("authorization")
		newCtx, err := a.parseClaimsFromBearer(ctx, authHeader)
		if err != nil {
			return nil, status.Error(codes.Unauthenticated, err.Error())
		}

		if GetClaims(newCtx).OwnerType() == OwnerTypeEmbed && !embedTokenAllowedMethods[info.FullMethod] {
			return nil, status.Error(codes.PermissionDenied, "embed tokens are not allowed to call this method")
		}

		return handler(newCtx, req)
	}
}

// StreamServerInterceptor is the streaming variant of UnaryServerInterceptor.
func (a *Authenticator) StreamServerInterceptor() grpc.StreamServerInterceptor {
	return func(srv interface{}, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		authHeader := metautils.ExtractIncoming(ss.Context()).Get("authorization")
		newCtx, err := a.parseClaimsFromBearer(ss.Context(), authHeader)
		if err != nil {
			return status.Error(codes.Unauthenticated, err.Error())
		}

		if GetClaims(newCtx).OwnerType() == OwnerTypeEmbed {
			return status.Error(codes.PermissionDenied, "embed tokens are not allowed to call this method")
		}

		wrapped := grpc_middleware.WrapServerStream(ss)
		wrapped.WrappedContext = newCtx

		return handler(srv, wrapped)
	}
}

// CookieToAuthHeader is a middleware that reads the access token from the cookie and sets it in the "Authorization" header
// only if the Authorization header isn't already present.
func (a *Authenticator) CookieToAuthHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			sess := a.cookies.Get(r, cookieName)
			authToken, ok := sess.Values[cookieFieldAccessToken].(string)
			if ok && authToken != "" {
				r.Header.Set("Authorization", fmt.Sprintf("Bearer %s", authToken))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// HTTPMiddleware is a HTTP middleware variant of UnaryServerInterceptor.
// It additionally supports reading access tokens from cookies.
// It should be used for non-gRPC HTTP endpoints (CookieAuthAnnotator takes care of handling cookies in gRPC-gateway requests).
func (a *Authenticator) HTTPMiddleware(next http.Handler) http.Handler {
	return a.httpMiddleware(next, false)
}

// HTTPMiddlewareLenient is a lenient variant of HTTPMiddleware.
// If the authoriztion header is malformed or invalid, it will still succeed, setting anonClaims on the request.
func (a *Authenticator) HTTPMiddlewareLenient(next http.Handler) http.Handler {
	return a.httpMiddleware(next, true)
}

// CookieRefreshMiddleware is a middleware that refreshes the auth cookie.
// This enables us to do rolling cookie refreshes so we can have a relatively short cookie max age (browserSessionTTL).
// Once per day we refresh the auth token TTL if it's still valid.
func (a *Authenticator) CookieRefreshMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := a.cookies.Get(r, cookieName)
		if authToken, ok := sess.Values[cookieFieldAccessToken].(string); ok && authToken != "" {
			validatedToken, err := a.admin.ValidateAuthToken(r.Context(), authToken)
			if err != nil {
				// Token validation failures can be due to expiry or transient context issues.
				// Clear the cookie and continue down the chain rather than failing the request.
				delete(sess.Values, cookieFieldAccessToken)
				a.logger.Warn("failed to validate auth token", zap.Error(err), observability.ZapCtx(r.Context()))
			} else {
				if err := a.admin.ExtendBrowserSessionAuthToken(r.Context(), validatedToken, browserSessionTTL, browserSessionTTLRefreshThreshold); err != nil {
					a.logger.Warn("failed to extend browser session auth token TTL", zap.Error(err), observability.ZapCtx(r.Context()))
				}
			}

			// Re-save the cookie to refresh its expiration after successful validation.
			if err := sess.Save(r, w); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// httpMiddleware is the actual implementation of HTTPMiddleware and HTTPMiddlewareLenient.
func (a *Authenticator) httpMiddleware(next http.Handler, lenient bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Handle authorization header
		authHeader := r.Header.Get("Authorization")
		if authHeader != "" {
			newCtx, err := a.parseClaimsFromBearer(r.Context(), authHeader)
			if err != nil {
				// In lenient mode, we set anonClaims.
				if lenient {
					newCtx := WithClaims(r.Context(), anonClaims{})
					next.ServeHTTP(w, r.WithContext(newCtx))
					return
				}

				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}

			next.ServeHTTP(w, r.WithContext(newCtx))
			return
		}

		// There was no authorization header. Try reading an access token from cookies.
		sess := a.cookies.Get(r, cookieName)
		authToken, ok := sess.Values[cookieFieldAccessToken].(string)
		if ok && authToken != "" {
			newCtx, err := a.parseClaimsFromToken(r.Context(), authToken)
			if err != nil {
				// In lenient mode, we set anonClaims.
				if lenient {
					newCtx := WithClaims(r.Context(), anonClaims{})
					next.ServeHTTP(w, r.WithContext(newCtx))
					return
				}

				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}

			next.ServeHTTP(w, r.WithContext(newCtx))
			return
		}

		// No token was found. Set anonClaims.
		newCtx := WithClaims(r.Context(), anonClaims{})
		next.ServeHTTP(w, r.WithContext(newCtx))
	})
}

func (a *Authenticator) parseClaimsFromBearer(ctx context.Context, authorizationHeader string) (context.Context, error) {
	// If authorization header is not set, we set anonClaims.
	if authorizationHeader == "" {
		ctx = WithClaims(ctx, anonClaims{})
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

	return a.parseClaimsFromToken(ctx, bearerToken)
}

func (a *Authenticator) parseClaimsFromToken(ctx context.Context, token string) (context.Context, error) {
	// Embed tokens are JWTs, which unlike other auth tokens don't have the auth token prefix.
	if !strings.HasPrefix(token, authtoken.Prefix+"_") {
		embedToken, err := a.admin.ValidateEmbedToken(token)
		if err != nil {
			return nil, err
		}
		// Embed tokens are stateless, so check that the embed user still exists, isn't being deleted, and wasn't recreated since the token was issued.
		// This stops a deleted user from creating new resources with a token issued before the deletion.
		embedUser, err := a.admin.DB.FindEmbedUser(ctx, embedToken.EmbedUserID)
		if err != nil {
			if errors.Is(err, database.ErrNotFound) {
				return nil, errors.New("embed user not found")
			}
			return nil, err
		}
		if embedToken.EmbedUserCreatedOn != 0 {
			if embedToken.EmbedUserCreatedOn != embedUser.CreatedOn.UnixMicro() {
				return nil, errors.New("embed user not found")
			}
		} else {
			// Tokens issued before the creation time was added to them must have been issued after the user was created.
			// JWT times have second precision, so a token issued in the same second the user was recreated is accepted.
			if embedToken.IssuedAt == nil || embedToken.IssuedAt.Before(embedUser.CreatedOn.Truncate(time.Second)) {
				return nil, errors.New("embed user not found")
			}
		}
		return WithClaims(ctx, &embedClaims{token: embedToken, admin: a.admin}), nil
	}

	// Validate token against database
	validated, err := a.admin.ValidateAuthToken(ctx, token)
	if err != nil {
		return nil, err
	}

	// Set claims
	claims := newAuthTokenClaims(validated, a.admin)
	ctx = WithClaims(ctx, claims)

	// Set user ID in span and request log
	if claims.OwnerType() == OwnerTypeUser {
		observability.AddRequestAttributes(ctx, semconv.EnduserID(claims.OwnerID()))
		// If a superuser is assuming this user, record the superuser's own ID.
		if assumedByUserID, ok := claims.AssumedByUserID(); ok {
			observability.AddRequestAttributes(ctx, attribute.String("auth.assumed_by_user_id", assumedByUserID))
		}
	}

	return ctx, nil
}
