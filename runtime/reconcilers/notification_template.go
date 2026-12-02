package reconcilers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mazznoer/csscolorparser"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/email"
	"google.golang.org/protobuf/proto"
)

// Limits for the copy of notification templates, in characters before rendering.
const (
	notificationTemplateBodyMaxChars   = 4000
	notificationTemplateFooterMaxChars = 1000
)

// Thresholds for the guideline warnings of notification templates.
const (
	notificationTemplateSubjectWarnChars = 60
	notificationTemplateLogoWarnWidth    = 600
)

func init() {
	runtime.RegisterReconcilerInitializer(runtime.ResourceKindNotificationTemplate, newNotificationTemplateReconciler)
}

type NotificationTemplateReconciler struct {
	C *runtime.Controller
}

func newNotificationTemplateReconciler(ctx context.Context, c *runtime.Controller) (runtime.Reconciler, error) {
	return &NotificationTemplateReconciler{C: c}, nil
}

func (r *NotificationTemplateReconciler) Close(ctx context.Context) error {
	return nil
}

func (r *NotificationTemplateReconciler) AssignSpec(from, to *runtimev1.Resource) error {
	a := from.GetNotificationTemplate()
	b := to.GetNotificationTemplate()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign spec from %T to %T", from.Resource, to.Resource)
	}
	b.Spec = a.Spec
	return nil
}

func (r *NotificationTemplateReconciler) AssignState(from, to *runtimev1.Resource) error {
	a := from.GetNotificationTemplate()
	b := to.GetNotificationTemplate()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign state from %T to %T", from.Resource, to.Resource)
	}
	b.State = a.State
	return nil
}

func (r *NotificationTemplateReconciler) ResetState(res *runtimev1.Resource) error {
	res.GetNotificationTemplate().State = &runtimev1.NotificationTemplateState{}
	return nil
}

func (r *NotificationTemplateReconciler) Reconcile(ctx context.Context, n *runtimev1.ResourceName) runtime.ReconcileResult {
	self, err := r.C.Get(ctx, n, true)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}
	t := self.GetNotificationTemplate()
	if t == nil {
		return runtime.ReconcileResult{Err: errors.New("not a notification template")}
	}

	// Exit early for deletion
	if self.Meta.DeletedOn != nil {
		return runtime.ReconcileResult{}
	}

	validSpec, warnings, validateErr := r.validate(ctx, t.Spec)

	// If validation failed, keep the last valid spec so that notifications keep their brand and copy until the errors are fixed.
	// The rill.yaml defaults aren't part of the template file, so the old valid spec gets the current ones.
	if validSpec == nil && t.State.ValidSpec != nil {
		validSpec = proto.Clone(t.State.ValidSpec).(*runtimev1.NotificationTemplateSpec)
		validSpec.DefaultForReports = t.Spec.DefaultForReports
		validSpec.DefaultForAlerts = t.Spec.DefaultForAlerts
	}

	t.State.ValidSpec = validSpec
	err = r.C.UpdateState(ctx, self.Meta.Name, self)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}

	return runtime.ReconcileResult{Err: validateErr, Warnings: warnings}
}

func (r *NotificationTemplateReconciler) ResolveTransitiveAccess(ctx context.Context, claims *runtime.SecurityClaims, res *runtimev1.Resource) ([]*runtimev1.SecurityRule, error) {
	if res.GetNotificationTemplate() == nil {
		return nil, fmt.Errorf("not a notification template resource")
	}
	return []*runtimev1.SecurityRule{{Rule: runtime.SelfAllowRuleAccess(res)}}, nil
}

// validate checks a template's copy, colors, theme and logo.
// It returns the valid spec, which has the theme's primary color resolved, and warnings for guidelines the template doesn't follow.
// If the template is invalid, it returns a nil spec and an error that lists every problem found.
func (r *NotificationTemplateReconciler) validate(ctx context.Context, spec *runtimev1.NotificationTemplateSpec) (*runtimev1.NotificationTemplateSpec, []string, error) {
	spec = proto.Clone(spec).(*runtimev1.NotificationTemplateSpec)
	if spec.Sender == nil {
		spec.Sender = &runtimev1.NotificationTemplateSender{}
	}
	if spec.Brand == nil {
		spec.Brand = &runtimev1.NotificationTemplateBrand{}
	}
	if spec.Report == nil {
		spec.Report = &runtimev1.NotificationTemplateCopy{}
	}
	if spec.Alert == nil {
		spec.Alert = &runtimev1.NotificationTemplateCopy{}
	}
	if spec.Slack == nil {
		spec.Slack = &runtimev1.NotificationTemplateSlack{}
	}

	var errs []error
	var warnings []string

	// Sender
	if strings.ContainsAny(spec.Sender.FromName, "\r\n") {
		errs = append(errs, errors.New(`"sender.from_name" can't contain line breaks`))
	}
	if spec.Sender.ReplyTo != "" {
		if _, err := mail.ParseAddress(spec.Sender.ReplyTo); err != nil {
			errs = append(errs, fmt.Errorf(`invalid email address %q for "sender.reply_to"`, spec.Sender.ReplyTo))
		}
	}

	// Colors
	brand := spec.Brand
	for _, c := range []struct {
		key string
		val *string
	}{
		{"brand.colors.primary", &brand.PrimaryColor},
		{"brand.colors.header", &brand.HeaderColor},
		{"brand.colors.background", &brand.BackgroundColor},
		{"brand.colors.text", &brand.TextColor},
	} {
		if *c.val == "" {
			continue
		}
		v, err := email.NormalizeHexColor(*c.val)
		if err != nil {
			errs = append(errs, fmt.Errorf("%q: %w", c.key, err))
			continue
		}
		*c.val = v
	}

	// Theme: buttons, links and tables use its primary color unless brand.colors.primary is set.
	if brand.Theme != "" {
		color, err := r.themePrimaryColor(ctx, brand.Theme)
		if err != nil {
			errs = append(errs, err)
		} else if brand.PrimaryColor == "" {
			brand.PrimaryColor = color
		}
	}

	// Logo
	if brand.Logo != "" {
		if strings.HasPrefix(brand.Logo, "https://") {
			if _, err := url.ParseRequestURI(brand.Logo); err != nil {
				errs = append(errs, fmt.Errorf(`invalid URL %q for "brand.logo"`, brand.Logo))
			}
		} else if strings.Contains(brand.Logo, "://") {
			errs = append(errs, fmt.Errorf(`invalid value %q for "brand.logo": must be a project file or an https:// URL`, brand.Logo))
		} else {
			logo, err := r.C.Runtime.LoadNotificationLogo(ctx, r.C.InstanceID, brand.Logo)
			if err != nil {
				errs = append(errs, fmt.Errorf(`invalid "brand.logo" %q: %w`, brand.Logo, err))
			} else if logo.Width > notificationTemplateLogoWarnWidth {
				warnings = append(warnings, fmt.Sprintf("The logo is %d px wide. Emails show it at most 160 × 48 px, so supply it at about twice that size (320 × 96 px) to keep the email small.", logo.Width))
			}
		}
		if brand.LogoAlt == "" {
			warnings = append(warnings, `Set "brand.logo_alt": many email clients block images until the reader allows them, and show the alt text instead.`)
		}
	}
	if brand.LogoLink != "" && !isNotificationLink(brand.LogoLink) {
		errs = append(errs, fmt.Errorf(`invalid value %q for "brand.logo_link": must be an http://, https:// or mailto: link`, brand.LogoLink))
	}
	if spec.Slack.IconUrl != "" && !strings.HasPrefix(spec.Slack.IconUrl, "https://") {
		errs = append(errs, fmt.Errorf(`invalid value %q for "slack.icon_url": must be an https:// URL`, spec.Slack.IconUrl))
	}

	// Copy
	var kinds []parser.NotificationKind
	if spec.AppliesToReports {
		kinds = append(kinds, parser.NotificationKindReport)
	}
	if spec.AppliesToAlerts {
		kinds = append(kinds, parser.NotificationKindAlert)
	}
	copyFields := []struct {
		key  string
		val  string
		kind []parser.NotificationKind
	}{
		{"report.subject", spec.Report.Subject, []parser.NotificationKind{parser.NotificationKindReport}},
		{"report.title", spec.Report.Title, []parser.NotificationKind{parser.NotificationKindReport}},
		{"report.body", spec.Report.Body, []parser.NotificationKind{parser.NotificationKindReport}},
		{"report.buttons.open", spec.Report.OpenButton, []parser.NotificationKind{parser.NotificationKindReport}},
		{"report.buttons.download", spec.Report.DownloadButton, []parser.NotificationKind{parser.NotificationKindReport}},
		{"alert.subject", spec.Alert.Subject, []parser.NotificationKind{parser.NotificationKindAlert}},
		{"alert.title", spec.Alert.Title, []parser.NotificationKind{parser.NotificationKindAlert}},
		{"alert.body", spec.Alert.Body, []parser.NotificationKind{parser.NotificationKindAlert}},
		{"alert.buttons.open", spec.Alert.OpenButton, []parser.NotificationKind{parser.NotificationKindAlert}},
		{"brand.footer", brand.Footer, kinds},
		{"slack.subject", spec.Slack.Subject, kinds},
		{"slack.body", spec.Slack.Body, kinds},
	}
	copyValid := true
	for _, f := range copyFields {
		if f.val == "" {
			continue
		}
		if err := parser.ValidateNotificationCopy(f.val, f.kind...); err != nil {
			errs = append(errs, fmt.Errorf("invalid %q: %w", f.key, err))
			copyValid = false
		}
	}
	if n := utf8.RuneCountInString(spec.Report.Body); n > notificationTemplateBodyMaxChars {
		errs = append(errs, fmt.Errorf(`"report.body" is %d characters; it can be at most %d`, n, notificationTemplateBodyMaxChars))
	}
	if n := utf8.RuneCountInString(spec.Alert.Body); n > notificationTemplateBodyMaxChars {
		errs = append(errs, fmt.Errorf(`"alert.body" is %d characters; it can be at most %d`, n, notificationTemplateBodyMaxChars))
	}
	if n := utf8.RuneCountInString(brand.Footer); n > notificationTemplateFooterMaxChars {
		errs = append(errs, fmt.Errorf(`"brand.footer" is %d characters; it can be at most %d`, n, notificationTemplateFooterMaxChars))
	}

	// Render the copy with sample values to catch errors that only show when it runs, such as a function called with a value of the wrong type,
	// and to check the subject length.
	if copyValid {
		inst, err := r.C.Runtime.Instance(ctx, r.C.InstanceID)
		if err != nil {
			return nil, nil, err
		}
		longSubjects := make(map[string]int)
		for _, data := range runtime.NotificationSampleCopyData(inst.ProjectDisplayName, time.Now()) {
			c := spec.Report
			key := "report"
			if data.Kind == parser.NotificationKindAlert {
				c = spec.Alert
				key = "alert"
			}
			if (data.Kind == parser.NotificationKindReport && !spec.AppliesToReports) || (data.Kind == parser.NotificationKindAlert && !spec.AppliesToAlerts) {
				continue
			}
			for _, f := range []struct {
				key      string
				val      string
				markdown bool
			}{
				{key + ".subject", c.Subject, false},
				{key + ".title", c.Title, false},
				{key + ".body", c.Body, true},
				{key + ".buttons.open", c.OpenButton, false},
				{key + ".buttons.download", c.DownloadButton, false},
				{"brand.footer", brand.Footer, true},
			} {
				if f.val == "" {
					continue
				}
				res, err := parser.ResolveNotificationCopy(f.val, data, f.markdown)
				if err != nil {
					errs = append(errs, fmt.Errorf("invalid %q: %w", f.key, err))
					continue
				}
				if f.key == key+".subject" {
					if n := utf8.RuneCountInString(strings.TrimSpace(res)); n > notificationTemplateSubjectWarnChars && n > longSubjects[key] {
						longSubjects[key] = n
					}
				}
			}
		}
		for _, key := range []string{"report", "alert"} {
			if n, ok := longSubjects[key]; ok {
				warnings = append(warnings, fmt.Sprintf("The %s subject is %d characters with sample values; phones cut subjects at about %d.", key, n, notificationTemplateSubjectWarnChars))
			}
		}
	}

	// Guidelines
	if spec.AppliesToReports && brand.Footer == "" {
		warnings = append(warnings, `Reports often go to clients: set "brand.footer" with your company's legal name, postal address and a support contact.`)
	}
	warnings = append(warnings, notificationTemplateContrastWarnings(brand)...)

	if len(errs) > 0 {
		return nil, warnings, errors.Join(errs...)
	}
	return spec, warnings, nil
}

// themePrimaryColor returns the primary color of a theme as a hex color.
func (r *NotificationTemplateReconciler) themePrimaryColor(ctx context.Context, name string) (string, error) {
	res, err := r.C.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindTheme, Name: name}, false)
	if err != nil {
		if errors.Is(err, drivers.ErrResourceNotFound) {
			return "", fmt.Errorf(`theme %q not found (set in "brand.theme")`, name)
		}
		return "", err
	}
	spec := res.GetTheme().Spec

	var raw string
	switch {
	case spec.Light != nil && spec.Light.Primary != "":
		raw = spec.Light.Primary
	case spec.PrimaryColorRaw != "":
		raw = spec.PrimaryColorRaw
	case spec.PrimaryColor != nil:
		c := csscolorparser.Color{R: float64(spec.PrimaryColor.Red), G: float64(spec.PrimaryColor.Green), B: float64(spec.PrimaryColor.Blue), A: 1}
		return c.HexString(), nil
	default:
		return "", nil
	}

	c, err := csscolorparser.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid primary color %q in theme %q: %w", raw, name, err)
	}
	c.A = 1
	return c.HexString(), nil
}

// notificationTemplateContrastWarnings returns warnings for brand colors whose text has too little contrast with its background.
func notificationTemplateContrastWarnings(brand *runtimev1.NotificationTemplateBrand) []string {
	primary := cmp.Or(brand.PrimaryColor, email.DefaultPrimaryColor)
	background := cmp.Or(brand.BackgroundColor, email.DefaultBackgroundColor)
	text := cmp.Or(brand.TextColor, email.DefaultTextColor)

	var warnings []string
	if ratio, err := email.ContrastRatio(text, background); err == nil && ratio < email.MinContrastRatio {
		warnings = append(warnings, fmt.Sprintf("The text color has a contrast of %.1f:1 with the background; keep it at least %.1f:1 so the email stays readable.", ratio, email.MinContrastRatio))
	}
	if ratio, err := email.ContrastRatio(primary, background); err == nil && ratio < email.MinContrastRatio {
		warnings = append(warnings, fmt.Sprintf("The primary color has a contrast of %.1f:1 with the background, which makes links hard to read; keep it at least %.1f:1.", ratio, email.MinContrastRatio))
	}
	if ratio, err := email.ContrastRatio(primary, email.ButtonTextColor(primary)); err == nil && ratio < email.MinContrastRatio {
		warnings = append(warnings, fmt.Sprintf("Button labels have a contrast of %.1f:1 with the primary color; keep it at least %.1f:1.", ratio, email.MinContrastRatio))
	}
	return warnings
}

// checkNotifyTemplateKind returns an error if a report or alert defined in a project file uses a notification template that doesn't apply to its kind.
// Reports and alerts created in Rill Cloud are not checked, since their dialogs only offer templates that apply;
// a missing template is not an error, since notifications fall back to the default template.
// The kind is runtime.ResourceKindReport or runtime.ResourceKindAlert.
func checkNotifyTemplateKind(ctx context.Context, c *runtime.Controller, template string, annotations map[string]string, kind string) error {
	if template == "" {
		return nil
	}
	if adminManaged, _ := strconv.ParseBool(annotations["admin_managed"]); adminManaged {
		return nil
	}
	res, err := c.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindNotificationTemplate, Name: template}, false)
	if err != nil {
		if errors.Is(err, drivers.ErrResourceNotFound) {
			return nil
		}
		return err
	}
	spec := res.GetNotificationTemplate().Spec
	switch kind {
	case runtime.ResourceKindReport:
		if !spec.AppliesToReports {
			return fmt.Errorf("notification template %q doesn't apply to reports (see its \"applies_to\")", template)
		}
	case runtime.ResourceKindAlert:
		if !spec.AppliesToAlerts {
			return fmt.Errorf("notification template %q doesn't apply to alerts (see its \"applies_to\")", template)
		}
	}
	return nil
}

// isNotificationLink reports whether a link in a notification template uses an allowed scheme.
func isNotificationLink(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "https", "http":
		return u.Host != ""
	case "mailto":
		return u.Opaque != ""
	default:
		return false
	}
}
