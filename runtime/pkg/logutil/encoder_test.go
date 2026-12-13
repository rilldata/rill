package logutil

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestRedactingEncoder(t *testing.T) {
	newLogger := func(enc zapcore.Encoder) (*zap.Logger, *bytes.Buffer) {
		var out bytes.Buffer
		return zap.New(zapcore.NewCore(NewRedactingEncoder(enc), zapcore.AddSync(&out), zapcore.DebugLevel)), &out
	}
	log := func(logger *zap.Logger) {
		logger = logger.With(zap.String("dsn", "postgres://user:with-password@pg.example.com:5432/db"))
		logger.Info("connecting with host=pg.example.com user=u password=message-password dbname=d",
			zap.Error(errors.New(`dial clickhouse://default:error-password@ch.example.com:9440: timeout`)),
			zap.Any("config", map[string]any{"host": "pg.example.com", "api_key": "map-key"}),
			zap.String("token", "bare-token"),
		)
	}
	secrets := []string{"with-password", "message-password", "error-password", "map-key", "bare-token"}

	cfg := zap.NewProductionEncoderConfig()
	logger, out := newLogger(zapcore.NewJSONEncoder(cfg))
	log(logger)
	line := out.String()
	require.True(t, json.Valid([]byte(line)), line)
	for _, s := range secrets {
		require.NotContains(t, line, s)
	}
	require.Contains(t, line, `"msg":"connecting with host=pg.example.com user=u password=*** dbname=d"`)
	require.Contains(t, line, `"dsn":"postgres://user:***@pg.example.com:5432/db"`)
	require.Contains(t, line, `"error":"dial clickhouse://default:***@ch.example.com:9440: timeout"`)
	require.Contains(t, line, `"config":{"api_key":"***","host":"pg.example.com"}`)
	require.Contains(t, line, `"token":"***"`)

	// The console encoding writes the message as plain text and adds a space after colons in the fields.
	logger, out = newLogger(zapcore.NewConsoleEncoder(zap.NewDevelopmentEncoderConfig()))
	log(logger)
	line = out.String()
	for _, s := range secrets {
		require.NotContains(t, line, s)
	}
	require.Contains(t, line, "connecting with host=pg.example.com user=u password=*** dbname=d")
	require.Contains(t, line, `"token": "***"`)
	require.True(t, strings.HasSuffix(line, "\n"))
}

func TestRedactedEncodings(t *testing.T) {
	for _, encoding := range []string{RedactedJSONEncoding, RedactedConsoleEncoding} {
		cfg := zap.NewProductionConfig()
		cfg.Encoding = encoding
		_, err := cfg.Build()
		require.NoError(t, err, encoding)
	}
}
