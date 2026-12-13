package sqlstring

import (
	"strings"
)

// OmittedQuery replaces a query that sets up credentials in the output of RedactSecrets.
const OmittedQuery = "/* query not logged because it sets up credentials */"

// Lexer selects the lexical rules that RedactSecrets follows.
type Lexer int

const (
	// LexerStandard follows standard SQL, as DuckDB does: a quote inside a string literal is escaped by doubling it.
	LexerStandard Lexer = iota
	// LexerClickHouse follows ClickHouse: backslashes escape characters in string literals and quoted identifiers, and "# " or "#!" starts a comment.
	LexerClickHouse
)

// RedactSecrets returns a version of sql that is safe to log.
//
// A query that sets up credentials, such as a DuckDB CREATE SECRET statement or a SET of a credential setting, is replaced by OmittedQuery.
// It is detected from the raw text, so that unusual quoting or comments cannot hide its values.
//
// In other queries, it replaces the string literals that may hold credentials with '***':
//   - a literal after a name that IsCredentialName, quoted or not, such as PASSWORD 'x', SECRET 'x' or kafka_sasl_password = 'x';
//   - the literals in the arguments of table functions and table engines that take credentials, such as s3(url, key_id, secret),
//     except for a first argument that looks like a plain URL or address, so that the location stays visible;
//   - a literal that embeds credentials, such as a URL with a password or a connection string with a PWD parameter;
//   - every literal in a CREATE SECRET statement that the raw text check did not catch, for example because of a comment between its keywords.
//
// Escape strings (E'...'), dollar-quoted strings ($$...$$ or $tag$...$tag$) and nested block comments are understood with either lexer.
// It is a linear scan without regular expressions, since it runs for every logged query.
func RedactSecrets(sql string, lexer Lexer) string {
	if isCredentialSetup(sql) {
		return OmittedQuery
	}
	backslashEscapes := lexer == LexerClickHouse

	var res strings.Builder
	copied := 0 // sql[:copied] has been written to res

	var calls []redactCall // The open parentheses, innermost last
	var prevWord string    // The word right before the current token
	var afterSecretName bool
	var identified bool // After IDENTIFIED, as in IDENTIFIED [WITH x] BY 'password'
	var createSecret createSecretState

	for i := 0; i < len(sql); {
		if end, ok := literalEnd(sql, i, backslashEscapes); ok {
			literal := sql[i:end]
			if createSecret == inCreateSecret || afterSecretName || maskCallArgument(calls, literal) || holdsCredentials(literal) {
				res.WriteString(sql[copied:i])
				res.WriteString("'***'")
				copied = end
			}
			i = end
			prevWord, afterSecretName, identified = "", false, false
			if createSecret == afterCreate {
				createSecret = noCreateSecret
			}
			continue
		}

		c := sql[i]
		switch {
		case c == '"' || c == '`':
			end := quotedEnd(sql, i, backslashEscapes)
			// A quoted name can denote a secret too, as in SETTINGS `kafka_sasl_password` = '...'.
			afterSecretName = end-i >= 2 && sql[end-1] == c && IsCredentialName(sql[i+1:end-1])
			prevWord = ""
			i = end
		case strings.HasPrefix(sql[i:], "--") || lexer == LexerClickHouse && (strings.HasPrefix(sql[i:], "# ") || strings.HasPrefix(sql[i:], "#!")):
			// Comments do not change the state.
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				end = len(sql) - i
			}
			i += end
		case strings.HasPrefix(sql[i:], "/*"):
			i = blockCommentEnd(sql, i)
		case isWordByte(c):
			end := wordEnd(sql, i)
			prevWord = sql[i:end]
			afterSecretName = IsCredentialName(prevWord) || identified && strings.EqualFold(prevWord, "by")
			if strings.EqualFold(prevWord, "identified") {
				identified = true
			}
			switch {
			case createSecret == inCreateSecret:
			case strings.EqualFold(prevWord, "create"):
				createSecret = afterCreate
			case createSecret == afterCreate && strings.EqualFold(prevWord, "secret"):
				createSecret = inCreateSecret
			case createSecret == afterCreate && !containsFold(createModifiers, prevWord):
				createSecret = noCreateSecret
			}
			i = end
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '=':
			// Keeps afterSecretName for forms like password = 'x'.
			prevWord = ""
			i++
		case c == '(':
			calls = append(calls, redactCall{credentials: isCredentialCall(prevWord)})
			prevWord, afterSecretName = "", false
			i++
		case c == ')':
			if len(calls) > 0 {
				calls = calls[:len(calls)-1]
			}
			prevWord, afterSecretName = "", false
			i++
		case c == ',':
			if len(calls) > 0 {
				calls[len(calls)-1].argument++
			}
			prevWord, afterSecretName = "", false
			i++
		case c == ';':
			calls = calls[:0]
			prevWord, afterSecretName, identified, createSecret = "", false, false, noCreateSecret
			i++
		default:
			prevWord, afterSecretName = "", false
			i++
		}
	}

	if copied == 0 {
		return sql
	}
	res.WriteString(sql[copied:])
	return res.String()
}

// MayHoldCredentials returns true if sql mentions a name that IsCredentialName, such as SECRET, PASSWORD or s3_secret_access_key,
// sets a password with IDENTIFIED BY, or calls a function that takes credentials, such as s3(...).
// It checks the words of the raw text without parsing it, so it errs towards true.
// It is used to decide whether a query's arguments may be logged.
func MayHoldCredentials(sql string) bool {
	for start, end := nextWord(sql, 0); start < len(sql); start, end = nextWord(sql, end) {
		word := sql[start:end]
		if IsCredentialName(word) || strings.EqualFold(word, "identified") || nextNonSpace(sql, end) == '(' && isCredentialCall(word) {
			return true
		}
	}
	return false
}

// IsCredentialName returns true if name is one of credentialNames, compared case-insensitively and with - matching _,
// optionally after a prefix that ends with an underscore or a hyphen, such as aws_ in aws_secret_access_key or kafka_sasl_ in kafka_sasl_password,
// or in camel case, such as access in accessToken.
func IsCredentialName(name string) bool {
	if name == "" {
		return false
	}
	// Only compare the names that end with the same letter, which rules out most words at once.
	for _, n := range credentialNamesByLastLetter[name[len(name)-1]|0x20] {
		k := len(name) - len(n)
		if k < 0 || !equalFoldName(name[k:], n) {
			continue
		}
		if k == 0 || name[k-1] == '_' || name[k-1] == '-' || isUpper(name[k]) && isLower(name[k-1]) {
			return true
		}
	}
	return false
}

// credentialNames are the names whose value is a credential: settings, keywords, parameters and keys.
// Names of several words also have a form without underscores, which matches them in camel case.
var credentialNames = []string{
	"password", "passwd", "pwd", "passphrase", "secret", "secret_access_key", "secretaccesskey", "secret_key", "secretkey", "token",
	"private_key", "privatekey", "account_key", "accountkey", "storage_key", "storagekey", "api_key", "apikey",
	"connection_string", "connectionstring", "sharedaccesssignature", "sig", "signature", "credentials", "authorization",
}

// equalFoldName returns true if name equals n case-insensitively, where a hyphen in name also matches an underscore in n.
func equalFoldName(name, n string) bool {
	for i := 0; i < len(n); i++ {
		c := name[i]
		if isUpper(c) {
			c |= 0x20
		}
		if c != n[i] && !(c == '-' && n[i] == '_') {
			return false
		}
	}
	return true
}

func isUpper(c byte) bool {
	return c >= 'A' && c <= 'Z'
}

func isLower(c byte) bool {
	return c >= 'a' && c <= 'z'
}

// credentialNamesByLastLetter indexes credentialNames by their last letter, in lower case.
var credentialNamesByLastLetter = func() (res [256][]string) {
	for _, n := range credentialNames {
		res[n[len(n)-1]] = append(res[n[len(n)-1]], n)
	}
	return res
}()

// redactCall is an open parenthesis in RedactSecrets.
type redactCall struct {
	// credentials is true if the parenthesis opens the arguments of a function in credentialCalls.
	credentials bool
	// argument is the index of the current argument.
	argument int
}

// createSecretState tracks whether RedactSecrets is in a CREATE SECRET statement.
type createSecretState int

const (
	noCreateSecret createSecretState = iota
	afterCreate                      // After CREATE and optionally some of createModifiers
	inCreateSecret                   // After CREATE ... SECRET until the end of the statement
)

// createModifiers are the words that may appear between CREATE and SECRET.
var createModifiers = []string{"or", "replace", "temporary", "temp", "persistent"}

// setScopes are the words that may appear between SET and the name of a setting.
var setScopes = []string{"global", "session", "local"}

// credentialCalls are the names of ClickHouse table functions, table engines and functions that take credentials or keys as arguments.
// They are compared case-insensitively, and may have a "Cluster" suffix, as in s3Cluster.
var credentialCalls = []string{
	"cosn", "oss", "url", "odbc", "jdbc",
	"mysql", "postgresql", "mongodb", "redis", "remote", "remotesecure", "externaldistributed", "arrowflight", "ytsaurus",
	"materializedmysql", "materializedpostgresql",
	"encrypt", "decrypt", "trydecrypt", "aes_encrypt_mysql", "aes_decrypt_mysql",
}

// credentialCallPrefixes start the names of families of ClickHouse table functions and engines that take credentials, such as s3Queue, azureBlobStorage, icebergS3, deltaLakeAzure or paimonGCS.
var credentialCallPrefixes = []string{"s3", "gcs", "azure", "iceberg", "deltalake", "hudi", "paimon"}

// isCredentialSetup returns true if sql has a statement that sets up credentials:
// a DuckDB CREATE [OR REPLACE] [TEMP|TEMPORARY|PERSISTENT] SECRET, or a SET [GLOBAL|SESSION|LOCAL] of a setting that IsCredentialName, quoted or not.
// It checks the words of the raw text, which must be separated by whitespace only, so that quoting or comments around the values cannot hide them.
func isCredentialSetup(sql string) bool {
	const (
		none = iota
		afterCreate
		afterSet
	)
	state := none
	prevEnd := 0
	for start, end := nextWord(sql, 0); start < len(sql); start, end = nextWord(sql, end) {
		word := sql[start:end]
		gap := strings.TrimLeft(sql[prevEnd:start], " \t\n\r")
		prevEnd = end
		switch {
		case state == afterCreate && gap == "" && strings.EqualFold(word, "secret"):
			return true
		case state == afterCreate && gap == "" && containsFold(createModifiers, word):
		case state == afterSet && gap == "" && containsFold(setScopes, word):
		case state == afterSet && (gap == "" || gap == `"` || gap == "`") && IsCredentialName(word):
			return true
		case strings.EqualFold(word, "create"):
			state = afterCreate
		case strings.EqualFold(word, "set"):
			state = afterSet
		default:
			state = none
		}
	}
	return false
}

// isCredentialCall returns true if name is one of credentialCalls.
func isCredentialCall(name string) bool {
	const suffix = "cluster"
	if len(name) > len(suffix) && strings.EqualFold(name[len(name)-len(suffix):], suffix) {
		name = name[:len(name)-len(suffix)]
	}
	for _, p := range credentialCallPrefixes {
		if len(name) >= len(p) && strings.EqualFold(name[:len(p)], p) {
			return true
		}
	}
	return containsFold(credentialCalls, name)
}

// maskCallArgument returns true if a literal at the current position is an argument of a call in credentialCalls that may hold credentials.
// The first argument is usually a URL or address, which is kept unless it looks like it embeds credentials, such as a URL with user info or query parameters, or a connection string.
func maskCallArgument(calls []redactCall, literal string) bool {
	for _, call := range calls {
		if call.credentials && (call.argument > 0 || strings.ContainsAny(literal, "@?;=")) {
			return true
		}
	}
	return false
}

// holdsCredentials returns true if a string literal looks like it embeds credentials:
// a URL with a password, such as 'https://user:password@host/file.csv',
// a parameter whose name IsCredentialName, such as PWD in 'DSN=x;UID=u;PWD=secret' or password in 'host=h password = secret',
// or a bearer token, such as 'Bearer x' in the headers of an HTTP call.
func holdsCredentials(literal string) bool {
	for i := 0; i+7 <= len(literal); i++ {
		if literal[i]|0x20 == 'b' && strings.EqualFold(literal[i:i+7], "bearer ") {
			return true
		}
	}
	if !strings.ContainsAny(literal, "@=") {
		return false
	}
	for i := 0; ; {
		j := strings.Index(literal[i:], "://")
		if j < 0 {
			break
		}
		start := i + j + 3
		// The userinfo ends at the last @ before the query, the fragment, the end of the URL or another URL,
		// rather than at the first slash, since a password can contain an unescaped slash, as in postgres://user:pa/ss@host.
		end, at := start, -1
		for ; end < len(literal) && !isURLEnd(literal, end); end++ {
			if literal[end] == '@' {
				at = end
			}
		}
		if at > start {
			userinfo := literal[start:at]
			if colon := strings.IndexByte(userinfo, ':'); colon >= 0 && strings.IndexByte(userinfo[:colon], '/') < 0 {
				return true
			}
		}
		i = end
	}
	for start, end := nextWord(literal, 0); start < len(literal); start, end = nextWord(literal, end) {
		if nextNonSpace(literal, end) == '=' && IsCredentialName(literal[start:end]) {
			return true
		}
	}
	return false
}

// isURLEnd returns true if s[i] ends the part of a URL that can hold a password.
func isURLEnd(s string, i int) bool {
	switch s[i] {
	case '?', '#', '\'', '"', ' ', '\t', '\n', '\r':
		return true
	case ':':
		return strings.HasPrefix(s[i:], "://")
	}
	return false
}

// literalEnd returns the index after the string literal that starts at sql[start], if one does.
// Besides quoted strings, it handles escape strings such as E'...', which process backslash escapes in every dialect,
// and dollar-quoted strings such as $$...$$ or $tag$...$tag$, which have no escapes.
func literalEnd(sql string, start int, backslashEscapes bool) (int, bool) {
	switch sql[start] {
	case '\'':
		return quotedEnd(sql, start, backslashEscapes), true
	case 'e', 'E':
		if start+1 < len(sql) && sql[start+1] == '\'' {
			return quotedEnd(sql, start+1, true), true
		}
	case '$':
		// The tag is empty or an identifier; it cannot start with a digit, so that parameters like $1 are not mistaken for it.
		tagEnd := start + 1
		for tagEnd < len(sql) && isWordByte(sql[tagEnd]) && !(tagEnd == start+1 && sql[tagEnd] >= '0' && sql[tagEnd] <= '9') {
			tagEnd++
		}
		if tagEnd >= len(sql) || sql[tagEnd] != '$' {
			return 0, false
		}
		tag := sql[start : tagEnd+1]
		end := strings.Index(sql[tagEnd+1:], tag)
		if end < 0 {
			return len(sql), true
		}
		return tagEnd + 1 + end + len(tag), true
	}
	return 0, false
}

// quotedEnd returns the index after the quoted string or identifier that starts at sql[start], or len(sql) if it is not terminated.
func quotedEnd(sql string, start int, backslashEscapes bool) int {
	quote := sql[start]
	for i := start + 1; i < len(sql); i++ {
		switch sql[i] {
		case '\\':
			if backslashEscapes {
				i++
			}
		case quote:
			if i+1 < len(sql) && sql[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(sql)
}

// blockCommentEnd returns the index after the block comment that starts at sql[start], or len(sql) if it is not terminated.
// Block comments can be nested, as in ClickHouse and DuckDB.
func blockCommentEnd(sql string, start int) int {
	depth := 0
	for i := start; i < len(sql); {
		switch {
		case strings.HasPrefix(sql[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(sql[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return len(sql)
}

// nextWord returns the bounds of the first word in s at or after from; start is len(s) if there is none.
func nextWord(s string, from int) (start, end int) {
	start = from
	for start < len(s) && !isWordByte(s[start]) {
		start++
	}
	return start, wordEnd(s, start)
}

// wordEnd returns the index after the word that starts at s[start].
func wordEnd(s string, start int) int {
	end := start
	for end < len(s) && isWordByte(s[end]) {
		end++
	}
	return end
}

// nextNonSpace returns the first byte in s at or after from that is not whitespace, or 0 if there is none.
func nextNonSpace(s string, from int) byte {
	for i := from; i < len(s); i++ {
		if c := s[i]; c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return c
		}
	}
	return 0
}

// containsFold returns true if list contains s, compared case-insensitively.
func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// isWordByte returns true for the bytes of keywords and unquoted identifiers. Bytes of multi-byte UTF-8 characters are included.
func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
