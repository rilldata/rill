package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-redis/redis_rate/v10"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// RenderNotificationTemplate implements runtimev1.RuntimeServiceServer.
func (s *Server) RenderNotificationTemplate(ctx context.Context, req *runtimev1.RenderNotificationTemplateRequest) (*runtimev1.RenderNotificationTemplateResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
		attribute.String("args.template", req.Template),
		attribute.String("args.kind", req.Sample.GetKind().String()),
	)
	s.addInstanceRequestAttributes(ctx, req.InstanceId)

	// Everyone who can see the project's reports and alerts can preview their emails, since people who schedule them pick a template.
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.ReadObjects) {
		return nil, ErrForbidden
	}

	// The preview is addressed to the caller if we know their email address.
	recipientEmail, _ := claims.UserAttributes["email"].(string)
	recipientName, _ := claims.UserAttributes["name"].(string)
	msg, warnings, err := s.renderNotification(ctx, req.InstanceId, req.Template, req.Sample, recipientEmail, recipientName)
	if err != nil {
		return nil, err
	}

	// Inline images are referenced by content ID, which browsers can't resolve, so the preview embeds them as data URLs.
	html := msg.HTML
	for _, img := range msg.InlineImages {
		dataURL := fmt.Sprintf("data:%s;base64,%s", img.ContentType, base64.StdEncoding.EncodeToString(img.Data))
		html = strings.ReplaceAll(html, "cid:"+img.ContentID, dataURL)
	}

	return &runtimev1.RenderNotificationTemplateResponse{
		FromName: msg.FromName,
		ReplyTo:  msg.ReplyTo,
		Subject:  msg.Subject,
		Html:     html,
		Text:     msg.Text,
		Warnings: warnings,
	}, nil
}

// SendTestNotification implements runtimev1.RuntimeServiceServer.
func (s *Server) SendTestNotification(ctx context.Context, req *runtimev1.SendTestNotificationRequest) (*runtimev1.SendTestNotificationResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
		attribute.String("args.template", req.Template),
		attribute.String("args.kind", req.Sample.GetKind().String()),
	)
	s.addInstanceRequestAttributes(ctx, req.InstanceId)

	// Like previews, test emails are open to everyone who can see the project's reports and alerts.
	// They only go to the caller's own email address.
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.ReadObjects) {
		return nil, ErrForbidden
	}
	toEmail, _ := claims.UserAttributes["email"].(string)
	if toEmail == "" {
		return nil, status.Error(codes.FailedPrecondition, "test emails are sent to your email address, but it isn't known")
	}
	toName, _ := claims.UserAttributes["name"].(string)

	err := s.limiter.Limit(ctx, ratelimit.AuthLimitKey("SendTestNotification", toEmail), redis_rate.PerMinute(5))
	if err != nil {
		if errors.As(err, &ratelimit.QuotaExceededError{}) {
			return nil, status.Error(codes.ResourceExhausted, err.Error())
		}
		return nil, err
	}

	msg, _, err := s.renderNotification(ctx, req.InstanceId, req.Template, req.Sample, toEmail, toName)
	if err != nil {
		return nil, err
	}
	err = s.runtime.Email.Sender.Send(msg)
	if err != nil {
		return nil, fmt.Errorf("failed to send the test email: %w", err)
	}

	return &runtimev1.SendTestNotificationResponse{ToEmail: toEmail}, nil
}

// renderNotification renders an email of a notification template, or Rill's standard email if template is empty, with sample values.
// It returns the email and warnings about the template and rendering it.
func (s *Server) renderNotification(ctx context.Context, instanceID, template string, sample *runtimev1.NotificationSample, recipientEmail, recipientName string) (*email.Message, []string, error) {
	if sample.TimeZone != "" {
		if _, err := time.LoadLocation(sample.TimeZone); err != nil {
			return nil, nil, status.Errorf(codes.InvalidArgument, "invalid time zone %q", sample.TimeZone)
		}
	}

	var spec *runtimev1.NotificationTemplateSpec
	var warnings []string
	if template != "" {
		ctrl, err := s.runtime.Controller(ctx, instanceID)
		if err != nil {
			return nil, nil, err
		}
		res, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindNotificationTemplate, Name: template}, false)
		if err != nil {
			if errors.Is(err, drivers.ErrResourceNotFound) {
				return nil, nil, status.Errorf(codes.NotFound, "notification template %q not found", template)
			}
			return nil, nil, err
		}

		// Like notifications, previews use the last valid version of a template with errors.
		spec = res.GetNotificationTemplate().State.ValidSpec
		if spec == nil {
			return nil, nil, status.Errorf(codes.FailedPrecondition, "the notification template %q has errors: %s", template, res.Meta.ReconcileError)
		}
		if res.Meta.ReconcileError != "" {
			warnings = append(warnings, fmt.Sprintf("The template has errors, so notifications use its last valid version: %s", res.Meta.ReconcileError))
		}
		if sample.Kind == runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT && !spec.AppliesToReports {
			return nil, nil, status.Errorf(codes.FailedPrecondition, "the notification template %q doesn't apply to reports", template)
		}
		if sample.Kind != runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT && !spec.AppliesToAlerts {
			return nil, nil, status.Errorf(codes.FailedPrecondition, "the notification template %q doesn't apply to alerts", template)
		}
		warnings = append(warnings, res.Meta.ReconcileWarnings...)
	}

	msg, renderWarnings, err := s.runtime.RenderNotification(ctx, instanceID, &runtime.RenderNotificationOptions{
		Spec:           spec,
		Sample:         sample,
		RecipientEmail: recipientEmail,
		RecipientName:  recipientName,
	})
	if err != nil {
		return nil, nil, err
	}
	return msg, append(warnings, renderWarnings...), nil
}
