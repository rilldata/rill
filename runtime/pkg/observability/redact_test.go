package observability

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRedactingExporter(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := trace.NewTracerProvider(trace.WithSyncer(redactingExporter{exp}))

	_, span := tp.Tracer("test").Start(context.Background(), "query")
	span.SetAttributes(
		attribute.String("sql", `SELECT * FROM postgres_scan('host=pg.example.com password=sql-password', 'public', 't')`),
		attribute.String("args.api_key", "key-attribute"),
		attribute.StringSlice("dsns", []string{"clickhouse://default:slice-password@ch.example.com:9440", "visible"}),
		attribute.String("args", `{"path":"x","password":"json-password"}`),
		attribute.Int("rows", 1),
	)
	err := errors.New("dial postgres://user:error-password@pg.example.com:5432/db: timeout")
	span.RecordError(err)
	span.SetStatus(otelcodes.Error, err.Error())
	span.End()

	spans := exp.GetSpans()
	require.Len(t, spans, 1)
	attrs := map[attribute.Key]attribute.Value{}
	for _, a := range spans[0].Attributes {
		attrs[a.Key] = a.Value
	}
	require.Equal(t, `SELECT * FROM postgres_scan('host=pg.example.com password=***', 'public', 't')`, attrs["sql"].AsString())
	require.Equal(t, "***", attrs["args.api_key"].AsString())
	require.Equal(t, []string{"clickhouse://default:***@ch.example.com:9440", "visible"}, attrs["dsns"].AsStringSlice())
	require.Equal(t, `{"path":"x","password":"***"}`, attrs["args"].AsString())
	require.Equal(t, int64(1), attrs["rows"].AsInt64())

	require.Len(t, spans[0].Events, 1)
	for _, a := range spans[0].Events[0].Attributes {
		require.NotContains(t, a.Value.Emit(), "error-password")
	}
	require.Equal(t, "dial postgres://user:***@pg.example.com:5432/db: timeout", spans[0].Status.Description)
}

func TestRedactError(t *testing.T) {
	require.NoError(t, redactError(nil))

	err := status.Error(codes.InvalidArgument, "nothing to mask")
	require.Same(t, err, redactError(err))

	err = redactError(status.Error(codes.InvalidArgument, `failed to parse DSN: parse "clickhouse://default:status-password@ch.example.com": invalid port`))
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.Equal(t, `failed to parse DSN: parse "clickhouse://default:***@ch.example.com": invalid port`, status.Convert(err).Message())

	err = redactError(fmt.Errorf("query postgres://user:plain-password@pg.example.com: %w", context.DeadlineExceeded))
	require.Equal(t, codes.DeadlineExceeded, status.Code(err))
	require.Equal(t, "query postgres://user:***@pg.example.com: context deadline exceeded", status.Convert(err).Message())
}
