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

// RedactSecrets masks credentials in s, as BufferedZapCore does in log entries.
// It is for text that is emitted outside of logs, such as span attributes and telemetry events.
// Text that starts with { or [ is masked as JSON.
func RedactSecrets(s string) string {
	t := strings.TrimLeft(s, " \t\r\n")
	return redactSecrets(s, t != "" && (t[0] == '{' || t[0] == '['))
}

// redactSecrets masks credentials in log text:
//   - the password in a URL, as in clickhouse://user:***@host, even if it has an unescaped slash;
//   - the secret path of a Slack webhook URL, as in https://hooks.slack.com/services/***;
//   - the password in userinfo without a scheme, as in MySQL's user:***@tcp(host)/db or Snowflake's user:***@account/db;
//   - the value of a parameter whose name sqlstring.IsCredentialName, as in password=*** or password = *** in a DSN, X-Amz-Signature=*** or key=*** in a URL, AccountKey=*** in a connection string, PASSWORD="***" in a .env file, password: *** in YAML or map[password:***] in Go formatting;
//   - a SQL string literal after such a name, as in PASSWORD '***' or aws_secret_key = '***';
//   - the string value of such a key in JSON, as in "password":"***" or "password": "***", also in JSON that is embedded in a JSON string, as in "{\"password\":\"***\"}";
//   - a bearer token, as in Bearer ***.
//
// Set inJSON if s is JSON text, such as an entry's encoded fields, or a console log line, whose fields are JSON.
// Masking then stops at the end of a JSON string, so that the text stays valid JSON.
// It is a linear scan without regular expressions, since it runs for every log entry.
func redactSecrets(s string, inJSON bool) string {
	m := &masker{s: s}

	// Passwords in URLs and Slack webhook paths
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
		} else if strings.HasPrefix(s[start:end], slackWebhookPrefix) && end > start+len(slackWebhookPrefix) {
			m.mask(start+len(slackWebhookPrefix), end, "***")
		}
		i = end
	}
	s = m.String()

	// Passwords in userinfo without a scheme
	m = &masker{s: s}
	for start := 0; start < len(s); {
		end := start
		for end < len(s) && !isTokenDelimiter(s[end], inJSON) {
			end++
		}
		if token := s[start:end]; !strings.Contains(token, "://") {
			colon, at := strings.IndexByte(token, ':'), strings.LastIndexByte(token, '@')
			if colon > 0 && at > colon+1 && strings.IndexByte(token[:colon], '/') < 0 {
				m.mask(start+colon+1, start+at, "***")
			}
		}
		start = end + 1
	}
	s = m.String()

	// Values after credential names
	m = &masker{s: s}
	for start, end := nextWord(s, 0); start < len(s); start, end = nextWord(s, end) {
		word, i := s[start:end], end
		switch {
		case strings.EqualFold(word, "bearer"):
			if i < len(s) && s[i] == ' ' {
				end = maskValue(m, s, i+1, inJSON)
			}
		case start > 0 && (s[start-1] == '?' || s[start-1] == '&') && i < len(s) && s[i] == '=' && containsFold(urlCredentialParams, word):
			end = maskValue(m, s, i+1, inJSON)
		case !sqlstring.IsCredentialName(word):
		case start > 0 && s[start-1] == '"' && strings.HasPrefix(s[i:], `":`):
			// A JSON key; the console encoding writes a space after the colon.
			j := i + 2
			if j < len(s) && s[j] == ' ' {
				j++
			}
			if j < len(s) && s[j] == '"' {
				valueEnd := jsonStringEnd(s, j+1)
				m.mask(j+1, valueEnd, "***")
				end = valueEnd
			}
		case inJSON && start > 1 && s[start-2:start] == `\"` && strings.HasPrefix(s[i:], `\":`):
			// A key of JSON that is embedded in a JSON string.
			j := i + 3
			if j < len(s) && s[j] == ' ' {
				j++
			}
			if strings.HasPrefix(s[j:], `\"`) {
				valueEnd := escapedJSONStringEnd(s, j+2)
				m.mask(j+2, valueEnd, "***")
				end = valueEnd
			}
		case i+1 < len(s) && s[i] == ':' && s[i+1] != ':' && s[i+1] != '/':
			// YAML, as in password: x, or Go formatting of a map or struct, as in map[password:x] or {Password:x}.
			j := i + 1
			if s[j] == ' ' {
				j++
			}
			end = maskValue(m, s, j, inJSON)
		default:
			// Spaces are allowed around =, as in password = x, which libpq accepts.
			j := skipSpace(s, i, inJSON)
			if j < len(s) && s[j] == '=' {
				end = maskValue(m, s, skipSpace(s, j+1, inJSON), inJSON)
			} else if j < len(s) && s[j] == '\'' {
				end = maskValue(m, s, j, inJSON)
			}
		}
	}
	return m.String()
}

// maskValue masks the value that starts at s[start], and returns the index after it:
// a SQL string literal, a quoted string, a quoted string of JSON that is embedded in a JSON string, or text up to a delimiter.
func maskValue(m *masker, s string, start int, inJSON bool) int {
	// The scheme of an authorization header is kept, as in Authorization: Bearer ***.
	for _, scheme := range authSchemes {
		if len(s)-start > len(scheme) && strings.EqualFold(s[start:start+len(scheme)], scheme) {
			start += len(scheme)
			break
		}
	}
	switch {
	case start >= len(s):
		return start
	case s[start] == '\'':
		end := sqlLiteralEnd(s, start, inJSON)
		m.mask(start, end, "'***'")
		return end
	case s[start] == '"' && !inJSON:
		end := jsonStringEnd(s, start+1)
		m.mask(start+1, end, "***")
		return end
	case inJSON && strings.HasPrefix(s[start:], `\"`):
		end := escapedJSONStringEnd(s, start+2)
		m.mask(start+2, end, "***")
		return end
	case isValueDelimiter(s[start], inJSON):
		return start
	}
	end := start
	for end < len(s) && !isValueDelimiter(s[end], inJSON) && s[end] != ']' && s[end] != '}' {
		end++
	}
	m.mask(start, end, "***")
	return end
}

var authSchemes = []string{"Bearer ", "Basic ", "Token "}

// urlCredentialParams are names of URL query parameters whose value is a credential, besides the names that sqlstring.IsCredentialName.
// They are only masked in a query string, since they are common words.
var urlCredentialParams = []string{"key", "code", "auth", "jwt"}

// slackWebhookPrefix starts a Slack webhook URL after the scheme; the rest of its path is the secret.
const slackWebhookPrefix = "hooks.slack.com/services/"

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

// escapedJSONStringEnd returns the index of the escaped quote (\") that ends a string of JSON that is embedded in a JSON string, whose contents start at s[start].
// It returns the index of the quote that ends the outer JSON string, or len(s), for a string that is not terminated before it.
func escapedJSONStringEnd(s string, start int) int {
	escaped := false // The previous character of the inner JSON was a backslash
	for i := start; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			return i
		case '\\':
			// An escape sequence of the outer JSON; \\ and \" are a backslash and a quote of the inner JSON.
			if i+1 >= len(s) {
				return len(s)
			}
			c = s[i+1]
			if c == 'u' {
				i += 5
			} else {
				i++
			}
		}
		switch {
		case escaped:
			escaped = false
		case c == '\\':
			escaped = true
		case c == '"':
			return i - 1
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

// isTokenDelimiter returns true for the bytes that cannot be part of userinfo without a scheme, as in user:pass@account. In JSON text, an escape sequence is one too.
func isTokenDelimiter(c byte, inJSON bool) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '"', '\'', '`', ',', ';', '(', ')', '[', ']', '{', '}', '<', '>', '=', '&', '?', '#', '|':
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

// isWordByte returns true for the bytes of names, which include hyphens, as in X-Amz-Signature or api-key.
func isWordByte(c byte) bool {
	return c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func containsFold(names []string, name string) bool {
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}
