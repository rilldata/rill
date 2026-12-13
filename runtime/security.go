package runtime

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/hashicorp/golang-lru/simplelru"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/slack"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/expressionpb"
	"github.com/rilldata/rill/runtime/pkg/pbutil"
	"go.uber.org/zap"
	"google.golang.org/protobuf/encoding/protojson"
)

// ErrForbidden is returned when an action is not allowed.
var ErrForbidden = errors.New("action not allowed")

// Permission represents runtime access permissions.
type Permission int

const (
	// System-level permissions
	ManageInstances Permission = 0x01

	// Instance-level permissions
	ReadInstance   Permission = 0x11
	ManageInstance Permission = 0x12
	EditTrigger    Permission = 0x20
	ReadRepo       Permission = 0x13
	EditRepo       Permission = 0x14
	ReadObjects    Permission = 0x15
	ReadOLAP       Permission = 0x16
	ReadMetrics    Permission = 0x17
	ReadProfiling  Permission = 0x18
	ReadAPI        Permission = 0x19
	ReadResolvers  Permission = 0x1A
	UseAI          Permission = 0x1B
)

// AllPermissions is a list of all valid Permission values.
var AllPermissions = []Permission{
	ManageInstances,
	ReadInstance,
	ManageInstance,
	EditTrigger,
	ReadRepo,
	EditRepo,
	ReadObjects,
	ReadOLAP,
	ReadMetrics,
	ReadProfiling,
	ReadAPI,
	ReadResolvers,
	UseAI,
}

// SecurityClaims represents contextual information for the enforcement of security rules.
// Note that it does not consider instance IDs, which must be handled/checked by the code that creates the SecurityClaims.
type SecurityClaims struct {
	// UserID is the ID of the end user (or service account).
	UserID string
	// UserAttributes about the current user (or service account). Usually exposed through templating as {{ .user }}.
	UserAttributes map[string]any
	// Permissions is a list of assigned permissions.
	Permissions []Permission
	// AdditionalRules are optional security rules to apply *in addition* to the built-in rules and the rules defined on the requested resource.
	// These are currently leveraged by the admin service to enforce restrictions for magic auth tokens.
	AdditionalRules []*runtimev1.SecurityRule
	// SkipChecks enables completely skipping all security checks. Used in local development.
	SkipChecks bool
}

// Admin is a convenience function for extracting an "admin" bool from the user attributes.
func (c *SecurityClaims) Admin() bool {
	if c.UserAttributes == nil {
		return false
	}
	admin, _ := c.UserAttributes["admin"].(bool)
	return admin
}

// Can returns true if the claims have the specified permission.
func (c *SecurityClaims) Can(p Permission) bool {
	if c.SkipChecks {
		return true
	}
	return slices.Contains(c.Permissions, p)
}

// MarshalJSON serializes the SecurityClaims to JSON.
// It serializes the AdditionalRules using protojson.
func (c *SecurityClaims) MarshalJSON() ([]byte, error) {
	tmp := securityClaimsJSON{
		UserID:          c.UserID,
		UserAttributes:  c.UserAttributes,
		Permissions:     c.Permissions,
		AdditionalRules: make([]json.RawMessage, len(c.AdditionalRules)),
		SkipChecks:      c.SkipChecks,
	}

	for i, rule := range c.AdditionalRules {
		data, err := protojson.Marshal(rule)
		if err != nil {
			return nil, err
		}
		tmp.AdditionalRules[i] = data
	}

	return json.Marshal(tmp)
}

// UnmarshalJSON deserializes the SecurityClaims from JSON.
// It deserializes the AdditionalRules using protojson.
func (c *SecurityClaims) UnmarshalJSON(data []byte) error {
	tmp := securityClaimsJSON{}
	if err := json.Unmarshal(data, &tmp); err != nil {
		return err
	}

	c.UserID = tmp.UserID
	c.UserAttributes = tmp.UserAttributes
	c.Permissions = tmp.Permissions
	c.AdditionalRules = make([]*runtimev1.SecurityRule, len(tmp.AdditionalRules))
	for i, data := range tmp.AdditionalRules {
		rule := &runtimev1.SecurityRule{}
		if err := protojson.Unmarshal(data, rule); err != nil {
			return err
		}
		c.AdditionalRules[i] = rule
	}
	c.SkipChecks = tmp.SkipChecks

	return nil
}

// securityClaimsJSON is a JSON-serializable representation of SecurityClaims.
// SecurityClaims can't be directly serialized to JSON because the SecurityRule proto is not directly JSON serializable.
type securityClaimsJSON struct {
	UserID          string            `json:"uid"`
	UserAttributes  map[string]any    `json:"attrs"`
	Permissions     []Permission      `json:"perms"`
	AdditionalRules []json.RawMessage `json:"rules"`
	SkipChecks      bool              `json:"skip"`
}

// ResolvedSecurity represents the resolved security rules for a given claims against a specific resource.
type ResolvedSecurity struct {
	access      *bool
	fieldAccess map[string]bool
	// rowFilters are the templates of the SQL row filters that apply.
	// They are resolved with rowFilterData when a query runs, for the query's dialect (see RowFilter).
	rowFilters    []string
	rowFilterData parser.TemplateData
	queryFilter   *runtimev1.Expression
	// visibility evaluates the `if` conditions that decide which content of a canvas the claims can see.
	// It's only set for canvases, and is nil when security checks are skipped, in which case all of the canvas's content is visible.
	visibility *VisibilityConditions
}

// CanAccess returns whether the resource can be accessed.
func (r *ResolvedSecurity) CanAccess() bool {
	if r.access == nil {
		return false
	}
	return *r.access
}

// CanAccessAllFields returns whether all fields in the resource are allowed.
func (r *ResolvedSecurity) CanAccessAllFields() bool {
	// If there are no field access rules, all fields are allowed
	return r.fieldAccess == nil
}

// CanAccessField evaluates whether a specific field in the resource is allowed.
func (r *ResolvedSecurity) CanAccessField(field string) bool {
	if !r.CanAccess() {
		return false
	}

	if r.CanAccessAllFields() {
		return true
	}

	// If not explicitly allowed, it's an implicit deny
	return r.fieldAccess[field]
}

// RowFilter returns a raw SQL expression to apply to the WHERE clause when querying the resource in the given dialect.
// The row filters are resolved for the dialect, so that the values they render with the as_sql_* functions are escaped for the database that runs the query.
func (r *ResolvedSecurity) RowFilter(dialect drivers.Dialect) (string, error) {
	td := r.rowFilterData
	td.Dialect = dialect
	var res string
	for _, tmpl := range r.rowFilters {
		sql, err := parser.ResolveTemplate(tmpl, td, false)
		if err != nil {
			return "", fmt.Errorf("security policy: failed to resolve row filter: %w", err)
		}
		if res == "" {
			res = sql
		} else {
			res = fmt.Sprintf("(%s) AND (%s)", res, sql)
		}
	}
	return res, nil
}

// QueryFilter returns a query expression to apply when querying the resource.
func (r *ResolvedSecurity) QueryFilter() *runtimev1.Expression {
	return r.queryFilter
}

// MarshalJSON returns an error to prevent ResolvedSecurity from being serialized.
// Its fields are unexported, so it would otherwise serialize as an empty object,
// which leaks data across callers if it's used in a cache key (such as in runtime.Query.Key).
// Cache keys should include the SecurityClaims instead.
func (r *ResolvedSecurity) MarshalJSON() ([]byte, error) {
	return nil, errors.New("ResolvedSecurity can't be serialized: use SecurityClaims instead")
}

// truth is the compass that guides us through the labyrinth of existence.
var truth = true

// ResolvedSecurityOpen is a ResolvedSecurity that allows access with no restrictions.
var ResolvedSecurityOpen = &ResolvedSecurity{
	access:      &truth,
	fieldAccess: nil,
	queryFilter: nil,
}

// ResolvedSecurityClosed is a ResolvedSecurity that denies access.
var ResolvedSecurityClosed = &ResolvedSecurity{
	access:      nil,
	fieldAccess: nil,
	queryFilter: nil,
}

// allowAccessRule is a security rule that allows access.
var allowAccessRule = &runtimev1.SecurityRule{
	Rule: &runtimev1.SecurityRule_Access{
		Access: &runtimev1.SecurityRuleAccess{
			Allow: true,
		},
	},
}

// SecurityRulesForResources returns security rules that limit access to the given resources, if restricted is true.
// Each resource grants transitive access to its dependencies, and access to anything else is denied.
// It is used by the admin service to limit runtime JWTs, and by reports that are limited to specific resources.
func SecurityRulesForResources(restricted bool, resources []*runtimev1.ResourceName) []*runtimev1.SecurityRule {
	if !restricted {
		// No resource restrictions
		return nil
	}
	if len(resources) == 0 {
		// No access to any resources
		return []*runtimev1.SecurityRule{{
			Rule: &runtimev1.SecurityRule_Access{
				Access: &runtimev1.SecurityRuleAccess{
					Allow: false,
				},
			},
		}}
	}

	rules := make([]*runtimev1.SecurityRule, 0, len(resources))
	for _, r := range resources {
		if r.Kind == "" || r.Name == "" {
			continue
		}
		rules = append(rules, &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_TransitiveAccess{
				TransitiveAccess: &runtimev1.SecurityRuleTransitiveAccess{
					Resource: r,
				},
			},
		})
	}
	return rules
}

// securityEngine is an engine for resolving security rules and caching the results.
type securityEngine struct {
	cache *simplelru.LRU
	// visibilityCache holds a *VisibilityConditions per instance, environment, variables and claims.
	visibilityCache *simplelru.LRU
	// lock guards the caches; it isn't held while evaluating rules, since that can call DuckDB.
	lock   sync.Mutex
	logger *zap.Logger
	rt     *Runtime
}

// newSecurityEngine creates a new security engine with a given cache size.
func newSecurityEngine(cacheSize int, logger *zap.Logger, rt *Runtime) *securityEngine {
	cache, err := simplelru.NewLRU(cacheSize, nil)
	if err != nil {
		panic(err)
	}
	visibilityCache, err := simplelru.NewLRU(cacheSize, nil)
	if err != nil {
		panic(err)
	}
	return &securityEngine{cache: cache, visibilityCache: visibilityCache, logger: logger, rt: rt}
}

// resolveSecurity resolves the security rules for a given resource and user context.
// uncheckedArgs is whether the instance has UncheckedTemplateArgsAnnotation.
func (p *securityEngine) resolveSecurity(ctx context.Context, instanceID, environment string, vars map[string]string, uncheckedArgs bool, claims *SecurityClaims, r *runtimev1.Resource) (*ResolvedSecurity, error) {
	// If security checks are skipped, return open access
	if claims.SkipChecks {
		return ResolvedSecurityOpen, nil
	}

	expandedRules, err := p.expandTransitiveAccessRules(ctx, instanceID, claims)
	if err != nil {
		return nil, fmt.Errorf("failed to expand security rules: %w", err)
	}

	// Combine rules with any contained in the resource itself
	rules := p.resolveRules(claims, expandedRules, r)

	return p.resolveRulesForResource(instanceID, environment, vars, uncheckedArgs, claims, r, rules, nil, "")
}

// resolveConnectorSecurity resolves the security policy declared on an MCP connector (its "security" block) for the given claims.
// Unlike resolveSecurity, it does not fall back to admin-only access for connector resources: a connector without rules is open to everyone,
// mirroring metrics views. tools are the names of the tools the server exposes to the user; they play the role of fields in include/exclude rules.
func (p *securityEngine) resolveConnectorSecurity(ctx context.Context, instanceID, environment string, vars map[string]string, uncheckedArgs bool, claims *SecurityClaims, r *runtimev1.Resource, tools []string) (*ResolvedSecurity, error) {
	if claims.SkipChecks {
		return ResolvedSecurityOpen, nil
	}
	spec := r.GetConnector().GetSpec()
	if spec == nil {
		return nil, fmt.Errorf("resource %q is not a connector", r.Meta.Name.Name)
	}

	rules, err := p.expandTransitiveAccessRules(ctx, instanceID, claims)
	if err != nil {
		return nil, fmt.Errorf("failed to expand security rules: %w", err)
	}
	if len(spec.SecurityRules) == 0 {
		rules = append(rules, allowAccessRule)
	} else {
		rules = append(rules, spec.SecurityRules...)
	}

	sortedTools := slices.Clone(tools)
	slices.Sort(sortedTools)
	cacheSalt := "connector:" + strings.Join(sortedTools, ",")
	return p.resolveRulesForResource(instanceID, environment, vars, uncheckedArgs, claims, r, rules, sortedTools, cacheSalt)
}

// resolveRulesForResource applies the given rules to the resource for the claims, using the cache.
// fields optionally overrides the fields that field access rules apply to (used for connector tools); cacheSalt must distinguish such calls.
func (p *securityEngine) resolveRulesForResource(instanceID, environment string, vars map[string]string, uncheckedArgs bool, claims *SecurityClaims, r *runtimev1.Resource, rules []*runtimev1.SecurityRule, fields []string, cacheSalt string) (*ResolvedSecurity, error) {
	// Exit early if all rules are nil
	var validRule bool
	for _, rule := range rules {
		if rule != nil {
			validRule = true
			break
		}
	}
	if !validRule {
		return ResolvedSecurityClosed, nil
	}

	if uncheckedArgs {
		cacheSalt += "\x00" + UncheckedTemplateArgsAnnotation
	}
	cacheKey, err := computeCacheKey(instanceID, environment, claims, r, cacheSalt)
	if err != nil {
		return nil, fmt.Errorf("failed to compute cache key: %w", err)
	}

	p.lock.Lock()
	cached, ok := p.cache.Get(cacheKey)
	p.lock.Unlock()
	if ok {
		return cached.(*ResolvedSecurity), nil
	}

	templateData := securityTemplateData(environment, vars, claims, r)
	templateData.UncheckedArgs = uncheckedArgs

	// Apply rules
	res := &ResolvedSecurity{}
	for _, rule := range rules {
		if rule == nil {
			continue
		}

		// As an optimization, if we've already determined that access is denied, we skip the rest of the rules
		if res.access != nil && !*res.access {
			break
		}

		switch rule := rule.Rule.(type) {
		case *runtimev1.SecurityRule_Access:
			err := p.applySecurityRuleAccess(res, r, rule.Access, templateData)
			if err != nil {
				return nil, fmt.Errorf("security policy: failed to resolve access: %w", err)
			}
		case *runtimev1.SecurityRule_FieldAccess:
			err := p.applySecurityRuleFieldAccess(res, r, rule.FieldAccess, templateData, fields)
			if err != nil {
				return nil, fmt.Errorf("security policy: failed to resolve field access: %w", err)
			}
		case *runtimev1.SecurityRule_RowFilter:
			err := p.applySecurityRuleRowFilter(res, r, rule.RowFilter, templateData)
			if err != nil {
				return nil, fmt.Errorf("security policy: failed to resolve row filter: %w", err)
			}
		}
	}

	// Due to the optimization that we skip rules if access is denied, we clear the other fields to ensure consistent output regardless of rule order.
	if res.access != nil && !*res.access {
		res.fieldAccess = nil
		res.rowFilters = nil
		res.queryFilter = nil
	}

	// Apply the `if` conditions that decide which content of a canvas the claims can see.
	// The canvas's conditions are evaluated lazily when its content is pruned.
	// An inline canvas component inherits the conditions of its item, so a viewer who can't see the item can't access the component either.
	if res.CanAccess() && (r.Meta.Name.Kind == ResourceKindCanvas || r.Meta.Name.Kind == ResourceKindComponent) {
		// `if` conditions never access project variables (the parser rejects references to them), so none are passed.
		visibility, err := p.visibilityConditions(instanceID, environment, nil, claims)
		if err != nil {
			return nil, err
		}
		if r.Meta.Name.Kind == ResourceKindCanvas {
			res.visibility = visibility
		} else if !visibility.ComponentMet(r) {
			res.access = new(bool)
		}
	}

	p.lock.Lock()
	p.cache.Add(cacheKey, res)
	p.lock.Unlock()

	return res, nil
}

// visibilityConditions returns the evaluator of `if` conditions for the claims.
// It's cached so its memoized results are shared by every canvas and component the claims access.
func (p *securityEngine) visibilityConditions(instanceID, environment string, vars map[string]string, claims *SecurityClaims) (*VisibilityConditions, error) {
	hash := md5.New()
	for _, s := range []string{instanceID, environment} {
		if _, err := hash.Write([]byte(s)); err != nil {
			return nil, err
		}
	}
	for _, v := range []any{vars, claims} {
		data, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		if _, err := hash.Write(data); err != nil {
			return nil, err
		}
	}
	cacheKey := hex.EncodeToString(hash.Sum(nil))

	p.lock.Lock()
	defer p.lock.Unlock()
	if cached, ok := p.visibilityCache.Get(cacheKey); ok {
		return cached.(*VisibilityConditions), nil
	}
	// Conditions don't depend on the resource that declares them, so the template data has no Self.
	visibility := newVisibilityConditions(securityTemplateData(environment, vars, claims, nil))
	p.visibilityCache.Add(cacheKey, visibility)
	return visibility, nil
}

// resolveRules combines the provided rules with built-in rules and rules declared in the resource itself.
// NOTE: The default behavior is to deny access unless there is a rule that grants it (and no other rule explicitly denies it).
func (p *securityEngine) resolveRules(claims *SecurityClaims, rules []*runtimev1.SecurityRule, r *runtimev1.Resource) []*runtimev1.SecurityRule {
	switch r.Meta.Name.Kind {
	// Admins and creators/recipients can access an alert.
	case ResourceKindAlert:
		spec := r.GetAlert().Spec
		rule := p.builtInAlertSecurityRule(r.Meta.Name, spec, claims, rules)
		if rule != nil {
			// Prepend instead of append since the rule is likely to lead to a quick deny access
			rules = append([]*runtimev1.SecurityRule{rule}, rules...)
		}
	// Everyone can access an API.
	case ResourceKindAPI:
		spec := r.GetApi().Spec
		if len(spec.SecurityRules) == 0 {
			rules = append(rules, allowAccessRule)
		} else {
			rules = append(rules, spec.SecurityRules...)
		}
	// Everyone can access a component.
	case ResourceKindComponent:
		rules = append(rules, allowAccessRule)
	// Determine access using the canvas' security rules. If there are none, then everyone can access it,
	// unless the canvas is admin-managed (e.g. a personal canvas) in which case only the owner and admins can access it.
	case ResourceKindCanvas:
		spec := r.GetCanvas().State.ValidSpec
		if spec == nil {
			spec = r.GetCanvas().Spec // Not ideal, but better than giving access to the full resource
		}
		if isAdminManagedAnnotations(spec.Annotations) {
			// Personal / admin-managed canvas: only owner and admins can access. No default-allow fallthrough.
			rule := p.builtInCanvasSecurityRule(r.Meta.Name, spec, claims)
			if rule != nil {
				rules = append([]*runtimev1.SecurityRule{rule}, rules...)
			}
		} else if len(spec.SecurityRules) == 0 {
			rules = append(rules, allowAccessRule)
		} else {
			rules = append(rules, spec.SecurityRules...)
		}
	// Determine access using the metrics view's security rules. If there are none, then everyone can access it.
	case ResourceKindMetricsView:
		spec := r.GetMetricsView().State.ValidSpec
		if spec == nil {
			spec = r.GetMetricsView().Spec // Not ideal, but better than giving access to the full resource
		}
		if len(spec.SecurityRules) == 0 {
			rules = append(rules, allowAccessRule)
		} else {
			rules = append(rules, spec.SecurityRules...)
		}
	// Determine access using the explore's security rules. If there are none, then everyone can access it.
	case ResourceKindExplore:
		spec := r.GetExplore().State.ValidSpec
		if spec == nil {
			// Tricky, since security rules on an explore are usually derived from its metrics view and added to ValidSpec during reconciliation.
			// So we don't want to just fallback to r.GetExplore().Spec here.
			// Instead, we give access to admins and not to others.
			if claims.Admin() {
				rules = append(rules, allowAccessRule)
			}
		} else if len(spec.SecurityRules) == 0 {
			rules = append(rules, allowAccessRule)
		} else {
			rules = append(rules, spec.SecurityRules...)
		}
	// Admins and creators/recipients can access a report.
	case ResourceKindReport:
		spec := r.GetReport().Spec
		rule := p.builtInReportSecurityRule(r.Meta.Name, spec, claims, rules)
		if rule != nil {
			// Prepend instead of append since the rule is likely to lead to a quick deny access
			rules = append([]*runtimev1.SecurityRule{rule}, rules...)
		}
	// Everyone can access a theme.
	case ResourceKindTheme:
		rules = append(rules, allowAccessRule)
	// Everyone who can use AI features can access a skill, since skills are instructions served to the AI on their behalf.
	// This means skills must never contain secrets: they are visible to viewers, not just editors.
	case ResourceKindSkill:
		if claims.Can(UseAI) {
			rules = append(rules, allowAccessRule)
		}
	// All other resources can only be accessed by admins.
	default:
		if claims.Admin() {
			rules = append(rules, allowAccessRule)
		}
	}
	return rules
}

// builtInAlertSecurityRule returns a built-in security rule to apply to an alert.
//
// TODO: This implementation is hard-coded specifically to properties currently set by the admin server.
// Should we refactor to a generic implementation where the admin server provides a conditional rule in the JWT instead?
func (p *securityEngine) builtInAlertSecurityRule(alertRes *runtimev1.ResourceName, spec *runtimev1.AlertSpec, claims *SecurityClaims, rules []*runtimev1.SecurityRule) *runtimev1.SecurityRule {
	var explicitAllow bool
	// Allow if the user is an admin
	if claims.Admin() {
		explicitAllow = true
	}

	// Extract attributes
	var email, userID string
	if len(claims.UserAttributes) != 0 {
		userID, _ = claims.UserAttributes["id"].(string)
		email, _ = claims.UserAttributes["email"].(string)
	}

	// Alerts created from an embed are only accessible to admins and the embed user who created them (same as reports).
	// Recipients don't get access, since they may be other embed users or project members, and the alert shouldn't leak the owner or other recipients.
	// The embed user is identified by the subject of the embed's runtime JWT, which is stored in the "admin_embed_owner_id" annotation.
	if spec.Annotations["admin_embed_owner_id"] != "" {
		explicitAllow = claims.Admin() || (claims.UserID != "" && claims.UserID == spec.Annotations["admin_embed_owner_id"])
	} else {
		// Allow if the owner is accessing the alert
		if spec.Annotations["admin_owner_user_id"] != "" && userID == spec.Annotations["admin_owner_user_id"] {
			explicitAllow = true
		}

		// Allow if the user is an email recipient
		for _, notifier := range spec.Notifiers {
			switch notifier.Connector {
			case "email":
				recipients := pbutil.ToSliceString(notifier.Properties.AsMap()["recipients"])
				for _, recipient := range recipients {
					if recipient == email {
						explicitAllow = true
					}
				}
			case "slack":
				props, err := slack.DecodeProps(notifier.Properties.AsMap())
				if err != nil {
					p.logger.Error("failed to decode slack notifier properties", zap.Error(err))
					continue
				}
				for _, user := range props.Users {
					if user == email {
						explicitAllow = true
					}
				}
				// Note - A hack to allow slack channel users to access the alert. This also means that any alert configured with a slack channel will be viewable by any user part of the project and will appear in their alert list.
				if len(props.Channels) > 0 {
					explicitAllow = true
				}
			}
		}
	}

	if !explicitAllow {
		// Don't allow (but don't deny either)
		return nil
	}
	// check if there is a security access rule with exclusive flag if yes then append to condition of the same rule
	// otherwise create a security rule with allow true for this report resource
	for _, rule := range rules {
		if accessRule, ok := rule.Rule.(*runtimev1.SecurityRule_Access); ok {
			if accessRule.Access.Exclusive {
				// append to condition resources
				accessRule.Access.ConditionResources = append(accessRule.Access.ConditionResources, alertRes)
				return nil
			}
		}
	}
	return &runtimev1.SecurityRule{
		Rule: &runtimev1.SecurityRule_Access{
			Access: &runtimev1.SecurityRuleAccess{
				Allow:              true,
				ConditionResources: []*runtimev1.ResourceName{alertRes},
			},
		},
	}
}

// builtInReportSecurityRule returns a built-in security rule to apply to a report.
//
// TODO: This implementation is hard-coded specifically to properties currently set by the admin server.
// Should we refactor to a generic implementation where the admin server provides a conditional rule in the JWT instead?
func (p *securityEngine) builtInReportSecurityRule(reportRes *runtimev1.ResourceName, spec *runtimev1.ReportSpec, claims *SecurityClaims, rules []*runtimev1.SecurityRule) *runtimev1.SecurityRule {
	var explicitAllow bool
	// Allow if the user is an admin
	if claims.Admin() {
		explicitAllow = true
	}

	// Extract attributes
	var email, userID string
	if len(claims.UserAttributes) != 0 {
		userID, _ = claims.UserAttributes["id"].(string)
		email, _ = claims.UserAttributes["email"].(string)
	}

	// Reports created from an embed are only accessible to admins and the embed user who created them.
	// Recipients don't get access, since they may be other embed users or project members, and the report shouldn't leak the owner or other recipients.
	// The embed user is identified by the subject of the embed's runtime JWT, which is stored in the "admin_embed_owner_id" annotation.
	// Rill user IDs are UUIDs and embed user IDs start with "ext_", so they can't collide.
	if spec.Annotations["admin_embed_owner_id"] != "" {
		explicitAllow = claims.Admin() || (claims.UserID != "" && claims.UserID == spec.Annotations["admin_embed_owner_id"])
	} else {
		// Allow if the owner is accessing the report
		if spec.Annotations["admin_owner_user_id"] != "" && userID == spec.Annotations["admin_owner_user_id"] {
			explicitAllow = true
		}

		// Allow if the user is an email recipient
		for _, notifier := range spec.Notifiers {
			switch notifier.Connector {
			case "email":
				recipients := pbutil.ToSliceString(notifier.Properties.AsMap()["recipients"])
				for _, recipient := range recipients {
					if recipient == email {
						explicitAllow = true
					}
				}
			case "slack":
				props, err := slack.DecodeProps(notifier.Properties.AsMap())
				if err != nil {
					p.logger.Error("failed to decode slack notifier properties", zap.Error(err))
					continue
				}
				for _, user := range props.Users {
					if user == email {
						explicitAllow = true
					}
				}
			}
		}
	}

	if !explicitAllow {
		// Don't allow (but don't deny either)
		return nil
	}
	// check if there is a security access rule with exclusive flag if yes then append to condition of the same rule
	// otherwise create a security rule with allow true for this report resource
	for _, rule := range rules {
		if accessRule, ok := rule.Rule.(*runtimev1.SecurityRule_Access); ok {
			if accessRule.Access.Exclusive {
				// append to condition resources
				accessRule.Access.ConditionResources = append(accessRule.Access.ConditionResources, reportRes)
				return nil
			}
		}
	}
	return &runtimev1.SecurityRule{
		Rule: &runtimev1.SecurityRule_Access{
			Access: &runtimev1.SecurityRuleAccess{
				Allow:              true,
				ConditionResources: []*runtimev1.ResourceName{reportRes},
			},
		},
	}
}

// isAdminManagedAnnotations returns true if the resource annotations indicate it is admin-managed
// (i.e. created by the admin server via the personal virtual file APIs).
func isAdminManagedAnnotations(annotations map[string]string) bool {
	if annotations == nil {
		return false
	}
	v, _ := strconv.ParseBool(annotations["admin_managed"])
	return v
}

// builtInCanvasSecurityRule returns a built-in security rule to apply to an admin-managed canvas.
// Returns nil if the caller is not an admin and not the owner, so the caller of resolveRules treats it as a deny.
func (p *securityEngine) builtInCanvasSecurityRule(canvasRes *runtimev1.ResourceName, spec *runtimev1.CanvasSpec, claims *SecurityClaims) *runtimev1.SecurityRule {
	// Allow if the user is an admin
	if claims.Admin() {
		return &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_Access{
				Access: &runtimev1.SecurityRuleAccess{
					Allow:              true,
					ConditionResources: []*runtimev1.ResourceName{canvasRes},
				},
			},
		}
	}

	// Allow if the calling user is the owner or if the canvas is shared
	if adminOwnerCanAccess(claims, spec.Annotations, false) {
		return &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_Access{
				Access: &runtimev1.SecurityRuleAccess{
					Allow:              true,
					ConditionResources: []*runtimev1.ResourceName{canvasRes},
				},
			},
		}
	}

	return nil
}

func adminOwnerCanAccess(claims *SecurityClaims, annotations map[string]string, skipShared bool) bool {
	var allow bool
	if embedOwnerID := annotations["admin_embed_owner_id"]; embedOwnerID != "" {
		// Canvases created from an embed are only accessible to admins and the embed user who created them.
		// The embed user is identified by the subject of the embed's runtime JWT, not by the "id" attribute,
		// since the embedder controls the attributes.
		// Sharing is not supported for embed-owned canvases, so "admin_shared" is ignored.
		allow = claims.UserID != "" && claims.UserID == embedOwnerID
	} else {
		// Extract the calling user id
		var userID string
		if len(claims.UserAttributes) != 0 {
			userID, _ = claims.UserAttributes["id"].(string)
		}
		ownedByUser := userID != "" && userID == annotations["admin_owner_user_id"]
		sharedBool := !skipShared && annotations["admin_shared"] == "true"
		allow = ownedByUser || sharedBool
	}
	return allow
}

// applySecurityRuleAccess applies an access rule to the resolved security.
func (p *securityEngine) applySecurityRuleAccess(res *ResolvedSecurity, r *runtimev1.Resource, rule *runtimev1.SecurityRuleAccess, td parser.TemplateData) error {
	// If already explicitly denied, do nothing (explicit denies take precedence over explicit allows)
	if res.access != nil && !*res.access {
		return nil
	}

	apply, err := evaluateConditions(r, rule.ConditionExpression, rule.ConditionKinds, rule.ConditionResources, td, !rule.Allow)
	if err != nil {
		return err
	}

	if apply == nil {
		// no conditions are provided
		res.access = &rule.Allow
		return nil
	}

	// Determine final access value
	allow := rule.Allow
	if rule.Exclusive {
		// Exclusive rules: apply the opposite when conditions don't match
		if !*apply {
			allow = !allow
		}
	} else if !*apply { // Non-exclusive rules: do nothing when conditions don't match
		return nil
	}

	res.access = &allow
	return nil
}

// applySecurityRuleFieldAccess applies a field access rule to the resolved security.
// fields overrides the fields the rule can apply to; it is used for MCP connectors, whose tools are listed per user.
func (p *securityEngine) applySecurityRuleFieldAccess(res *ResolvedSecurity, r *runtimev1.Resource, rule *runtimev1.SecurityRuleFieldAccess, td parser.TemplateData, fields []string) error {
	// This rule currently only applies to metrics views, explores and MCP connectors.
	// Skip it for other resource types.
	var availableFields []string
	switch r.Meta.Name.Kind {
	case ResourceKindConnector:
		// For MCP connectors, the "fields" are the server's tools, which the caller lists per user.
		availableFields = fields
	case ResourceKindMetricsView:
		mv := r.GetMetricsView().State.ValidSpec
		if mv == nil {
			return nil
		}
		availableFields = make([]string, 0, len(mv.Dimensions)+len(mv.Measures))
		for _, f := range mv.Dimensions {
			availableFields = append(availableFields, f.Name)
		}
		for _, f := range mv.Measures {
			availableFields = append(availableFields, f.Name)
		}
	case ResourceKindExplore:
		exp := r.GetExplore().State.ValidSpec
		if exp == nil {
			return nil
		}
		availableFields = make([]string, 0, len(exp.Dimensions)+len(exp.Measures))
		availableFields = append(availableFields, exp.Dimensions...)
		availableFields = append(availableFields, exp.Measures...)
	default:
		return nil
	}

	// As soon as we see a field access rule, we set fieldAccess, which entails an implicit deny for all fields not mentioned
	if res.fieldAccess == nil {
		res.fieldAccess = make(map[string]bool)
	}

	apply, err := evaluateConditions(r, rule.ConditionExpression, rule.ConditionKinds, rule.ConditionResources, td, !rule.Allow)
	if err != nil {
		return err
	}
	if apply != nil && !*apply {
		// Conditions are present but not satisfied.
		return nil
	}

	// Helper to apply an allow/deny while respecting "deny takes precedence".
	set := func(f string, allow bool) {
		if v, ok := res.fieldAccess[f]; ok && !v {
			// Already denied by an earlier rule; keep it denied.
			return
		}
		res.fieldAccess[f] = allow
	}

	switch {
	case rule.AllFields:
		for _, f := range availableFields {
			set(f, rule.Allow)
		}
	case rule.Exclusive:
		seen := make(map[string]struct{}, len(rule.Fields))
		// set specified fields to the rule's allow value
		for _, f := range rule.Fields {
			set(f, rule.Allow)
			seen[f] = struct{}{}
		}
		// now set all other available fields to the opposite value, if they were denied earlier, keep them denied
		for _, f := range availableFields {
			if _, ok := seen[f]; ok {
				continue
			}
			// field not mentioned in the rule, set to opposite of rule.Allow
			set(f, !rule.Allow)
		}
	default:
		for _, f := range rule.Fields {
			set(f, rule.Allow)
		}
	}

	return nil
}

// applySecurityRuleRowFilter applies a row filter rule to the resolved security.
func (p *securityEngine) applySecurityRuleRowFilter(res *ResolvedSecurity, r *runtimev1.Resource, rule *runtimev1.SecurityRuleRowFilter, td parser.TemplateData) error {
	// Determine if the rule should be applied
	apply, err := evaluateConditions(r, rule.ConditionExpression, rule.ConditionKinds, rule.ConditionResources, td, true)
	if err != nil {
		return err
	}
	if apply != nil && !*apply {
		// there are conditions but not applicable
		return nil
	}

	// Handle raw SQL row filters.
	// They are resolved when a query runs, since the as_sql_* functions escape values for the dialect of the database that runs it.
	if rule.Sql != "" {
		res.rowFilters = append(res.rowFilters, rule.Sql)
		res.rowFilterData = td
	}

	// Handle query expression filters
	if rule.Expression != nil {
		if res.queryFilter == nil {
			res.queryFilter = rule.Expression
		} else {
			res.queryFilter = expressionpb.AndAll(res.queryFilter, rule.Expression)
		}
	}

	return nil
}

// expandTransitiveAccessRules expands any transitive access rules in the provided list of rules.
// This involves looking up the referenced resource, determining its dependencies, and adding the necessary access rules for those dependencies.
// For example, a transitive access rule on a report will add access rules for the underlying metrics view, explore, and any fields or rows that are accessible in the report.
func (p *securityEngine) expandTransitiveAccessRules(ctx context.Context, instanceID string, claims *SecurityClaims) ([]*runtimev1.SecurityRule, error) {
	hasTransitive := false
	transitiveCount := 0
	var rules []*runtimev1.SecurityRule
	for _, rule := range claims.AdditionalRules {
		if rule.GetTransitiveAccess() == nil {
			rules = append(rules, rule)
			continue
		}
		hasTransitive = true
		// If the rule is a transitive access rule, we need to resolve it
		resName := rule.GetTransitiveAccess().GetResource()
		if resName == nil {
			return nil, fmt.Errorf("transitive access rule has no resource")
		}
		ctr, err := p.rt.Controller(ctx, instanceID)
		if err != nil {
			return nil, fmt.Errorf("failed to get controller: %w", err)
		}
		res, err := ctr.Get(ctx, resName, false)
		if err != nil {
			if errors.Is(err, drivers.ErrResourceNotFound) {
				// resource not found, skip transitive access
				continue
			}
			return nil, fmt.Errorf("failed to get resource %q of kind %q: %w", resName.Name, resName.Kind, err)
		}
		resolvedRules, err := ctr.reconciler(res.Meta.Name.Kind).ResolveTransitiveAccess(ctx, claims, res)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve transitive access rule: %w", err)
		}
		transitiveCount++
		rules = append(rules, resolvedRules...)
	}

	if hasTransitive && transitiveCount == 0 {
		// add access: false rule as no transitive access could be resolved
		rules = append(rules, &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_Access{
				Access: &runtimev1.SecurityRuleAccess{
					Allow: false,
				},
			},
		})
	}
	// gather all conditions kinds and resources mentioned in the rules so that we can add a single security rule access policy for them at the end.
	// making sure only a single rule with the exclusive flag is added, otherwise we may get false rejections depending on which rule with the exclusive flag is evaluated first
	var mergedRules []*runtimev1.SecurityRule
	var conditionKinds []string
	var conditionResources []*runtimev1.ResourceName
	var conditionExpression string
	// merge all access rules with an exclusive flag set in single rule
	for _, rule := range rules {
		if access := rule.GetAccess(); access != nil && access.Exclusive {
			if access.ConditionExpression != "" {
				if conditionExpression != "" {
					conditionExpression = fmt.Sprintf("(%s) OR (%s)", conditionExpression, access.ConditionExpression)
				} else {
					conditionExpression = access.ConditionExpression
				}
			}
			conditionKinds = append(conditionKinds, access.ConditionKinds...)
			conditionResources = append(conditionResources, access.ConditionResources...)
		} else {
			mergedRules = append(mergedRules, rule)
		}
	}
	rules = mergedRules

	// add a security rule access policy for the resources mentioned in the conditions with exclusive flag set so that access is denied to everything else.
	if len(conditionKinds) > 0 || len(conditionResources) > 0 {
		rules = append(rules, &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_Access{
				Access: &runtimev1.SecurityRuleAccess{
					ConditionExpression: conditionExpression,
					ConditionKinds:      conditionKinds,
					ConditionResources:  conditionResources,
					Allow:               true,
					Exclusive:           true,
				},
			},
		})
	}

	return rules, nil
}

// UncheckedTemplateArgsAnnotation is an admin-managed project annotation that turns off the checks of the request args and user attributes
// that the project's SQL templates and security policies print as is (see parser.TemplateData.UncheckedArgs), which lets them inject SQL.
// It is for projects that need time to move their templates to the as_sql_* functions. Set it with "rill sudo annotations set".
const UncheckedTemplateArgsAnnotation = "unsafe_unchecked_template_args"

// UncheckedTemplateArgs returns whether the instance has UncheckedTemplateArgsAnnotation.
func UncheckedTemplateArgs(inst *drivers.Instance) bool {
	v, _ := strconv.ParseBool(inst.Annotations[UncheckedTemplateArgsAnnotation])
	return v
}

// securityTemplateData returns the template data for evaluating security policies and `if` conditions for the claims.
// The resource is exposed as Self; it may be nil.
func securityTemplateData(environment string, vars map[string]string, claims *SecurityClaims, r *runtimev1.Resource) parser.TemplateData {
	attrs := claims.UserAttributes
	if attrs == nil {
		attrs = make(map[string]any)
	}
	td := parser.TemplateData{
		Environment: environment,
		User:        attrs,
		Variables:   vars,
		// The conditions are expressions for EvaluateBoolExpression.
		// Row filters are resolved for the dialect of the query instead (see ResolvedSecurity.RowFilter).
		Dialect: parser.ExpressionDialect,
		Resolve: func(ref parser.ResourceName) (string, error) {
			return ref.Name, nil
		},
	}
	if r != nil {
		td.Self = parser.TemplateResource{Meta: r.Meta}
	}
	return td
}

// computeCacheKey computes a cache key for a resolved security policy.
func computeCacheKey(instanceID, environment string, claims *SecurityClaims, r *runtimev1.Resource, salt string) (string, error) {
	hash := md5.New()
	_, err := hash.Write([]byte(instanceID))
	if err != nil {
		return "", err
	}
	_, err = hash.Write([]byte(salt))
	if err != nil {
		return "", err
	}
	_, err = hash.Write([]byte(environment))
	if err != nil {
		return "", err
	}
	_, err = hash.Write([]byte(r.Meta.Name.Name))
	if err != nil {
		return "", err
	}
	_, err = hash.Write([]byte(r.Meta.StateUpdatedOn.AsTime().String()))
	if err != nil {
		return "", err
	}
	// Some resources (APIs, connectors) read security rules from the spec without updating state, so the spec time must be part of the key.
	_, err = hash.Write([]byte(r.Meta.SpecUpdatedOn.AsTime().String()))
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	_, err = hash.Write(claimsJSON)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// evaluateConditions returns whether a rule's conditions match, or nil if it has no conditions.
// nullMatches is the result of a condition expression that evaluates to NULL, as it does when it compares a user attribute that the user doesn't have.
// Callers pass the outcome that restricts access: a NULL condition matches for a rule that denies or filters, and not for a rule that allows.
func evaluateConditions(r *runtimev1.Resource, expression string, kinds []string, resources []*runtimev1.ResourceName, td parser.TemplateData, nullMatches bool) (*bool, error) {
	// Evaluate resource-based conditions
	var resourceMatches *bool
	if len(kinds) > 0 || len(resources) > 0 {
		matches := slices.Contains(kinds, r.Meta.Name.Kind) ||
			slices.ContainsFunc(resources, func(res *runtimev1.ResourceName) bool {
				return res.Kind == r.Meta.Name.Kind && strings.EqualFold(res.Name, r.Meta.Name.Name)
			})
		resourceMatches = &matches
	}

	// Evaluate expression-based conditions
	var expressionMatches *bool
	if expression != "" {
		expr, err := parser.ResolveTemplate(expression, td, false)
		if err != nil {
			return nil, err
		}
		expressionMatches, err = parser.EvaluateNullBoolExpression(expr)
		if err != nil {
			return nil, err
		}
		if expressionMatches == nil {
			expressionMatches = &nullMatches
		}
	}

	if resourceMatches == nil && expressionMatches == nil {
		// No conditions to evaluate
		return nil, nil
	}

	// Combine conditions (both must be true if both are present)
	conditionsMatch := true
	if resourceMatches != nil {
		conditionsMatch = *resourceMatches
	}
	if expressionMatches != nil {
		conditionsMatch = conditionsMatch && *expressionMatches
	}

	return &conditionsMatch, nil
}
