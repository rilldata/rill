package server

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/mail"
	"strings"
	"time"

	"github.com/mitchellh/mapstructure"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// testEmailDNSTimeout bounds the SPF and DMARC lookups of SendTestEmail.
const testEmailDNSTimeout = 10 * time.Second

// SendTestEmail implements RuntimeService.
func (s *Server) SendTestEmail(ctx context.Context, req *runtimev1.SendTestEmailRequest) (*runtimev1.SendTestEmailResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
		attribute.String("args.connector", req.Connector),
	)

	if !auth.GetClaims(ctx, req.InstanceId).Can(runtime.EditRepo) {
		return nil, ErrForbidden
	}

	to, err := mail.ParseAddress(req.To)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid recipient %q: %v", req.To, err)
	}
	if (req.Connector == "") == (req.Properties == nil) {
		return nil, status.Error(codes.InvalidArgument, "either connector or properties must be set")
	}

	// Open the connector, or the unsaved connector the properties describe.
	var handle drivers.Handle
	if req.Connector != "" {
		h, release, err := s.runtime.AcquireHandle(ctx, req.InstanceId, req.Connector)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "failed to open connector %q: %v", req.Connector, err)
		}
		defer release()
		handle = h
	} else {
		if _, err := s.runtime.Instance(ctx, req.InstanceId); err != nil {
			return nil, err
		}
		// Host access comes from the runtime, like for saved connectors, so the caller can't use it to reach internal services.
		props := req.Properties.AsMap()
		props["allow_host_access"] = s.runtime.AllowHostAccess()
		h, err := drivers.Open(ctx, "smtp", "", req.InstanceId, props, nil, s.activity, s.logger)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid SMTP connector: %v", err)
		}
		defer h.Close()
		handle = h
	}
	sender, err := drivers.EmailSenderFor(req.Connector, handle)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	var cfg struct {
		Host string `mapstructure:"host"`
		From string `mapstructure:"from"`
	}
	if err := mapstructure.WeakDecode(handle.Config(), &cfg); err != nil {
		return nil, err
	}

	// Send the test email.
	res := &runtimev1.SendTestEmailResponse{Host: cfg.Host}
	start := time.Now()
	err = s.runtime.Email.WithSender(ctx, sender).SendInformational(&email.Informational{
		ToEmail: to.Address,
		ToName:  to.Name,
		Subject: "Test email from Rill",
		Body:    template.HTML(fmt.Sprintf("This is a test email sent through the SMTP server %s. Reports and alerts sent through it will come from the same address.", template.HTMLEscapeString(cfg.Host))),
	})
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.ErrorMessage = err.Error()
		var smtpErr *email.SMTPError
		if errors.As(err, &smtpErr) {
			res.FailedStep = string(smtpErr.Step)
		}
	} else {
		res.Accepted = true
	}

	// Check the DNS records receivers use to authenticate emails from the From domain.
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return res, nil
	}
	res.FromDomain = strings.ToLower(from.Address[strings.LastIndex(from.Address, "@")+1:])
	ctx, cancel := context.WithTimeout(ctx, testEmailDNSTimeout)
	defer cancel()

	spf := email.CheckSPF(ctx, net.DefaultResolver.LookupTXT, res.FromDomain, email.ProviderSPFInclude(cfg.Host))
	res.Spf = &runtimev1.SPFCheck{
		Record:           spf.Record,
		ExpectedInclude:  spf.ExpectedInclude,
		IncludesExpected: spf.IncludesExpected,
	}
	if spf.Err != nil {
		res.Spf.ErrorMessage = spf.Err.Error()
	}

	dmarc := email.CheckDMARC(ctx, net.DefaultResolver.LookupTXT, res.FromDomain)
	res.Dmarc = &runtimev1.DMARCCheck{
		Domain: dmarc.Domain,
		Record: dmarc.Record,
		Policy: dmarc.Policy,
	}
	if dmarc.Err != nil {
		res.Dmarc.ErrorMessage = dmarc.Err.Error()
	}

	return res, nil
}
