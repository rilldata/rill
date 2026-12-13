package logutil

import (
	"go.uber.org/zap"
	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"
)

// Encodings for zap.Config that mask credentials in every log entry, as NewRedactingEncoder does.
const (
	RedactedJSONEncoding    = "redacted-json"
	RedactedConsoleEncoding = "redacted-console"
)

func init() {
	// RegisterEncoder only fails for a name that is already registered.
	_ = zap.RegisterEncoder(RedactedJSONEncoding, func(cfg zapcore.EncoderConfig) (zapcore.Encoder, error) {
		return NewRedactingEncoder(zapcore.NewJSONEncoder(cfg)), nil
	})
	_ = zap.RegisterEncoder(RedactedConsoleEncoding, func(cfg zapcore.EncoderConfig) (zapcore.Encoder, error) {
		return NewRedactingEncoder(zapcore.NewConsoleEncoder(cfg)), nil
	})
}

// NewRedactingEncoder wraps a JSON or console encoder to mask credentials in the entries it encodes, as BufferedZapCore does.
// Service and CLI logs use it as a safeguard, in case a credential was not removed where the log was written.
func NewRedactingEncoder(enc zapcore.Encoder) zapcore.Encoder {
	return redactingEncoder{Encoder: enc}
}

type redactingEncoder struct {
	zapcore.Encoder
}

func (e redactingEncoder) Clone() zapcore.Encoder {
	return redactingEncoder{Encoder: e.Encoder.Clone()}
}

func (e redactingEncoder) EncodeEntry(entry zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	// The console encoding writes the message as plain text, so it is masked before encoding.
	entry.Message = redactSecrets(entry.Message, false)
	buf, err := e.Encoder.EncodeEntry(entry, fields)
	if err != nil {
		return nil, err
	}

	// Both encodings write the fields as JSON.
	s := buf.String()
	redacted := redactSecrets(s, true)
	if redacted != s {
		buf.Reset()
		buf.AppendString(redacted)
	}
	return buf, nil
}
