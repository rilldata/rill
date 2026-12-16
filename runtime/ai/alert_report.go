package ai

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/expressionpb"
	"github.com/rilldata/rill/runtime/pkg/rilltime"
)

// This file has the helpers shared by the tools that create, list and delete the user's alerts and reports.
// The tools only create and delete: to change an alert or report, the user edits it in its dialog.

// confirmBeforeCreating is the part of the create tools' descriptions that makes the model confirm with the user.
const confirmBeforeCreating = "Before calling this tool, show the user a short preview of what you will create (name, data, condition or content, schedule and recipients), then end your turn and wait for them to confirm. " +
	"It can send to the user and other members of the project, by email or to their Slack user, and to Slack channels, and sends to the user by email if you pass no recipients. "

// confirmBeforeDeleting is the part of the delete tools' descriptions that makes the model confirm with the user.
const confirmBeforeDeleting = "Before calling this tool, tell the user which one you will delete, by its display name, then end your turn and wait for them to confirm. "

// DimensionFilter filters the data of an alert or report to some values of a dimension, or to the values that contain a text.
type DimensionFilter struct {
	Dimension string   `json:"dimension" jsonschema:"Name of the dimension to filter by."`
	Values    []string `json:"values,omitempty" jsonschema:"Values of the dimension to keep. Pass either values or contains."`
	Contains  string   `json:"contains,omitempty" jsonschema:"Text the values to keep contain, as the dashboard's Contains filter matches them. Pass either values or contains."`
	Exclude   bool     `json:"exclude,omitempty" jsonschema:"If true, exclude these values instead of keeping them."`
}

// Schedule is when a report is sent or an alert is checked.
type Schedule struct {
	Cron     string `json:"cron" jsonschema:"Cron expression at a minute M and hour H of the day: 'M H * * *' daily, 'M H * * 1-5' on weekdays, 'M H * * D' weekly on day D (0 is Sunday, 6 Saturday) or 'M H 1 * *' monthly on the 1st. For example '0 9 * * 1' for Mondays at 9:00. Other schedules are not available."`
	TimeZone string `json:"time_zone,omitempty" jsonschema:"IANA time zone of the cron expression, for example 'Europe/Madrid'. Defaults to UTC; use the user's time zone if you know it."`
}

// Recipients are who an alert or report is sent to.
// People can only be members of the project (see drivers.AdminService.CreateAlertForUser and CreateReportForUser).
type Recipients struct {
	Emails        []string `json:"emails,omitempty" jsonschema:"Emails of project members to send to. If no recipient is given, it is sent to the user."`
	SlackUsers    []string `json:"slack_users,omitempty" jsonschema:"Emails of project members to send to in Slack, if the project has Slack configured."`
	SlackChannels []string `json:"slack_channels,omitempty" jsonschema:"Names of Slack channels to post to, like 'sales-ops', if the project has Slack configured. Only channels: send to people with slack_users."`
}

// hasSlack returns whether the recipients include Slack users or channels.
func (r *Recipients) hasSlack() bool {
	return r != nil && (len(r.SlackUsers) > 0 || len(r.SlackChannels) > 0)
}

// CreatedResource is the result of the tools that create an alert or report.
type CreatedResource struct {
	Name           string `json:"name" jsonschema:"Name of the alert or report."`
	URL            string `json:"url" jsonschema:"URL of its page, where the user can see and manage it. Give it to the user."`
	ReconcileError string `json:"reconcile_error,omitempty" jsonschema:"Error it has, if any. Tell the user."`
}

// checkAlertReportAccess checks that the session belongs to a user who may use AI in a prod deployment and is present to confirm what is created.
// Alerts and reports created from the UI are stored in the prod environment, so other deployments (like editable branch deployments) can't create them.
// Users are told apart from services by their email attribute, which only user JWTs carry.
// AI reports and alerts run as a user, but nobody is there to confirm what the AI creates on their behalf.
// The admin service additionally checks that the user may create alerts or reports in the project.
func checkAlertReportAccess(ctx context.Context, rt *runtime.Runtime) (bool, error) {
	s := GetSession(ctx)
	claims := s.Claims()
	if !claims.Can(runtime.UseAI) || claims.UserID == "" {
		return false, nil
	}
	if email, _ := claims.UserAttributes["email"].(string); email == "" {
		return false, nil
	}
	if s.CatalogSession().UserAgent == reportUserAgent {
		return false, nil
	}

	inst, err := rt.Instance(ctx, s.InstanceID())
	if err != nil {
		return false, err
	}
	return inst.Environment == "prod", nil
}

// checkNotificationTemplate checks that a notification template exists, has a valid version and applies to the kind of notification.
// Otherwise, the error lists the templates that can be used, so the model can pick one or ask the user.
// Templates are visible to everyone who can see the project, so there's no security policy to apply.
func checkNotificationTemplate(ctx context.Context, rt *runtime.Runtime, name string, kind parser.NotificationKind) error {
	ctrl, err := rt.Controller(ctx, GetSession(ctx).InstanceID())
	if err != nil {
		return err
	}
	all, err := ctrl.List(ctx, runtime.ResourceKindNotificationTemplate, "", false)
	if err != nil {
		return err
	}
	var usable []string
	for _, r := range all {
		spec := r.GetNotificationTemplate().State.ValidSpec
		applies := spec != nil && ((kind == parser.NotificationKindReport && spec.AppliesToReports) || (kind == parser.NotificationKindAlert && spec.AppliesToAlerts))
		if r.Meta.Name.Name == name {
			if spec == nil {
				return fmt.Errorf("notification template %q has errors: %s", name, r.Meta.ReconcileError)
			}
			if !applies {
				return fmt.Errorf("notification template %q doesn't apply to %ss", name, kind)
			}
			return nil
		}
		if applies {
			if spec.DisplayName != "" {
				usable = append(usable, fmt.Sprintf("%s (%s)", r.Meta.Name.Name, spec.DisplayName))
			} else {
				usable = append(usable, r.Meta.Name.Name)
			}
		}
	}
	if len(usable) == 0 {
		return fmt.Errorf("notification template %q not found: the project has no templates for %ss, so leave template empty", name, kind)
	}
	slices.Sort(usable)
	return fmt.Errorf("notification template %q not found: pass the name of one of the project's templates for %ss: %s", name, kind, strings.Join(usable, ", "))
}

// validExplore returns the valid spec of an explore the user can access.
// If the user can't access an explore of that name, the error lists the explores they can access with their metrics views,
// since the analyst may only know the names of metrics views.
func validExplore(ctx context.Context, rt *runtime.Runtime, name string) (*runtimev1.ExploreSpec, error) {
	if name == "" {
		return nil, errors.New("invalid input: explore is required")
	}
	explore, _, err := (&AnalystAgent{Runtime: rt}).getValidExploreAndMetricsView(ctx, name)
	if err == nil {
		return explore.GetExplore().State.ValidSpec, nil
	}

	s := GetSession(ctx)
	ctrl, ctrlErr := rt.Controller(ctx, s.InstanceID())
	if ctrlErr != nil {
		return nil, ctrlErr
	}
	all, listErr := ctrl.List(ctx, runtime.ResourceKindExplore, "", false)
	if listErr != nil {
		return nil, listErr
	}
	var accessible []string
	for _, r := range all {
		r, access, policyErr := rt.ApplySecurityPolicy(ctx, s.InstanceID(), s.Claims(), r)
		if policyErr != nil {
			return nil, policyErr
		}
		if !access {
			continue
		}
		if r.Meta.Name.Name == name {
			// The explore exists, so the error is about something else, like an invalid spec
			return nil, err
		}
		// Like the create tools, only list explores with a valid spec, whose metrics view can differ from an edit that failed
		if spec := r.GetExplore().GetState().GetValidSpec(); spec != nil {
			accessible = append(accessible, fmt.Sprintf("%s (metrics view %s)", r.Meta.Name.Name, spec.MetricsView))
		}
	}
	if len(accessible) == 0 {
		return nil, fmt.Errorf("explore %q not found, and the user can't access any explore", name)
	}
	slices.Sort(accessible)
	return nil, fmt.Errorf("explore %q not found: pass the name of one of the explores the user can access: %s", name, strings.Join(accessible, ", "))
}

// checkExploreFields checks that the measures and dimensions are available in the explore.
func checkExploreFields(spec *runtimev1.ExploreSpec, explore string, measures, dimensions []string) error {
	for _, m := range measures {
		if !slices.Contains(spec.Measures, m) {
			return fmt.Errorf("measure %q is not available in explore %q, which has the measures: %s", m, explore, strings.Join(spec.Measures, ", "))
		}
	}
	for _, d := range dimensions {
		if !slices.Contains(spec.Dimensions, d) {
			return fmt.Errorf("dimension %q is not available in explore %q, which has the dimensions: %s", d, explore, strings.Join(spec.Dimensions, ", "))
		}
	}
	return nil
}

// filtersExpression converts dimension filters into the where expression the dialogs save: an AND of IN or NIN conditions,
// and for a contains filter, the LIKE or NLIKE condition of the dashboard's Contains mode, with the text between % wildcards.
// It also returns the dimensions the filters use, and nil if there are no filters.
func filtersExpression(filters []DimensionFilter) (*runtimev1.Expression, []string, error) {
	if len(filters) == 0 {
		return nil, nil, nil
	}
	var exprs []*runtimev1.Expression
	var dims []string
	for _, f := range filters {
		if f.Dimension == "" || (len(f.Values) == 0) == (f.Contains == "") {
			return nil, nil, errors.New("invalid input: every filter needs a dimension, and either at least one value or a contains text")
		}
		dims = append(dims, f.Dimension)
		if f.Contains != "" {
			pattern := expressionpb.String("%" + f.Contains + "%")
			if f.Exclude {
				exprs = append(exprs, expressionpb.NotLike(expressionpb.Identifier(f.Dimension), pattern))
			} else {
				exprs = append(exprs, expressionpb.Like(expressionpb.Identifier(f.Dimension), pattern))
			}
			continue
		}
		var vals []*runtimev1.Expression
		for _, v := range f.Values {
			vals = append(vals, expressionpb.String(v))
		}
		if f.Exclude {
			exprs = append(exprs, expressionpb.NotIn(expressionpb.Identifier(f.Dimension), vals))
		} else {
			exprs = append(exprs, expressionpb.In(expressionpb.Identifier(f.Dimension), vals))
		}
	}
	return expressionpb.And(exprs), dims, nil
}

// checkTimeRange checks that a time range is a valid Rill time expression.
func checkTimeRange(expr string) error {
	if _, err := rilltime.Parse(expr, rilltime.ParseOptions{}); err != nil {
		return fmt.Errorf("invalid time range %q: %w", expr, err)
	}
	return nil
}

// comparisonOffsets are the Rill time offsets of the dashboards' comparison options (TIME_COMPARISON in the UI), by the name the comparison arguments take.
var comparisonOffsets = map[string]string{
	"previous_period":  "-1P",
	"previous_day":     "-1D",
	"previous_week":    "-1W",
	"previous_month":   "-1M",
	"previous_quarter": "-1Q",
	"previous_year":    "-1Y",
}

// comparisonExpression returns the time range a Rill time expression is compared with, as the dialogs write it:
// the expression offset by a comparison option, which defaults to the previous period.
func comparisonExpression(expr, comparison string) (string, error) {
	if comparison == "" {
		comparison = "previous_period"
	}
	offset, ok := comparisonOffsets[comparison]
	if !ok {
		return "", fmt.Errorf("invalid comparison %q: use 'previous_period', 'previous_day', 'previous_week', 'previous_month', 'previous_quarter' or 'previous_year'", comparison)
	}
	cmp := expr + " offset " + offset
	if err := checkTimeRange(cmp); err != nil {
		return "", fmt.Errorf("can't compare time range %q with the %s: %w", expr, strings.ReplaceAll(comparison, "_", " "), err)
	}
	return cmp, nil
}

// dialogCron matches the cron expressions the alert and report dialogs can edit (see ScheduleForm.svelte):
// at one time of day, daily, on weekdays, weekly on one day, or monthly on the 1st.
// The dialogs read other expressions as the closest of these, so saving an edit from the dialog would move the schedule.
var dialogCron = regexp.MustCompile(`^([0-9]|[1-5][0-9]) ([0-9]|1[0-9]|2[0-3]) (\* \* (\*|1-5|[0-6])|1 \* \*)$`)

// checkSchedule checks that a schedule's cron expression is one the user can edit in the dialogs, and that its time zone is valid.
func checkSchedule(s *Schedule) error {
	if s.Cron == "" {
		return errors.New("invalid input: schedule.cron is required")
	}
	if !dialogCron.MatchString(s.Cron) {
		return fmt.Errorf("invalid cron expression %q: use 'M H * * *' for daily, 'M H * * 1-5' for weekdays, 'M H * * D' for weekly on day D from 0 (Sunday) to 6, or 'M H 1 * *' for monthly on the 1st", s.Cron)
	}
	return checkTimeZone(s.TimeZone)
}

// checkTimeZone checks that a time zone is empty or a valid IANA time zone.
func checkTimeZone(tz string) error {
	if tz == "" {
		return nil
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("invalid time zone %q: %w", tz, err)
	}
	return nil
}

// checkSlackConfigured checks that the project's "slack" connector has the bot token that sending to Slack users and channels needs.
// It resolves the connector like alerts and reports do when they send: from the connector's definition and "connector.slack." variables.
// Without it, the admin service would save an alert or report that fails to send.
func checkSlackConfigured(ctx context.Context, rt *runtime.Runtime, r *Recipients) error {
	if !r.hasSlack() {
		return nil
	}
	// A connector whose bot token refers to a variable that isn't set fails to resolve, here as when sending.
	cfg, err := rt.ConnectorConfig(ctx, GetSession(ctx).InstanceID(), "slack")
	if err == nil {
		if token, _ := cfg.Resolve()["bot_token"].(string); cfg.Driver == "slack" && token != "" {
			return nil
		}
	}
	return errors.New("the project doesn't have Slack configured: ask the user to send by email instead, or to have a project admin set up Slack")
}

// createdResource returns the result of creating an alert or report, with the reconcile error it already has, if any.
// The admin service returns once the project parser has created the resource, so a parse error has failed the creation already.
func createdResource(ctx context.Context, rt *runtime.Runtime, kind, name, url string) (*CreatedResource, error) {
	ctrl, err := rt.Controller(ctx, GetSession(ctx).InstanceID())
	if err != nil {
		return nil, err
	}
	res := &CreatedResource{Name: name, URL: url}
	r, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: kind, Name: name}, false)
	if err != nil {
		if errors.Is(err, drivers.ErrResourceNotFound) {
			return res, nil
		}
		return nil, err
	}
	res.ReconcileError = r.Meta.ReconcileError
	return res, nil
}

// ownedResources returns the alerts or reports that the session's user created from the UI or the chat, from the catalog.
// Alerts and reports written in the project's code, and those of other users, are left out.
func ownedResources(ctx context.Context, rt *runtime.Runtime, kind string) ([]*runtimev1.Resource, error) {
	s := GetSession(ctx)
	ctrl, err := rt.Controller(ctx, s.InstanceID())
	if err != nil {
		return nil, err
	}
	all, err := ctrl.List(ctx, kind, "", false)
	if err != nil {
		return nil, err
	}
	var res []*runtimev1.Resource
	for _, r := range all {
		var annotations map[string]string
		if a := r.GetAlert(); a != nil {
			annotations = a.Spec.Annotations
		} else if rep := r.GetReport(); rep != nil {
			annotations = rep.Spec.Annotations
		}
		if annotations["admin_managed"] == "true" && annotations["admin_owner_user_id"] == s.Claims().UserID {
			res = append(res, r)
		}
	}
	slices.SortFunc(res, func(a, b *runtimev1.Resource) int { return strings.Compare(a.Meta.Name.Name, b.Meta.Name.Name) })
	return res, nil
}

// resourcePageURL returns the URL of an alert's or report's page (dir "alerts" or "reports"), or "" if the instance has no frontend URL.
func resourcePageURL(ctx context.Context, rt *runtime.Runtime, dir, name string) (string, error) {
	inst, err := rt.Instance(ctx, GetSession(ctx).InstanceID())
	if err != nil {
		return "", err
	}
	if inst.FrontendURL == "" {
		return "", nil
	}
	return url.JoinPath(inst.FrontendURL, "-", dir, name)
}

// DeleteResourceArgs are the arguments of the tools that delete one of the user's alerts or reports.
type DeleteResourceArgs struct {
	Name string `json:"name" jsonschema:"Name of the alert or report to delete, as listed."`
}

// DeleteResourceResult is the result of the tools that delete one of the user's alerts or reports.
type DeleteResourceResult struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

// deleteOwnedResource deletes an alert or report the user owns.
// The tool's description has the model confirm with the user first, as for creates: what it protects is one of the user's own, which they can recreate.
func deleteOwnedResource(ctx context.Context, rt *runtime.Runtime, kind string, args *DeleteResourceArgs, del func(userID, name string) error) (*DeleteResourceResult, error) {
	owned, err := ownedResources(ctx, rt, kind)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(owned, func(r *runtimev1.Resource) bool { return r.Meta.Name.Name == args.Name })
	if i < 0 {
		return nil, fmt.Errorf("%q is not one of the user's own: list them to find its name", args.Name)
	}
	if err := del(GetSession(ctx).Claims().UserID, args.Name); err != nil {
		return nil, err
	}
	return &DeleteResourceResult{Name: args.Name, DisplayName: resourceDisplayName(owned[i])}, nil
}

// resourceDisplayName returns an alert's or report's display name.
func resourceDisplayName(r *runtimev1.Resource) string {
	if a := r.GetAlert(); a != nil {
		return a.Spec.DisplayName
	}
	return r.GetReport().GetSpec().GetDisplayName()
}
