package observability

import (
	"context"

	"github.com/rilldata/rill/runtime/pkg/logutil"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/trace"
)

// redactingExporter masks credentials in spans before they are exported,
// as a safeguard in case a credential was not removed where the span was recorded.
type redactingExporter struct {
	trace.SpanExporter
}

func (e redactingExporter) ExportSpans(ctx context.Context, spans []trace.ReadOnlySpan) error {
	res := make([]trace.ReadOnlySpan, len(spans))
	for i, s := range spans {
		res[i] = redactedSpan{ReadOnlySpan: s}
	}
	return e.SpanExporter.ExportSpans(ctx, res)
}

// redactedSpan masks credentials in the attributes, events and status of a span.
type redactedSpan struct {
	trace.ReadOnlySpan
}

func (s redactedSpan) Attributes() []attribute.KeyValue {
	return logutil.RedactAttributes(s.ReadOnlySpan.Attributes())
}

func (s redactedSpan) Events() []trace.Event {
	events := s.ReadOnlySpan.Events()
	res := make([]trace.Event, len(events))
	for i, e := range events {
		e.Attributes = logutil.RedactAttributes(e.Attributes)
		res[i] = e
	}
	return res
}

func (s redactedSpan) Status() trace.Status {
	st := s.ReadOnlySpan.Status()
	st.Description = logutil.RedactSecrets(st.Description)
	return st
}
