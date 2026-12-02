package parser

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers/slack"
	"github.com/rilldata/rill/runtime/drivers/webhook"
	"github.com/rilldata/rill/runtime/pkg/duration"
	"github.com/rilldata/rill/runtime/pkg/pbutil"
	"google.golang.org/protobuf/types/known/structpb"
)

// ReportYAML is the raw structure of a Report resource defined in YAML (does not include common fields)
type ReportYAML struct {
	commonYAML  `yaml:",inline"` // Not accessed here, only setting it so we can use KnownFields for YAML parsing
	DisplayName string           `yaml:"display_name"`
	Title       string           `yaml:"title"` // Deprecated: use display_name
	Refresh     *ScheduleYAML    `yaml:"refresh"`
	Watermark   string           `yaml:"watermark"` // options: "trigger_time", "inherit"
	Intervals   struct {
		Duration      string `yaml:"duration"`
		Limit         uint   `yaml:"limit"`
		CheckUnclosed bool   `yaml:"check_unclosed"`
	} `yaml:"intervals"`
	Timeout string    `yaml:"timeout"`
	Data    *DataYAML `yaml:"data"` // Generic data resolver (preferred for new reports)
	Query   struct {  // Legacy query-based report
		Name     string         `yaml:"name"`
		Args     map[string]any `yaml:"args"`
		ArgsJSON string         `yaml:"args_json"`
	} `yaml:"query"`
	Export struct {
		Format           string         `yaml:"format"`
		IncludeHeader    bool           `yaml:"include_header"`
		Limit            uint           `yaml:"limit"`
		Attach           bool           `yaml:"attach"`
		OutputConnector  string         `yaml:"output_connector"`
		OutputProperties map[string]any `yaml:"output_properties"`
	} `yaml:"export"`
	Email struct {
		Recipients []string `yaml:"recipients"`
	} `yaml:"email"`
	Notify struct {
		Email struct {
			Recipients []string `yaml:"recipients"`
		} `yaml:"email"`
		Slack struct {
			Users    []string `yaml:"users"`
			Channels []string `yaml:"channels"`
			Webhooks []string `yaml:"webhooks"`
		} `yaml:"slack"`
		Webhook struct {
			URLs      []string `yaml:"urls"`
			Connector string   `yaml:"connector"`
		} `yaml:"webhook"`
	} `yaml:"notify"`
	Annotations map[string]string `yaml:"annotations"`
}

// parseReport parses a report definition and adds the resulting resource to p.Resources.
func (p *Parser) parseReport(node *Node) error {
	// Parse YAML
	tmp := &ReportYAML{}
	err := p.decodeNodeYAML(node, true, tmp)
	if err != nil {
		return err
	}

	// Validate SQL or connector isn't set
	if node.SQL != "" {
		return fmt.Errorf("reports cannot have SQL")
	}
	if !node.ConnectorInferred && node.Connector != "" {
		return fmt.Errorf("reports cannot have a connector")
	}

	// Display name backwards compatibility
	if tmp.Title != "" && tmp.DisplayName == "" {
		tmp.DisplayName = tmp.Title
	}

	// Parse refresh schedule
	schedule, err := p.parseScheduleYAML(tmp.Refresh, false)
	if err != nil {
		return err
	}

	// Parse watermark
	watermarkInherit := false
	if tmp.Watermark != "" {
		switch strings.ToLower(tmp.Watermark) {
		case "inherit":
			watermarkInherit = true
		case "trigger_time":
			// Do nothing
		default:
			return fmt.Errorf(`invalid value %q for property "watermark"`, tmp.Watermark)
		}
	}

	// Validate the interval duration as a standard ISO8601 duration (without Rill extensions) with only one component
	if tmp.Intervals.Duration != "" {
		err := duration.ValidateISO8601(tmp.Intervals.Duration, true, true)
		if err != nil {
			return fmt.Errorf(`invalid value %q for property "intervals.duration"`, tmp.Intervals.Duration)
		}
	}

	// Parse timeout
	var timeout time.Duration
	if tmp.Timeout != "" {
		timeout, err = parseDuration(tmp.Timeout)
		if err != nil {
			return err
		}
	}

	// Determine if using new data resolver or legacy query.
	// If neither is set, the resolver stays empty, which is only allowed for dashboard-render reports (export format "pdf").
	var resolver string
	var resolverProps *structpb.Struct

	if tmp.Data != nil {
		var refs []ResourceName
		resolver, resolverProps, refs, err = p.parseDataYAML(node.Paths, tmp.Data, node.Connector)
		if err != nil {
			return fmt.Errorf(`failed to parse "data": %w`, err)
		}
		node.Refs = append(node.Refs, refs...)

		// Reports are created by users as well as declared in the project, so their templates can't reference project variables, which commonly hold secrets.
		if TemplateReferencesVariables(resolverProps.AsMap()) {
			return errors.New(`templates in report properties can't access project variables (".env") or the full template data ("." or "$")`)
		}
	} else if tmp.Query.Name != "" {
		// Query args
		if tmp.Query.ArgsJSON != "" {
			// Validate JSON
			if !json.Valid([]byte(tmp.Query.ArgsJSON)) {
				return errors.New(`failed to parse "query.args_json" as JSON`)
			}
		} else {
			// Fall back to query.args if query.args_json is not set
			data, err := json.Marshal(tmp.Query.Args)
			if err != nil {
				return fmt.Errorf(`failed to serialize "query.args" to JSON: %w`, err)
			}
			tmp.Query.ArgsJSON = string(data)
		}
		if tmp.Query.ArgsJSON == "" {
			return errors.New(`missing query args (must set either "query.args" or "query.args_json")`)
		}

		resolver = "legacy_metrics"
		props := map[string]any{
			"query_name":      tmp.Query.Name,
			"query_args_json": tmp.Query.ArgsJSON,
		}
		resolverProps, err = structpb.NewStruct(props)
		if err != nil {
			return fmt.Errorf("encountered invalid property type: %w", err)
		}
	}

	// Parse export format
	exportFormat, err := ParseExportFormat(tmp.Export.Format)
	if err != nil {
		return err
	}
	if exportFormat == runtimev1.ExportFormat_EXPORT_FORMAT_UNSPECIFIED && (resolver == "legacy_metrics" || resolver == "sql" || resolver == "metrics") {
		return fmt.Errorf(`missing required property "export.format"`)
	}

	// Reports with export format "pdf" are rendered from a dashboard in the browser instead of executing a query;
	// they must reference a canvas and must not have a query or data resolver.
	if exportFormat == runtimev1.ExportFormat_EXPORT_FORMAT_PDF {
		if resolver != "" {
			return fmt.Errorf(`export format "pdf" does not support "data" or "query" properties`)
		}
		if tmp.Annotations["canvas"] == "" {
			return fmt.Errorf(`export format "pdf" requires the "canvas" annotation`)
		}
	} else if resolver == "" {
		return fmt.Errorf(`missing required property "data" or "query.name"`)
	}

	// Attaching the export to emails is only supported for reports run as the creator, since every recipient then gets the same data.
	// Query-based reports always have a data export format (CSV, XLSX or Parquet).
	if tmp.Export.Attach {
		if resolver != "legacy_metrics" {
			return errors.New(`"export.attach" requires the "query" property`)
		}
		if mode := tmp.Annotations["web_open_mode"]; mode != "" && mode != "creator" {
			return fmt.Errorf(`"export.attach" is not supported for web_open_mode %q (must be "creator")`, mode)
		}
	}

	if len(tmp.Email.Recipients) > 0 && len(tmp.Notify.Email.Recipients) > 0 {
		return errors.New(`cannot set both "email.recipients" and "notify.email.recipients"`)
	}

	isLegacySyntax := len(tmp.Email.Recipients) > 0

	// Validate recipients
	if isLegacySyntax {
		// Backward compatibility
		for _, email := range tmp.Email.Recipients {
			_, err := mail.ParseAddress(email)
			if err != nil {
				return fmt.Errorf("invalid recipient email address %q", email)
			}
		}
	} else {
		if len(tmp.Notify.Email.Recipients) == 0 && len(tmp.Notify.Slack.Channels) == 0 &&
			len(tmp.Notify.Slack.Users) == 0 && len(tmp.Notify.Slack.Webhooks) == 0 &&
			len(tmp.Notify.Webhook.URLs) == 0 {
			return fmt.Errorf(`missing notification recipients`)
		}
		for _, email := range tmp.Notify.Email.Recipients {
			_, err := mail.ParseAddress(email)
			if err != nil {
				return fmt.Errorf("invalid recipient email address %q", email)
			}
		}
		for _, email := range tmp.Notify.Slack.Users {
			_, err := mail.ParseAddress(email)
			if err != nil {
				return fmt.Errorf("invalid recipient email address %q", email)
			}
		}
		if err := validateWebhookURLs(tmp.Notify.Webhook.URLs); err != nil {
			return err
		}
	}

	// Track report
	r, err := p.insertResource(ResourceKindReport, node.Name, node.Paths, node.Tags, node.Metadata, node.Refs...)
	if err != nil {
		return err
	}
	// NOTE: After calling insertResource, an error must not be returned. Any validation should be done before calling it.

	r.ReportSpec.DisplayName = tmp.DisplayName
	if r.ReportSpec.DisplayName == "" {
		r.ReportSpec.DisplayName = ToDisplayName(node.Name)
	}
	if schedule != nil {
		r.ReportSpec.RefreshSchedule = schedule
	}
	r.ReportSpec.WatermarkInherit = watermarkInherit
	r.ReportSpec.IntervalsIsoDuration = tmp.Intervals.Duration
	r.ReportSpec.IntervalsLimit = int32(tmp.Intervals.Limit)
	r.ReportSpec.IntervalsCheckUnclosed = tmp.Intervals.CheckUnclosed
	if timeout != 0 {
		r.ReportSpec.TimeoutSeconds = uint32(timeout.Seconds())
	}

	r.ReportSpec.Resolver = resolver
	r.ReportSpec.ResolverProperties = resolverProps
	r.ReportSpec.ExportLimit = uint64(tmp.Export.Limit)
	r.ReportSpec.ExportFormat = exportFormat
	r.ReportSpec.ExportIncludeHeader = tmp.Export.IncludeHeader
	r.ReportSpec.ExportAttach = tmp.Export.Attach

	if isLegacySyntax {
		// Backwards compatibility
		// Email settings
		notifier, err := structpb.NewStruct(map[string]any{
			"recipients": pbutil.ToSliceAny(tmp.Email.Recipients),
		})
		if err != nil {
			return fmt.Errorf("encountered invalid property type: %w", err)
		}
		r.ReportSpec.Notifiers = []*runtimev1.Notifier{
			{
				Connector:  "email",
				Properties: notifier,
			},
		}
	} else {
		// Email settings
		if len(tmp.Notify.Email.Recipients) > 0 {
			props, err := structpb.NewStruct(map[string]any{
				"recipients": pbutil.ToSliceAny(tmp.Notify.Email.Recipients),
			})
			if err != nil {
				return fmt.Errorf("encountered invalid property type: %w", err)
			}
			r.ReportSpec.Notifiers = append(r.ReportSpec.Notifiers, &runtimev1.Notifier{
				Connector:  "email",
				Properties: props,
			})
		}
		// Slack settings
		if len(tmp.Notify.Slack.Channels) > 0 || len(tmp.Notify.Slack.Users) > 0 || len(tmp.Notify.Slack.Webhooks) > 0 {
			props, err := structpb.NewStruct(slack.EncodeProps(tmp.Notify.Slack.Users, tmp.Notify.Slack.Channels, tmp.Notify.Slack.Webhooks))
			if err != nil {
				return err
			}
			r.ReportSpec.Notifiers = append(r.ReportSpec.Notifiers, &runtimev1.Notifier{
				Connector:  "slack",
				Properties: props,
			})
		}
		// Webhook settings
		if len(tmp.Notify.Webhook.URLs) > 0 {
			props, err := structpb.NewStruct(webhook.EncodeProps(tmp.Notify.Webhook.URLs))
			if err != nil {
				return err
			}
			connector := tmp.Notify.Webhook.Connector
			if connector == "" {
				connector = "webhook"
			}
			r.ReportSpec.Notifiers = append(r.ReportSpec.Notifiers, &runtimev1.Notifier{
				Connector:  connector,
				Properties: props,
			})
		}
	}

	r.ReportSpec.Annotations = tmp.Annotations

	return nil
}

// ParseExportFormat parses an export format as written in YAML, such as "csv" or "xlsx".
func ParseExportFormat(s string) (runtimev1.ExportFormat, error) {
	switch strings.ToLower(s) {
	case "":
		return runtimev1.ExportFormat_EXPORT_FORMAT_UNSPECIFIED, nil
	case "csv":
		return runtimev1.ExportFormat_EXPORT_FORMAT_CSV, nil
	case "xlsx":
		return runtimev1.ExportFormat_EXPORT_FORMAT_XLSX, nil
	case "parquet":
		return runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET, nil
	case "pdf":
		return runtimev1.ExportFormat_EXPORT_FORMAT_PDF, nil
	default:
		if val, ok := runtimev1.ExportFormat_value[s]; ok {
			return runtimev1.ExportFormat(val), nil
		}
		return runtimev1.ExportFormat_EXPORT_FORMAT_UNSPECIFIED, fmt.Errorf("invalid export format %q", s)
	}
}
