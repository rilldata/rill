package logutil

import (
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/logbuffer"
	"github.com/rilldata/rill/runtime/pkg/sqlstring"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// BufferedZapCore is a zapcore.Core that writes logs to a logbuffer.Buffer, which serves an instance's logs over the API.
// Since the logs are shown to users, it masks credentials such as passwords in DSNs and SQL as a safeguard,
// in case they were not removed where the log was written.
type BufferedZapCore struct {
	fields []zapcore.Field
	logs   *logbuffer.Buffer
	enc    zapcore.Encoder
}

func NewBufferedZapCore(logs *logbuffer.Buffer) *BufferedZapCore {
	encCfg := zap.NewDevelopmentEncoderConfig()
	encCfg.NameKey = zapcore.OmitKey
	encCfg.LevelKey = zapcore.OmitKey
	encCfg.TimeKey = zapcore.OmitKey
	encCfg.MessageKey = zapcore.OmitKey
	encCfg.SkipLineEnding = true
	fieldsOnlyEncoder := zapcore.NewJSONEncoder(encCfg)

	return &BufferedZapCore{
		logs: logs,
		enc:  fieldsOnlyEncoder,
	}
}

func (d *BufferedZapCore) Enabled(level zapcore.Level) bool {
	return true
}

func (d *BufferedZapCore) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	fields = append(fields, d.fields...)
	// encode fields using zapcore.Encoder, send empty entry as we want to store the message separately
	fieldsBuf, err := d.enc.EncodeEntry(zapcore.Entry{}, fields)
	if err != nil {
		return err
	}
	defer fieldsBuf.Free()
	// Masking the encoded fields covers every field type, and runs once per entry.
	payload := redactSecrets(fieldsBuf.String(), true)

	return d.logs.AddEntry(zapLevelToPBLevel(entry.Level), entry.Time, redactSecrets(entry.Message, false), payload)
}

func (d *BufferedZapCore) With(fields []zapcore.Field) zapcore.Core {
	clone := *d
	clone.fields = make([]zapcore.Field, len(d.fields)+len(fields))
	copy(clone.fields, d.fields)
	copy(clone.fields[len(d.fields):], fields)
	return &clone
}

func (d *BufferedZapCore) Check(entry zapcore.Entry, checkedEntry *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	checkedEntry = checkedEntry.AddCore(entry, d)
	return checkedEntry
}

func (d *BufferedZapCore) Sync() error {
	return nil
}

func zapLevelToPBLevel(level zapcore.Level) runtimev1.LogLevel {
	switch level {
	case zapcore.DebugLevel:
		return runtimev1.LogLevel_LOG_LEVEL_DEBUG
	case zapcore.InfoLevel:
		return runtimev1.LogLevel_LOG_LEVEL_INFO
	case zapcore.WarnLevel:
		return runtimev1.LogLevel_LOG_LEVEL_WARN
	case zapcore.ErrorLevel:
		return runtimev1.LogLevel_LOG_LEVEL_ERROR
	case zapcore.DPanicLevel, zapcore.PanicLevel, zapcore.FatalLevel:
		return runtimev1.LogLevel_LOG_LEVEL_FATAL
	default:
		return runtimev1.LogLevel_LOG_LEVEL_UNSPECIFIED
	}
}

// redactSecrets masks credentials in log text:
//   - the password in a URL, as in clickhouse://user:***@host, even if it has an unescaped slash;
//   - the value of a parameter whose name sqlstring.IsCredentialName, as in password=*** or password = *** in a DSN, X-Amz-Signature=*** in a URL or AccountKey=*** in a connection string;
//   - a SQL string literal after such a name, as in PASSWORD '***' or aws_secret_key = '***';
//   - in JSON text, the string value of such a key, as in "password":"***".
//
// Set inJSON if s is JSON text, such as an entry's encoded fields.
// Masking then stops at the end of a JSON string, so that the text stays valid JSON.
// It is a linear scan without regular expressions, since it runs for every log entry.
func redactSecrets(s string, inJSON bool) string {
	m := &masker{s: s}

	// Passwords in URLs
	for i := 0; ; {
		j := strings.Index(s[i:], "://")
		if j < 0 {
			break
		}
		start := i + j + 3
		// The userinfo ends at the last @ before the query, the fragment, the end of the URL or another URL,
		// rather than at the first slash, since a password can contain an unescaped slash, as in postgres://user:pa/ss@host.
		end, at := start, -1
		for ; end < len(s) && !isURLEnd(s, end, inJSON); end++ {
			if s[end] == '@' {
				at = end
			}
		}
		if at > start {
			userinfo := s[start:at]
			if colon := strings.IndexByte(userinfo, ':'); colon >= 0 && colon+1 < len(userinfo) && strings.IndexByte(userinfo[:colon], '/') < 0 {
				m.mask(start+colon+1, at, "***")
			}
		}
		i = end
	}
	s = m.String()

	// Values after credential names
	m = &masker{s: s}
	for start, end := nextWord(s, 0); start < len(s); start, end = nextWord(s, end) {
		if !sqlstring.IsCredentialName(s[start:end]) {
			continue
		}
		switch i := end; {
		case inJSON && start > 0 && s[start-1] == '"' && strings.HasPrefix(s[i:], `":"`):
			valueEnd := jsonStringEnd(s, i+3)
			m.mask(i+3, valueEnd, "***")
			end = valueEnd
		default:
			// Spaces are allowed around =, as in password = x, which libpq accepts.
			j := skipSpace(s, i, inJSON)
			equals := j < len(s) && s[j] == '='
			if equals {
				j = skipSpace(s, j+1, inJSON)
			}
			switch {
			case j < len(s) && s[j] == '\'':
				literalEnd := sqlLiteralEnd(s, j, inJSON)
				m.mask(j, literalEnd, "'***'")
				end = literalEnd
			case equals && j < len(s) && !isValueDelimiter(s[j], inJSON):
				valueEnd := j
				for valueEnd < len(s) && !isValueDelimiter(s[valueEnd], inJSON) {
					valueEnd++
				}
				m.mask(j, valueEnd, "***")
				end = valueEnd
			}
		}
	}
	return m.String()
}

// masker builds a copy of s with ranges replaced; the ranges must be passed in increasing order.
type masker struct {
	s      string
	res    strings.Builder
	copied int // s[:copied] has been written to res
	masked bool
}

func (m *masker) mask(start, end int, replacement string) {
	m.res.WriteString(m.s[m.copied:start])
	m.res.WriteString(replacement)
	m.copied = end
	m.masked = true
}

func (m *masker) String() string {
	if !m.masked {
		return m.s
	}
	m.res.WriteString(m.s[m.copied:])
	return m.res.String()
}

// sqlLiteralEnd returns the index after the SQL string literal that starts at s[start].
// A backslash always escapes the next character, which can only mask more in dialects that do not process backslash escapes.
// In JSON text, the literal also ends where the JSON string does, so the index of the closing JSON quote is returned for a literal that is not terminated before it.
func sqlLiteralEnd(s string, start int, inJSON bool) int {
	for i := start + 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
			// In JSON text, an escaped backslash is the SQL backslash, which escapes the next character, itself possibly a JSON escape.
			if inJSON && i+1 < len(s) && s[i] == '\\' {
				i++
				switch s[i] {
				case '"':
					// It cannot escape the quote that ends the JSON string.
					return i
				case '\\':
					i++
				}
			}
		case '"':
			if inJSON {
				return i
			}
		case '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

// jsonStringEnd returns the index of the quote that ends the JSON string whose contents start at s[start], or len(s).
func jsonStringEnd(s string, start int) int {
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(s)
}

// skipSpace returns the index of the first byte in s at or after from that is not whitespace, including JSON escapes of whitespace in JSON text.
func skipSpace(s string, from int, inJSON bool) int {
	i := from
	for i < len(s) {
		switch {
		case s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r':
			i++
		case inJSON && s[i] == '\\' && i+1 < len(s) && (s[i+1] == 'n' || s[i+1] == 't' || s[i+1] == 'r'):
			i += 2
		default:
			return i
		}
	}
	return i
}

// isURLEnd returns true if s[i] ends the part of a URL that can hold a password. In JSON text, an escape sequence ends it too.
func isURLEnd(s string, i int, inJSON bool) bool {
	switch s[i] {
	case '?', '#', ' ', '\t', '\n', '\r', '\'', '"':
		return true
	case '\\':
		return inJSON
	case ':':
		return strings.HasPrefix(s[i:], "://")
	}
	return false
}

// isValueDelimiter returns true for the bytes that end a parameter value. In JSON text, an escape sequence ends it too.
func isValueDelimiter(c byte, inJSON bool) bool {
	switch c {
	case '&', ';', ',', ' ', '\t', '\n', '\r', '\'', '"':
		return true
	case '\\':
		return inJSON
	}
	return false
}

// nextWord returns the bounds of the first word of letters, digits and underscores in s at or after from; start is len(s) if there is none.
func nextWord(s string, from int) (start, end int) {
	start = from
	for start < len(s) && !isWordByte(s[start]) {
		start++
	}
	end = start
	for end < len(s) && isWordByte(s[end]) {
		end++
	}
	return start, end
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
