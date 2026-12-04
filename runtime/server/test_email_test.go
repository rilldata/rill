package server_test

import (
	"fmt"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestSendTestEmail(t *testing.T) {
	smtpCfg := testruntime.AcquireConnector(t, "mailpit")
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"connectors/acme_smtp.yaml": fmt.Sprintf(`
type: connector
driver: smtp
host: %s
port: %s
username: %s
password: %s
tls_mode: none
from: reports@example.com
from_name: Acme Analytics
`, smtpCfg["host"], smtpCfg["port"], smtpCfg["username"], smtpCfg["password"]),
		},
	})
	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	editorCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{UserID: "u", Permissions: []runtime.Permission{runtime.ReadObjects, runtime.EditRepo}})

	t.Run("sends through a connector of the project", func(t *testing.T) {
		res, err := srv.SendTestEmail(editorCtx, &runtimev1.SendTestEmailRequest{InstanceId: instanceID, Connector: "acme_smtp", To: "Jane <jane@example.com>"})
		require.NoError(t, err)
		require.True(t, res.Accepted)
		require.Equal(t, smtpCfg["host"], res.Host)
		require.Empty(t, res.ErrorMessage)
		require.Equal(t, "example.com", res.FromDomain)

		msgs := testruntime.MailpitMessages(t, smtpCfg)
		require.Len(t, msgs, 1)
		require.Equal(t, "Test email from Rill", msgs[0].Subject)
		require.Equal(t, []testruntime.MailpitAddress{{Name: "Jane", Address: "jane@example.com"}}, msgs[0].To)
	})

	t.Run("reports the failed step for unsaved properties", func(t *testing.T) {
		props, err := structpb.NewStruct(map[string]any{
			"host":      smtpCfg["host"],
			"port":      smtpCfg["port"],
			"username":  smtpCfg["username"],
			"password":  "wrong",
			"tls_mode":  "none",
			"from":      "reports@example.com",
			"from_name": "Acme Analytics",
		})
		require.NoError(t, err)
		res, err := srv.SendTestEmail(editorCtx, &runtimev1.SendTestEmailRequest{InstanceId: instanceID, Properties: props, To: "jane@example.com"})
		require.NoError(t, err)
		require.False(t, res.Accepted)
		require.Equal(t, "auth", res.FailedStep)
		require.Contains(t, res.ErrorMessage, "the SMTP server rejected the login: 535")
		require.Len(t, testruntime.MailpitMessages(t, smtpCfg), 1)
	})

	t.Run("refuses private addresses without host access", func(t *testing.T) {
		rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
			DisableHostAccess: true,
			Files:             map[string]string{"rill.yaml": ""},
		})
		srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
		require.NoError(t, err)
		// The properties can't turn host access on.
		props := map[string]any{
			"host":              "127.0.0.1",
			"port":              25,
			"from":              "reports@example.com",
			"from_name":         "Acme Analytics",
			"allow_host_access": true,
		}
		propsStruct, err := structpb.NewStruct(props)
		require.NoError(t, err)
		res, err := srv.SendTestEmail(editorCtx, &runtimev1.SendTestEmailRequest{InstanceId: instanceID, Properties: propsStruct, To: "jane@example.com"})
		require.NoError(t, err)
		require.False(t, res.Accepted)
		require.Equal(t, "connect", res.FailedStep)
		require.Contains(t, res.ErrorMessage, "resolves to a private address")

		// Nor can they send without encryption.
		props["tls_mode"] = "none"
		propsStruct, err = structpb.NewStruct(props)
		require.NoError(t, err)
		_, err = srv.SendTestEmail(editorCtx, &runtimev1.SendTestEmailRequest{InstanceId: instanceID, Properties: propsStruct, To: "jane@example.com"})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.ErrorContains(t, err, `tls_mode "none" is only allowed for local test servers`)
	})

	t.Run("requires edit access", func(t *testing.T) {
		viewerCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{UserID: "u", Permissions: []runtime.Permission{runtime.ReadObjects}})
		_, err := srv.SendTestEmail(viewerCtx, &runtimev1.SendTestEmailRequest{InstanceId: instanceID, Connector: "acme_smtp", To: "jane@example.com"})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	})
}
