package reconcilers

import (
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/duration"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/embedopen"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/pbutil"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"
	"golang.org/x/exp/slices"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const alertExecutionHistoryLimit = 25

const alertDefaultIntervalsLimit = 25

const alertQueryPriority = 1

const alertCheckDefaultTimeout = 5 * time.Minute

func init() {
	runtime.RegisterReconcilerInitializer(runtime.ResourceKindAlert, newAlertReconciler)
}

type AlertReconciler struct {
	C *runtime.Controller
}

func newAlertReconciler(ctx context.Context, c *runtime.Controller) (runtime.Reconciler, error) {
	return &AlertReconciler{C: c}, nil
}

func (r *AlertReconciler) Close(ctx context.Context) error {
	return nil
}

func (r *AlertReconciler) AssignSpec(from, to *runtimev1.Resource) error {
	a := from.GetAlert()
	b := to.GetAlert()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign spec from %T to %T", from.Resource, to.Resource)
	}
	b.Spec = a.Spec
	return nil
}

func (r *AlertReconciler) AssignState(from, to *runtimev1.Resource) error {
	a := from.GetAlert()
	b := to.GetAlert()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign state from %T to %T", from.Resource, to.Resource)
	}
	b.State = a.State
	return nil
}

func (r *AlertReconciler) ResetState(res *runtimev1.Resource) error {
	res.GetAlert().State = &runtimev1.AlertState{}
	return nil
}

func (r *AlertReconciler) Reconcile(ctx context.Context, n *runtimev1.ResourceName) runtime.ReconcileResult {
	self, err := r.C.Get(ctx, n, true)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}
	a := self.GetAlert()
	if a == nil {
		return runtime.ReconcileResult{Err: errors.New("not an alert")}
	}

	// Exit early for deletion
	if self.Meta.DeletedOn != nil {
		return runtime.ReconcileResult{}
	}

	// If CurrentExecution is not nil, a catastrophic failure occurred during the last execution.
	// Clean up to ensure CurrentExecution is nil.
	if a.State.CurrentExecution != nil {
		// Don't pop it, just pretend it never happened
		a.State.CurrentExecution = nil
		err := r.C.UpdateState(ctx, self.Meta.Name, self)
		if err != nil {
			return runtime.ReconcileResult{Err: err}
		}
	}

	// Exit early if disabled
	if a.Spec.RefreshSchedule != nil && a.Spec.RefreshSchedule.Disable {
		return runtime.ReconcileResult{}
	}

	// As a special rule, we set a default refresh schedule if:
	// - ref_update=true, and
	// - one of the refs is streaming, and
	// - an explicit schedule wasn't provided.
	streaming, maybeScaledToZero, err := checkStreamingRef(ctx, r.C, self.Meta.Refs)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}
	if streaming {
		if a.Spec.RefreshSchedule != nil && a.Spec.RefreshSchedule.RefUpdate && a.Spec.RefreshSchedule.TickerSeconds == 0 && a.Spec.RefreshSchedule.Cron == "" {
			cfg, err := r.C.Runtime.InstanceConfig(ctx, r.C.InstanceID)
			if err != nil {
				return runtime.ReconcileResult{Err: err}
			}

			// Use a fast refresh schedule only for streaming sources that can't be scaled to zero.
			if maybeScaledToZero {
				a.Spec.RefreshSchedule.Cron = cfg.AlertsDefaultStreamingRefreshCron
			} else {
				a.Spec.RefreshSchedule.Cron = cfg.AlertsFastStreamingRefreshCron
			}
		}
	}

	// Unlike other resources, alerts have different hashes for the spec and the refs' state.
	// This enables differentiating behavior between changes to the spec and changes to the refs.
	// When the spec changes, we clear all alert state. When the refs change, we just use it to trigger the alert.
	specHash, err := r.executionSpecHash(a.Spec, self.Meta.Refs)
	if err != nil {
		return runtime.ReconcileResult{Err: fmt.Errorf("failed to compute hash: %w", err)}
	}
	refsHash, err := r.refsStateHash(ctx, self.Meta.Refs)
	if err != nil {
		return runtime.ReconcileResult{Err: fmt.Errorf("failed to compute hash: %w", err)}
	}

	// Determine whether to trigger
	adhocTrigger := a.Spec.Trigger
	specHashTrigger := a.State.SpecHash != specHash
	refsTrigger := a.State.RefsHash != refsHash && a.Spec.RefreshSchedule != nil && a.Spec.RefreshSchedule.RefUpdate
	scheduleTrigger := a.State.NextRunOn != nil && !a.State.NextRunOn.AsTime().After(time.Now())
	trigger := adhocTrigger || specHashTrigger || refsTrigger || scheduleTrigger

	// If not triggering now, update NextRunOn and retrigger when it falls due
	if !trigger {
		err = r.updateNextRunOn(ctx, self, a)
		if err != nil {
			return runtime.ReconcileResult{Err: err, Warnings: latestAlertWarnings(a)}
		}
		if a.State.NextRunOn != nil {
			return runtime.ReconcileResult{Retrigger: a.State.NextRunOn.AsTime(), Warnings: latestAlertWarnings(a)}
		}
		return runtime.ReconcileResult{Warnings: latestAlertWarnings(a)}
	}

	// If the spec hash changed, clear all alert state
	if specHashTrigger {
		a.State.SpecHash = specHash
		a.State.RefsHash = ""
		a.State.NextRunOn = nil
		a.State.CurrentExecution = nil
		a.State.ExecutionHistory = nil
		a.State.ExecutionCount = 0
		err = r.C.UpdateState(ctx, self.Meta.Name, self)
		if err != nil {
			return runtime.ReconcileResult{Err: err}
		}
	}

	// Evaluate the trigger time of the alert. If triggered by schedule, we use the "clean" scheduled time.
	// Note: Correction for watermarks and intervals is done in checkAlert.
	var triggerTime time.Time
	if scheduleTrigger && !adhocTrigger && !specHashTrigger && !refsTrigger {
		triggerTime = a.State.NextRunOn.AsTime()
	} else {
		triggerTime = time.Now()
	}

	// Run alert queries and send notifications
	executeErr := r.executeAll(ctx, self, a, triggerTime, adhocTrigger)

	// If we were cancelled, exit without updating any other trigger-related state.
	// NOTE: We don't set Retrigger here because we'll leave re-scheduling to whatever cancelled the reconciler.
	if errors.Is(executeErr, context.Canceled) {
		return runtime.ReconcileResult{Err: executeErr}
	}

	// Advance NextRunOn
	err = r.updateNextRunOn(ctx, self, a)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}

	// Clear ad-hoc trigger
	if a.Spec.Trigger {
		err := r.setTriggerFalse(ctx, n)
		if err != nil {
			return runtime.ReconcileResult{Err: fmt.Errorf("failed to clear trigger: %w", err)}
		}
	}

	// Update refs hash
	if refsTrigger {
		a.State.RefsHash = refsHash
		err = r.C.UpdateState(ctx, self.Meta.Name, self)
		if err != nil {
			return runtime.ReconcileResult{Err: err}
		}
	}

	// Done
	if a.State.NextRunOn != nil {
		return runtime.ReconcileResult{Err: executeErr, Warnings: latestAlertWarnings(a), Retrigger: a.State.NextRunOn.AsTime()}
	}
	return runtime.ReconcileResult{Err: executeErr, Warnings: latestAlertWarnings(a)}
}

func (r *AlertReconciler) ResolveTransitiveAccess(ctx context.Context, claims *runtime.SecurityClaims, res *runtimev1.Resource) ([]*runtimev1.SecurityRule, error) {
	var rules []*runtimev1.SecurityRule
	var conditionKinds []string
	var conditionResources []*runtimev1.ResourceName

	alert := res.GetAlert()
	if alert == nil {
		return nil, fmt.Errorf("resource is not an alert")
	}

	spec := alert.GetSpec()
	if spec == nil {
		return nil, fmt.Errorf("alert spec is nil")
	}

	// explicitly allow access to the alert itself
	conditionResources = append(conditionResources, res.Meta.Name)
	conditionKinds = append(conditionKinds, runtime.ResourceKindTheme)

	var mvName string
	if spec.QueryName != "" {
		initializer, ok := runtime.ResolverInitializers["legacy_metrics"]
		if !ok {
			return nil, fmt.Errorf("no resolver found for name 'legacy_metrics'")
		}
		resolver, err := initializer(ctx, &runtime.ResolverOptions{
			Runtime:    r.C.Runtime,
			InstanceID: r.C.InstanceID,
			Properties: map[string]any{
				"query_name":      spec.QueryName,
				"query_args_json": spec.QueryArgsJson,
			},
			ProjectDeclared: false, // Alert templates never access project variables (the parser rejects references to them).
			Claims:          claims,
			ForExport:       false,
		})
		if err != nil {
			return nil, err
		}
		defer resolver.Close()
		inferred, err := resolver.InferRequiredSecurityRules()
		if err != nil {
			return nil, err
		}

		rules = append(rules, inferred...)

		refs := resolver.Refs()
		for _, ref := range refs {
			conditionResources = append(conditionResources, &runtimev1.ResourceName{Kind: ref.Kind, Name: ref.Name})
		}
	}

	if spec.Resolver != "" {
		initializer, ok := runtime.ResolverInitializers[spec.Resolver]
		if !ok {
			return nil, fmt.Errorf("no resolver found for name %q", spec.Resolver)
		}
		resolver, err := initializer(ctx, &runtime.ResolverOptions{
			Runtime:         r.C.Runtime,
			InstanceID:      r.C.InstanceID,
			Properties:      spec.ResolverProperties.AsMap(),
			ProjectDeclared: false, // Alert templates never access project variables (the parser rejects references to them).
			Claims:          claims,
			ForExport:       false,
		})
		if err != nil {
			return nil, err
		}
		defer resolver.Close()
		inferred, err := resolver.InferRequiredSecurityRules()
		if err != nil {
			return nil, err
		}

		rules = append(rules, inferred...)

		refs := resolver.Refs()
		for _, ref := range refs {
			conditionResources = append(conditionResources, &runtimev1.ResourceName{Kind: ref.Kind, Name: ref.Name})
		}
	}

	// figure out explore or canvas for the alert
	explore := exploreNameFromAnnotations(spec.Annotations, mvName)
	var canvas string
	if c, ok := spec.Annotations["canvas"]; ok {
		canvas = c
	}

	// add explore and canvas to access and field access rule's condition resources
	if explore != "" {
		exp := &runtimev1.ResourceName{Kind: runtime.ResourceKindExplore, Name: explore}
		conditionResources = append(conditionResources, exp)
		for _, r := range rules {
			if rfa := r.GetFieldAccess(); rfa != nil {
				rfa.ConditionResources = append(rfa.ConditionResources, exp)
			}
		}
	}
	if canvas != "" {
		c := &runtimev1.ResourceName{Kind: runtime.ResourceKindCanvas, Name: canvas}
		conditionResources = append(conditionResources, c)
		for _, r := range rules {
			if rfa := r.GetFieldAccess(); rfa != nil {
				rfa.ConditionResources = append(rfa.ConditionResources, c)
			}
		}
	}

	if len(conditionKinds) > 0 || len(conditionResources) > 0 {
		rules = append(rules, &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_Access{
				Access: &runtimev1.SecurityRuleAccess{
					ConditionKinds:     conditionKinds,
					ConditionResources: conditionResources,
					Allow:              true,
					Exclusive:          true,
				},
			},
		})
	}

	return rules, nil
}

// executionSpecHash computes a hash of the alert properties that impact execution.
// NOTE: Unlike other resources, we don't include the refs' state version in the hash since it's managed separately using refsStateHash.
func (r *AlertReconciler) executionSpecHash(spec *runtimev1.AlertSpec, refs []*runtimev1.ResourceName) (string, error) {
	hash := md5.New()

	for _, ref := range refs { // Refs are always sorted
		// Write name
		_, err := hash.Write([]byte(ref.Kind))
		if err != nil {
			return "", err
		}
		_, err = hash.Write([]byte(ref.Name))
		if err != nil {
			return "", err
		}
	}

	if spec.RefreshSchedule != nil {
		_, err := hash.Write([]byte(spec.RefreshSchedule.TimeZone))
		if err != nil {
			return "", err
		}
	}

	err := binary.Write(hash, binary.BigEndian, spec.WatermarkInherit)
	if err != nil {
		return "", err
	}

	_, err = hash.Write([]byte(spec.IntervalsIsoDuration))
	if err != nil {
		return "", err
	}

	err = binary.Write(hash, binary.BigEndian, spec.IntervalsCheckUnclosed)
	if err != nil {
		return "", err
	}

	_, err = hash.Write([]byte(spec.Resolver))
	if err != nil {
		return "", err
	}

	if spec.ResolverProperties != nil {
		v := structpb.NewStructValue(spec.ResolverProperties)
		err = pbutil.WriteHash(v, hash)
		if err != nil {
			return "", err
		}
	}

	_, err = hash.Write([]byte(spec.GetQueryForUserId()))
	if err != nil {
		return "", err
	}

	_, err = hash.Write([]byte(spec.GetQueryForUserEmail()))
	if err != nil {
		return "", err
	}

	if spec.GetQueryForAttributes() != nil {
		v := structpb.NewStructValue(spec.GetQueryForAttributes())
		err = pbutil.WriteHash(v, hash)
		if err != nil {
			return "", err
		}
	}

	err = binary.Write(hash, binary.BigEndian, spec.TimeoutSeconds)
	if err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

// refsStateHash computes a hash of the refs and their state versions.
func (r *AlertReconciler) refsStateHash(ctx context.Context, refs []*runtimev1.ResourceName) (string, error) {
	hash := md5.New()

	for _, ref := range refs { // Refs are always sorted
		// Write name
		_, err := hash.Write([]byte(ref.Kind))
		if err != nil {
			return "", err
		}
		_, err = hash.Write([]byte(ref.Name))
		if err != nil {
			return "", err
		}

		// Note: Only writing the state info to the hash, not spec version, because it doesn't matter whether the spec/meta changes, only whether the state changes.
		// Note: Also using StateUpdatedOn because the state version is reset when the resource is deleted and recreated.
		r, err := r.C.Get(ctx, ref, false)
		var stateVersion, stateUpdatedOn int64
		if err == nil {
			stateVersion = r.Meta.StateVersion
			stateUpdatedOn = r.Meta.StateUpdatedOn.Seconds
		} else {
			stateVersion = -1
		}
		err = binary.Write(hash, binary.BigEndian, stateVersion)
		if err != nil {
			return "", err
		}
		err = binary.Write(hash, binary.BigEndian, stateUpdatedOn)
		if err != nil {
			return "", err
		}
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

// updateNextRunOn evaluates the alert's schedule relative to the current time, and updates the NextRunOn state accordingly.
// If the schedule is nil, it will set NextRunOn to nil.
func (r *AlertReconciler) updateNextRunOn(ctx context.Context, self *runtimev1.Resource, a *runtimev1.Alert) error {
	next, err := nextRefreshTime(time.Now(), a.Spec.RefreshSchedule)
	if err != nil {
		return err
	}

	var curr time.Time
	if a.State.NextRunOn != nil {
		curr = a.State.NextRunOn.AsTime()
	}

	if next.Equal(curr) {
		return nil
	}

	if next.IsZero() {
		a.State.NextRunOn = nil
	} else {
		a.State.NextRunOn = timestamppb.New(next)
	}

	return r.C.UpdateState(ctx, self.Meta.Name, self)
}

// setTriggerFalse sets the alert's spec.Trigger to false.
// Unlike the State, the Spec may be edited concurrently with a Reconcile call, so we need to read and edit it under a lock.
func (r *AlertReconciler) setTriggerFalse(ctx context.Context, n *runtimev1.ResourceName) error {
	r.C.Lock(ctx)
	defer r.C.Unlock(ctx)

	self, err := r.C.Get(ctx, n, true)
	if err != nil {
		return err
	}

	a := self.GetAlert()
	if a == nil {
		return fmt.Errorf("not an alert")
	}

	a.Spec.Trigger = false
	return r.C.UpdateSpec(ctx, self.Meta.Name, self)
}

// executeAll runs queries and (maybe) sends notifications for the alert. It also adds entries to a.State.ExecutionHistory.
// By default, an alert is checked once for the current watermark, but if a.Spec.IntervalsIsoDuration is set, it will be checked *for each* interval that has elapsed since the previous execution watermark.
func (r *AlertReconciler) executeAll(ctx context.Context, self *runtimev1.Resource, a *runtimev1.Alert, triggerTime time.Time, adhocTrigger bool) error {
	// Enforce timeout
	timeout := alertCheckDefaultTimeout
	if a.Spec.TimeoutSeconds > 0 {
		timeout = time.Duration(a.Spec.TimeoutSeconds) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Get admin metadata for the alert.
	// Alerts only run if the admin service supports them, i.e. in Rill Cloud and not in Rill Developer.
	var adminMeta *drivers.AlertMetadata
	admin, release, err := r.C.Runtime.Admin(ctx, r.C.InstanceID)
	if err != nil {
		return fmt.Errorf("failed to get admin client: %w", err)
	}
	defer release()
	anonRecipients := false
	var emailRecipients []string
	for _, notifier := range a.Spec.Notifiers {
		if notifier.Connector == "email" {
			emailRecipients = pbutil.ToSliceString(notifier.Properties.AsMap()["recipients"])
		} else {
			anonRecipients = true
		}
	}
	ownerID := ""
	if a.Spec.Annotations != nil {
		ownerID = a.Spec.Annotations["admin_owner_user_id"]
	}
	adminMeta, err = admin.GetAlertMetadata(ctx, self.Meta.Name.Name, ownerID, emailRecipients, anonRecipients, a.Spec.Annotations, a.Spec.GetQueryForUserId(), a.Spec.GetQueryForUserEmail())
	var executeErr error
	if err != nil {
		switch {
		case errors.Is(err, drivers.ErrNotImplemented):
			// Alerts aren't checked, and nothing is added to the execution history.
			r.C.Logger.Info("Skipped alert: admin service does not support alerts", zap.String("name", self.Meta.Name.Name), observability.ZapCtx(ctx))
			return nil
		case isEmbedCreatedAlert(a):
			// Alerts created from an embed run as the identity that the admin service resolves for the embed user.
			// Without it, they would run without any identity, so they fail instead (e.g. if the embed user is missing or inactive).
			// The failure is added to the execution history, so the owner sees why the alert didn't run.
			executeErr = fmt.Errorf("failed to get alert metadata: %w", err)
		default:
			return fmt.Errorf("failed to get alert metadata: %w", err)
		}
	}

	// Embed users can only use alerts if the project enables the "alerts" feature flag for them (it's disabled for embeds by default).
	// The UI hides alerts otherwise, but this check also covers alerts created directly through the API.
	if executeErr == nil && isEmbedCreatedAlert(a) {
		flags, err := r.C.Runtime.FeatureFlags(ctx, r.C.InstanceID, &runtime.SecurityClaims{UserAttributes: alertQueryForAttributes(a, adminMeta)})
		if err != nil {
			return fmt.Errorf("failed to resolve feature flags: %w", err)
		}
		if !flags["alerts"] {
			executeErr = errors.New(`alerts created from an embed require the "alerts" feature flag to be enabled for embed users`)
		}
	}

	// Run alert queries and send notifications.
	// Connectors that query as the signed-in user (OBO) run them as the user the admin service verified, if any.
	if executeErr == nil {
		var oboEmail string
		if adminMeta != nil {
			oboEmail = adminMeta.QueryForOBOEmail
		}
		executeErr = r.executeAllWrapped(withOBOCaller(ctx, oboEmail), self, a, adminMeta, triggerTime, adhocTrigger)
	}
	if executeErr == nil {
		return nil
	}

	// If it's a cancellation, don't add the error to the execution history.
	// The controller may for example cancel if the runtime is restarting or the underlying source is scheduled to refresh.
	if errors.Is(executeErr, context.Canceled) {
		// If there's a CurrentExecution, pretend it never happened
		if a.State.CurrentExecution != nil {
			a.State.CurrentExecution = nil
			err := r.C.UpdateState(ctx, self.Meta.Name, self)
			if err != nil {
				return err
			}
		}
		return executeErr
	}

	// There was an execution error. Add it to the execution history.
	if a.State.CurrentExecution == nil {
		// CurrentExecution will only be nil if we never made it to the point of checking the alert query.
		a.State.CurrentExecution = &runtimev1.AlertExecution{
			Adhoc:         adhocTrigger,
			ExecutionTime: nil, // NOTE: Setting execution time to nil. The only alternative is using triggerTime, but a) it might not be the executionTime, b) it might lead to previousWatermark being advanced too far on the next invocation.
			StartedOn:     timestamppb.Now(),
		}
	}
	a.State.CurrentExecution.Result = &runtimev1.AssertionResult{
		Status:       runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR,
		ErrorMessage: executeErr.Error(),
	}
	a.State.CurrentExecution.FinishedOn = timestamppb.Now()
	err = r.popCurrentExecution(ctx, self, a, adminMeta, alertFailRows{})
	if err != nil {
		return err
	}

	return executeErr
}

// executeAllWrapped is called by executeAll, which wraps it with timeout and writing of errors to the execution history.
func (r *AlertReconciler) executeAllWrapped(ctx context.Context, self *runtimev1.Resource, a *runtimev1.Alert, adminMeta *drivers.AlertMetadata, triggerTime time.Time, adhocTrigger bool) error {
	// Check refs
	err := checkRefs(ctx, r.C, self.Meta.Refs)
	if err != nil {
		return err
	}

	// Evaluate watermark unless refs check failed.
	watermark := triggerTime
	if a.Spec.WatermarkInherit {
		t, ok, err := computeInheritedWatermark(ctx, r.C, self.Meta.Refs, alertQueryPriority)
		if err != nil {
			return err
		}
		if ok {
			watermark = t
		}
		// If !ok, no watermark could be computed. So we'll just stick to triggerTime.
	}

	// Evaluate previous watermark (if any)
	var previousWatermark time.Time
	for _, e := range a.State.ExecutionHistory {
		if e.ExecutionTime != nil {
			previousWatermark = e.ExecutionTime.AsTime()
			break
		}
	}

	// Evaluate intervals
	ts, err := calculateAlertExecutionTimes(a, watermark, previousWatermark)
	if err != nil {
		skipErr := &skipError{}
		if errors.As(err, skipErr) {
			r.C.Logger.Info("Skipped alert check", zap.String("name", self.Meta.Name.Name), zap.String("reason", skipErr.reason), zap.Time("current_watermark", watermark), zap.Time("previous_watermark", previousWatermark), zap.String("interval", a.Spec.IntervalsIsoDuration), observability.ZapCtx(ctx))
			return nil
		}
		r.C.Logger.Error("Internal: failed to calculate execution times", zap.String("name", self.Meta.Name.Name), zap.Error(err), observability.ZapCtx(ctx))
		return err
	}
	if len(ts) == 0 {
		// This should never happen
		r.C.Logger.Error("Internal: no execution times found", zap.String("name", self.Meta.Name.Name), zap.Error(err), observability.ZapCtx(ctx))
		return nil
	}

	// Evaluate alert for each execution time
	for _, t := range ts {
		err := r.executeSingle(ctx, self, a, adminMeta, t, adhocTrigger)
		if err != nil {
			return err
		}
	}

	return nil
}

// executeSingleAlert runs the alert query and maybe sends notifications for a single execution time.
func (r *AlertReconciler) executeSingle(ctx context.Context, self *runtimev1.Resource, a *runtimev1.Alert, adminMeta *drivers.AlertMetadata, executionTime time.Time, adhocTrigger bool) error {
	// Create new execution and save in State.CurrentExecution
	a.State.CurrentExecution = &runtimev1.AlertExecution{
		Adhoc:         adhocTrigger,
		ExecutionTime: timestamppb.New(executionTime),
		StartedOn:     timestamppb.Now(),
	}
	err := r.C.UpdateState(ctx, self.Meta.Name, self)
	if err != nil {
		return err
	}

	// Check the alert and get the result
	res, failRows, executeErr := r.executeSingleWrapped(ctx, self, a, adminMeta, executionTime)

	// If the error is a cancellation/timeout, return (will be retried)
	if errors.Is(executeErr, context.Canceled) || errors.Is(executeErr, context.DeadlineExceeded) {
		return executeErr
	}

	// The error is not a cancellation/timeout. Add it to the execution history. (We don't return it since we want to continue evaluating other execution times.)
	if executeErr != nil {
		res = &runtimev1.AssertionResult{
			Status:       runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR,
			ErrorMessage: fmt.Sprintf("Alert check failed: %s", executeErr.Error()),
		}

		r.C.Logger.Info("Alert errored", zap.String("name", self.Meta.Name.Name), zap.Time("execution_time", executionTime), zap.Error(executeErr), observability.ZapCtx(ctx))
	}

	// Finalize and pop current execution.
	a.State.CurrentExecution.Result = res
	a.State.CurrentExecution.FinishedOn = timestamppb.Now()
	err = r.popCurrentExecution(ctx, self, a, adminMeta, failRows)
	if err != nil {
		return err
	}
	return nil
}

// executeSingleWrapped runs the alert query and returns the result.
// For a failed check, it also returns the rows that matched the alert criteria (up to the alert's rows limit) for inclusion in notifications.
func (r *AlertReconciler) executeSingleWrapped(ctx context.Context, self *runtimev1.Resource, a *runtimev1.Alert, adminMeta *drivers.AlertMetadata, executionTime time.Time) (*runtimev1.AssertionResult, alertFailRows, error) {
	// Log
	r.C.Logger.Info("Checking alert", zap.String("name", self.Meta.Name.Name), zap.Time("execution_time", executionTime), observability.ZapCtx(ctx))

	if a.Spec.Resolver == "" {
		return nil, alertFailRows{}, fmt.Errorf("alert has no resolver")
	}

	rowsLimit := int(a.Spec.NotifyRowsLimit)

	// Tag as alert execution so the metrics queries it runs are attributed to the "alert" source for billing.
	ctx = runtime.WithRequestSource(ctx, runtime.RequestSourceAlert)

	props := a.Spec.ResolverProperties.AsMap()
	args := map[string]any{
		"priority":       alertQueryPriority,
		"execution_time": executionTime,
		"format":         true,
		"limit":          rowsLimit + 1, // The extra row tells whether more rows matched than the notifications include.
	}
	claims := alertQueryClaims(a, adminMeta, nil)
	if a.Spec.Resolver == "ai" {
		// The ai resolver judges the prompt as the alert's condition, and returns a row if it holds.
		props["is_alert"] = true
		// Share the analysis, so every recipient's link can open it, like an AI report in creator mode.
		args["create_shared_session"] = true
		// The analysis runs in a session owned by the user the alert runs for (the parser requires one), with the permissions an AI report gets.
		claims.UserID = a.Spec.GetQueryForUserId()
		claims.Permissions = []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.UseAI}
	}

	res, info, err := r.C.Runtime.Resolve(ctx, &runtime.ResolveOptions{
		InstanceID:         r.C.InstanceID,
		Resolver:           a.Spec.Resolver,
		ResolverProperties: props,
		ProjectDeclared:    false, // Alert templates never access project variables (the parser rejects references to them).
		Args:               args,
		Claims:             claims,
	})
	if err != nil {
		return nil, alertFailRows{}, fmt.Errorf("failed to resolve alert: %w", err)
	}
	defer res.Close()

	var warnings []string
	if info != nil {
		warnings = info.Warnings
	}

	var rows []map[string]any
	for len(rows) <= rowsLimit {
		row, err := res.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, alertFailRows{}, fmt.Errorf("failed to get row from alert resolver: %w", err)
		}
		rows = append(rows, row)
	}

	if len(rows) == 0 {
		r.C.Logger.Info("Alert passed", zap.String("name", self.Meta.Name.Name), zap.Time("execution_time", executionTime), observability.ZapCtx(ctx))
		return &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS, Warnings: warnings}, alertFailRows{}, nil
	}

	r.C.Logger.Info("Alert failed", zap.String("name", self.Meta.Name.Name), zap.Time("execution_time", executionTime), observability.ZapCtx(ctx))

	// Return the first row as the fail row, which is stored in the execution history
	failRow, err := structpb.NewStruct(rows[0])
	if err != nil {
		return nil, alertFailRows{}, fmt.Errorf("failed to convert fail row to proto: %w", err)
	}
	return &runtimev1.AssertionResult{
		Status:   runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
		FailRow:  failRow,
		Warnings: warnings,
	}, newAlertFailRows(res.Schema(), rows, rowsLimit), nil
}

// popCurrentExecution moves the current execution into the execution history and sends notifications if the execution matched the notification criteria.
// At a certain limit, it trims old executions from the history to prevent it from growing unboundedly.
// For a failed check, failRows are the rows to include in notifications.
func (r *AlertReconciler) popCurrentExecution(ctx context.Context, self *runtimev1.Resource, a *runtimev1.Alert, adminMeta *drivers.AlertMetadata, failRows alertFailRows) error {
	if a.State.CurrentExecution == nil {
		panic(fmt.Errorf("attempting to pop current execution when there is none"))
	}

	current := a.State.CurrentExecution

	// td represents the amount of time since we last sent a notification for the current status AND where all intervening executions have returned the same status.
	var td *time.Duration
	var lastNotifyTime time.Time
	if current.ExecutionTime != nil {
		var currT time.Time
		if current.ExecutionTime != nil {
			currT = current.ExecutionTime.AsTime()
		} else {
			currT = current.FinishedOn.AsTime()
		}

		for _, prev := range a.State.ExecutionHistory {
			if prev.Result.Status != current.Result.Status {
				break
			}
			if !prev.SentNotifications {
				// If notifications were not sent we store since when we are suppressing
				if prev.SuppressedSince != nil {
					lastNotifyTime = prev.SuppressedSince.AsTime()
					v := currT.Sub(lastNotifyTime)
					td = &v
					break
				}
				// backward compatibility since we did not store the suppressed time earlier
				continue
			}

			var prevT time.Time
			if prev.ExecutionTime != nil {
				prevT = prev.ExecutionTime.AsTime()
			} else {
				prevT = prev.FinishedOn.AsTime()
			}

			v := currT.Sub(prevT)
			td = &v
			lastNotifyTime = prevT
			break
		}
	}

	// Determine if we should notify/renotify using td
	var notify bool
	if td == nil {
		// The status has changed since the last execution, so we should notify.
		// NOTE: This case may also match in an edge case of execution history limits, but that's fine.
		notify = true
	} else if a.Spec.Renotify {
		if a.Spec.RenotifyAfterSeconds == 0 {
			// The status has not changed since the last execution and there's no renotify suppression period, so we should notify.
			notify = true
		} else if int(td.Seconds()) >= int(a.Spec.RenotifyAfterSeconds) {
			// The status has not changed since the last notification and the last notification was sent more than the renotify suppression period ago, so we should notify.
			notify = true
		} else {
			current.SuppressedSince = timestamppb.New(lastNotifyTime)
		}
	}

	// Get execution time
	var executionTime time.Time
	if current.ExecutionTime != nil {
		executionTime = current.ExecutionTime.AsTime()
	}

	// Generate the notification message to send (if any).
	// Alerts don't notify without admin metadata.
	// It's only missing for alerts created from an embed whose owner couldn't be resolved (see executeAll), and the alert is effectively paused.
	var msg *drivers.AlertStatus
	var aiSessionID string
	if notify && adminMeta != nil {
		switch current.Result.Status {
		case runtimev1.AssertionStatus_ASSERTION_STATUS_PASS:
			if !a.Spec.NotifyOnRecover {
				break
			}

			// Check this is a recovery, i.e. that the previous status was something other than a PASS
			if len(a.State.ExecutionHistory) == 0 {
				break
			}
			prev := a.State.ExecutionHistory[0]
			if prev.Result.Status == runtimev1.AssertionStatus_ASSERTION_STATUS_PASS {
				break
			}

			msg = &drivers.AlertStatus{
				DisplayName:   a.Spec.DisplayName,
				ExecutionTime: executionTime,
				Status:        current.Result.Status,
				IsRecover:     true,
			}
		case runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL:
			if !a.Spec.NotifyOnFail {
				break
			}

			msg = &drivers.AlertStatus{
				DisplayName:   a.Spec.DisplayName,
				ExecutionTime: executionTime,
				Status:        current.Result.Status,
			}
			if a.Spec.Resolver == "ai" {
				// An AI alert's fail row is the analysis's verdict: show its reason instead of the row, and link to the analysis.
				failRow := current.Result.FailRow.AsMap()
				msg.Reason, _ = failRow["reason"].(string)
				aiSessionID, _ = failRow["ai_session_id"].(string)
			} else {
				msg.FailColumns = failRows.columns
				msg.FailRows = failRows.rows
				msg.FailRowsTruncated = failRows.truncated
			}
		case runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR:
			if !a.Spec.NotifyOnError {
				break
			}

			msg = &drivers.AlertStatus{
				DisplayName:    a.Spec.DisplayName,
				ExecutionTime:  executionTime,
				Status:         current.Result.Status,
				ExecutionError: current.Result.ErrorMessage,
			}
		default:
			return fmt.Errorf("unexpected assertion result status: %v", current.Result.Status)
		}
	}

	embedCreated := isEmbedCreatedAlert(a)

	// Alerts created from an embed are opened through the embedder's app, and their recipients may have no access to Rill Cloud.
	// So their notifications have no edit link; they have an unsubscribe link,
	// and the creator's notification has an open link to the embedder's app if rill.yaml configures `embeds.open_url`.
	// The open link only works for the embed user who created the alert, since the embedder's app opens it with their external user ID.
	var embedLink string
	if msg != nil && embedCreated {
		inst, err := r.C.Runtime.Instance(ctx, r.C.InstanceID)
		if err != nil {
			return err
		}
		if inst.EmbedOpenURL != "" {
			embedLink, err = embedopen.Link(inst.EmbedOpenURL, &embedopen.Payload{Kind: embedopen.KindAlert, Name: self.Meta.Name.Name, ExecutionTime: executionTime})
			if err != nil {
				return fmt.Errorf("failed to build open link: %w", err)
			}
		}
	}

	// Send a notification (if applicable)
	var notificationErr error
	var sentNotifications bool
	if msg != nil {
		// Export the rows that triggered the alert to attach them to the emails.
		// The alert's query runs with the same attributes for every recipient, so the data is exported once.
		var attachment *email.Attachment
		var attachmentTooLarge bool
		if msg.Status == runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL && a.Spec.ExportAttach {
			hasEmailRecipients := false
			for _, notifier := range a.Spec.Notifiers {
				if notifier.Connector == "email" && len(pbutil.ToSliceString(notifier.Properties.AsMap()["recipients"])) > 0 {
					hasEmailRecipients = true
					break
				}
			}
			if hasEmailRecipients {
				var err error
				attachment, attachmentTooLarge, err = r.exportAttachment(ctx, self, a, adminMeta, executionTime)
				if err != nil {
					return err
				}
			}
		}

		emails, err := alertNotificationEmails(ctx, r.C, self, a, msg, executionTime)
		if err != nil {
			return err
		}

		// Notifications are sent through every channel, even if an earlier one failed.
		// sent is true once a notification may have reached anyone.
		sent := false
		for _, notifier := range a.Spec.Notifiers {
			var delivery *runtimev1.NotificationDelivery
			var err error
			switch notifier.Connector {
			// TODO: transform email client to notifier
			case "email":
				recipients := pbutil.ToSliceString(notifier.Properties.AsMap()["recipients"])
				delivery = &runtimev1.NotificationDelivery{Channel: "email", RecipientCount: uint32(len(recipients))}
				err = func() error {
					// Emails go through the project's email sender (see runtime.EmailClient), with no fallback to Rill's sender if it fails.
					client, connector, release, err := r.C.Runtime.EmailClient(ctx, r.C.InstanceID)
					delivery.Connector = connector
					if err != nil {
						return fmt.Errorf("failed to send email: %w", err)
					}
					defer release()

					for _, recipient := range recipients {
						// Stop when the check times out or is cancelled, instead of sending the remaining emails.
						if err := ctx.Err(); err != nil {
							return err
						}

						opts := &email.AlertStatus{
							ToEmail:            recipient,
							Template:           emails.template(recipient),
							DisplayName:        msg.DisplayName,
							ExecutionTime:      msg.ExecutionTime,
							Status:             msg.Status,
							IsRecover:          msg.IsRecover,
							FailColumns:        msg.FailColumns,
							FailRows:           msg.FailRows,
							FailRowsTruncated:  msg.FailRowsTruncated,
							Reason:             msg.Reason,
							ExecutionError:     msg.ExecutionError,
							Attachment:         attachment,
							AttachmentTooLarge: attachmentTooLarge,
						}

						// Set recipient-specific URLs from admin metadata.
						// If the admin service sent no links for this recipient, we leave the links blank (no clickthrough available).
						if recipientURLs, ok := adminMeta.RecipientURLs[recipient]; ok && embedCreated {
							if recipientURLs.EmbedOwner {
								opts.OpenLink = embedLink
							}
							opts.UnsubscribeLink = recipientURLs.UnsubscribeURL
						} else if ok {
							// Use recipient-specific URLs (with magic token)
							openLink, err := alertOpenLink(recipientURLs.OpenURL, executionTime, aiSessionID)
							if err != nil {
								return fmt.Errorf("failed to build recipient open url: %w", err)
							}
							opts.OpenLink = openLink
							opts.EditLink = recipientURLs.EditURL
							opts.UnsubscribeLink = recipientURLs.UnsubscribeURL
						}

						err := client.SendAlertStatus(opts)
						if err != nil {
							sent = sent || email.MaybeDelivered(err)
							if connector != "" {
								return fmt.Errorf("failed to send email to %q through %q: %w", recipient, connector, err)
							}
							return fmt.Errorf("failed to send email to %q: %w", recipient, err)
						}
						delivery.SentCount++
						sent = true
					}
					return nil
				}()
			default:
				delivery = &runtimev1.NotificationDelivery{Channel: notifier.Connector, Connector: notifier.Connector}
				err = func() (outErr error) {
					conn, release, err := r.C.Runtime.AcquireHandle(ctx, r.C.InstanceID, notifier.Connector)
					if err != nil {
						return err
					}
					defer release()
					n, err := conn.AsNotifier(notifier.Properties.AsMap())
					if err != nil {
						return err
					}
					// Notifiers other than email aren't tied to a user, so they use the URLs for anonymous recipients (see executeAll).
					urls, ok := adminMeta.RecipientURLs[""]
					if !ok {
						return fmt.Errorf("failed to get recipient URLs for anon user")
					}
					openLink, err := alertOpenLink(urls.OpenURL, executionTime, aiSessionID)
					if err != nil {
						return fmt.Errorf("failed to build recipient open url: %w", err)
					}
					msg.OpenLink = openLink
					msg.EditLink = urls.EditURL
					start := time.Now()
					defer func() {
						totalLatency := time.Since(start).Milliseconds()

						if r.C.Activity != nil {
							r.C.Activity.RecordMetric(ctx, "notifier_total_latency_ms", float64(totalLatency),
								attribute.Bool("failed", outErr != nil),
								attribute.String("connector", notifier.Connector),
								attribute.String("notification_type", "alert_status"),
							)
						}
					}()
					err = n.SendAlertStatus(msg)
					if err != nil {
						return fmt.Errorf("failed to send %s notification: %w", notifier.Connector, err)
					}
					sent = true
					return nil
				}()
			}
			current.Deliveries = append(current.Deliveries, delivery)
			if err != nil {
				// A check cancelled before anything was sent is discarded (see executeAll), so the next check sends the notifications.
				// Otherwise the check is saved with the error, so the next check doesn't send them again.
				if errors.Is(err, context.Canceled) && !sent {
					return err
				}
				notificationErr = err
				delivery.ErrorMessage = err.Error()
			}
		}
		a.State.CurrentExecution.Result.Warnings = append(a.State.CurrentExecution.Result.Warnings, emails.warnings...)
		sentNotifications = true
	}

	// If sending notifications failed, add the error as an execution error.
	if notificationErr != nil {
		a.State.CurrentExecution.Result = &runtimev1.AssertionResult{
			Status:       runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR,
			ErrorMessage: notificationErr.Error(),
		}
	}

	a.State.CurrentExecution.SentNotifications = sentNotifications
	a.State.CurrentExecution.FinishedOn = timestamppb.Now()
	a.State.ExecutionHistory = slices.Insert(a.State.ExecutionHistory, 0, a.State.CurrentExecution)
	a.State.CurrentExecution = nil
	a.State.ExecutionCount++

	if len(a.State.ExecutionHistory) > alertExecutionHistoryLimit {
		a.State.ExecutionHistory = a.State.ExecutionHistory[:alertExecutionHistoryLimit]
	}

	return r.C.UpdateState(ctx, self.Meta.Name, self)
}

// exportAttachment exports the rows that triggered a failed alert check for attaching them to emails.
// If the export fails, it records a warning on the current execution and returns a nil attachment,
// so the emails are still sent without the attachment.
// The returned bool is true if the export was too large to attach.
// It only returns an error on cancellation, so the alert is retried instead of sending emails without the attachment.
// A timeout is not retried by executeAll, so it is handled like other export failures to avoid dropping the notifications.
func (r *AlertReconciler) exportAttachment(ctx context.Context, self *runtimev1.Resource, a *runtimev1.Alert, adminMeta *drivers.AlertMetadata, executionTime time.Time) (*email.Attachment, bool, error) {
	// Tag as alert execution so the export query is attributed to the "alert" source for billing.
	ctx = runtime.WithRequestSource(ctx, runtime.RequestSourceAlert)

	attachment, err := exportAttachment(ctx, r.C, &exportAttachmentOptions{
		ResolverProperties: a.Spec.ResolverProperties.AsMap(),
		Annotations:        a.Spec.Annotations,
		ExecutionTime:      executionTime,
		Claims:             alertQueryClaims(a, adminMeta, []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics}),
		Format:             a.Spec.ExportFormat,
		IncludeHeader:      a.Spec.ExportIncludeHeader,
		Limit:              a.Spec.ExportLimit,
		Priority:           alertQueryPriority,
	})
	if errors.Is(err, context.Canceled) {
		return nil, false, err
	}
	if errors.Is(err, errAttachmentTooLarge) {
		warning := fmt.Sprintf("The rows that triggered the alert were not attached to emails because they are larger than %d MB", exportAttachmentSizeLimit/1024/1024)
		a.State.CurrentExecution.Result.Warnings = append(a.State.CurrentExecution.Result.Warnings, warning)
		return nil, true, nil
	}
	if err != nil {
		r.C.Logger.Warn("Failed to export alert attachment", zap.String("name", self.Meta.Name.Name), zap.Time("execution_time", executionTime), zap.Error(err), observability.ZapCtx(ctx))
		warning := fmt.Sprintf("The rows that triggered the alert were not attached to emails: %s", err.Error())
		a.State.CurrentExecution.Result.Warnings = append(a.State.CurrentExecution.Result.Warnings, warning)
		return nil, false, nil
	}
	return attachment, false, nil
}

// calculateAlertExecutionTimes calculates the execution times for an alert, taking into consideration the alert's intervals configuration and previous executions.
// If the alert is not configured to run on intervals, it will return a slice containing only the current watermark.
// If the alert should not be executed, it returns a skipError explaining why.
func calculateAlertExecutionTimes(a *runtimev1.Alert, watermark, previousWatermark time.Time) ([]time.Time, error) {
	// If the watermark is unchanged, skip the check.
	// NOTE: It might make sense to make this configurable in the future, but the use cases seem limited.
	// The watermark can only be unchanged if watermark="inherit" and since that indicates watermarks can be trusted, why check for the same watermark?
	if watermark.Equal(previousWatermark) {
		return nil, skipError{reason: "watermark is unchanged"}
	}

	// If the alert is not configured to run on intervals, always check it for the current watermark.
	if a.Spec.IntervalsIsoDuration == "" {
		return []time.Time{watermark}, nil
	}

	// Note: The watermark and previousWatermark may be unaligned with the alert's interval duration.

	// Parse the interval duration
	// The YAML parser validates it as a StandardDuration, so this shouldn't fail.
	di, err := duration.ParseISO8601(a.Spec.IntervalsIsoDuration)
	if err != nil {
		return nil, fmt.Errorf("failed to parse interval duration: %w", err)
	}
	d, ok := di.(duration.StandardDuration)
	if !ok {
		return nil, fmt.Errorf("interval duration %q is not a standard ISO 8601 duration", a.Spec.IntervalsIsoDuration)
	}

	// Extract time zone
	tz := time.UTC
	if a.Spec.RefreshSchedule != nil && a.Spec.RefreshSchedule.TimeZone != "" {
		tz, err = time.LoadLocation(a.Spec.RefreshSchedule.TimeZone)
		if err != nil {
			return nil, fmt.Errorf("failed to load time zone %q: %w", a.Spec.RefreshSchedule.TimeZone, err)
		}
	}

	// Compute the last end time (rounded to the interval duration)
	// NOTE: Hardcoding firstDayOfWeek and firstMonthOfYear. We might consider inferring these from the underlying metrics view (or just customizing in the `intervals:` clause) in the future.
	end := watermark.In(tz)
	if a.Spec.IntervalsCheckUnclosed {
		// Ceil
		t := d.Truncate(end, 1, 1)
		if !t.Equal(end) {
			end = d.Add(t)
		}
	} else {
		// Floor
		end = d.Truncate(end, 1, 1)
	}

	// If there isn't a previous watermark, we'll just check the current watermark.
	if previousWatermark.IsZero() {
		return []time.Time{end}, nil
	}

	// Skip if end isn't past the previous watermark (unless we're supposed to check unclosed intervals)
	if !a.Spec.IntervalsCheckUnclosed && !end.After(previousWatermark) {
		return nil, skipError{reason: "watermark has not advanced by a full interval"}
	}

	// Set a limit on the number of intervals to check
	limit := int(a.Spec.IntervalsLimit)
	if limit <= 0 {
		limit = alertDefaultIntervalsLimit
	}

	// Calculate the execution times
	ts := []time.Time{end}
	for i := 0; i < limit; i++ {
		t := ts[len(ts)-1]
		t = d.Sub(t)
		if !t.After(previousWatermark) {
			break
		}
		ts = append(ts, t)
	}

	// Reverse execution times so we run them in chronological order
	slices.Reverse(ts)

	return ts, nil
}

// alertQueryClaims returns the security claims that the alert's queries run with.
// For alerts created from an embed, the claims also include the user ID and resource restrictions that the admin service resolved for the embed user.
func alertQueryClaims(a *runtimev1.Alert, adminMeta *drivers.AlertMetadata, perms []runtime.Permission) *runtime.SecurityClaims {
	claims := &runtime.SecurityClaims{
		UserAttributes: alertQueryForAttributes(a, adminMeta),
		Permissions:    perms,
	}
	if adminMeta != nil {
		claims.UserID = adminMeta.QueryForUserID
		claims.AdditionalRules = runtime.SecurityRulesForResources(adminMeta.RestrictResources, adminMeta.Resources)
	}
	return claims
}

// isEmbedCreatedAlert returns true if the alert was created from an embed.
// The embed owner annotation is only set by the admin service for alerts created from an embed.
func isEmbedCreatedAlert(a *runtimev1.Alert) bool {
	return a.Spec.Annotations["admin_embed_owner_id"] != ""
}

// alertFailRows are the rows that matched an alert's criteria, formatted for inclusion in notifications.
// It's passed by value, so code that sends notifications never has to check it for nil.
type alertFailRows struct {
	columns   []string
	rows      [][]string
	truncated bool
}

// newAlertFailRows formats rows that matched an alert's criteria for inclusion in notifications.
// It orders the columns like the schema's fields if the schema has a field for every key of the first row,
// and otherwise by name; a row that lacks a column shows it as null.
// If there are more than limit rows, it keeps the first limit rows and marks the result as truncated.
func newAlertFailRows(schema *runtimev1.StructType, rows []map[string]any, limit int) alertFailRows {
	res := alertFailRows{}
	if len(rows) > limit {
		rows = rows[:limit]
		res.truncated = true
	}
	if len(rows) == 0 {
		return res
	}

	fieldNames := make(map[string]bool, len(schema.GetFields()))
	for _, f := range schema.GetFields() {
		fieldNames[f.Name] = true
	}
	describesRows := len(fieldNames) > 0
	for k := range rows[0] {
		if !fieldNames[k] {
			describesRows = false
			break
		}
	}
	if describesRows {
		for _, f := range schema.GetFields() {
			res.columns = append(res.columns, f.Name)
		}
	} else {
		for k := range rows[0] {
			res.columns = append(res.columns, k)
		}
		sort.Strings(res.columns)
	}

	res.rows = make([][]string, len(rows))
	for i, row := range rows {
		res.rows[i] = make([]string, len(res.columns))
		for j, c := range res.columns {
			res.rows[i][j] = alertValueString(row[c])
		}
	}
	return res
}

// alertValueString formats a value of a row that matched an alert's criteria for display in notifications.
func alertValueString(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case float64:
		// Avoid the exponent notation that fmt uses for large numbers, which is common for numbers decoded from JSON.
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// alertQueryForAttributes returns the user attributes that the alert's query runs with.
func alertQueryForAttributes(a *runtimev1.Alert, adminMeta *drivers.AlertMetadata) map[string]any {
	if a.Spec.GetQueryForAttributes() != nil { // Explicit attributes take precedence
		return a.Spec.GetQueryForAttributes().AsMap()
	}
	if adminMeta != nil {
		return adminMeta.QueryForAttributes
	}
	return nil
}

// alertOpenLink builds a notification's open link, which opens the alert's data at the check's execution time.
// An AI alert's link also names the session of its analysis, which the open page redirects to.
func alertOpenLink(openURL string, executionTime time.Time, aiSessionID string) (string, error) {
	u, err := url.Parse(openURL)
	if err != nil {
		return "", err
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", err
	}
	q.Set("execution_time", executionTime.UTC().Format(time.RFC3339))
	if aiSessionID != "" {
		q.Set("session_id", aiSessionID)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// skipError is a special error type that indicates that an action should be skipped with a reason why.
type skipError struct {
	reason string
}

// Error implements the error interface.
func (s skipError) Error() string {
	return fmt.Sprintf("skipped: %s", s.reason)
}

func latestAlertWarnings(a *runtimev1.Alert) []string {
	if a.State != nil && len(a.State.ExecutionHistory) > 0 {
		return a.State.ExecutionHistory[len(a.State.ExecutionHistory)-1].Result.Warnings
	}
	return nil
}
