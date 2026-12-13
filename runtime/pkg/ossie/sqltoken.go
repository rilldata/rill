package ossie

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TokenKind is the kind of a SQL token.
type TokenKind int

const (
	// TokenSpace is whitespace.
	TokenSpace TokenKind = iota
	// TokenComment is a line (`-- ...`) or block (`/* ... */`) comment.
	TokenComment
	// TokenIdent is an unquoted identifier or keyword.
	TokenIdent
	// TokenQuotedIdent is an identifier quoted with double quotes or backticks.
	TokenQuotedIdent
	// TokenString is a single-quoted string literal.
	TokenString
	// TokenNumber is a numeric literal.
	TokenNumber
	// TokenPunct is any other single character, such as an operator, a parenthesis, a comma or a dot.
	TokenPunct
)

// Token is a lexical token of a SQL expression.
type Token struct {
	Kind TokenKind
	// Text is the token's source text, including quotes. Concatenating the texts of all tokens gives back the input.
	Text string
}

// Name returns the identifier a TokenIdent or TokenQuotedIdent names, with quotes removed and escaped quotes unescaped.
func (t Token) Name() string {
	if t.Kind != TokenQuotedIdent {
		return t.Text
	}
	q := t.Text[:1]
	return strings.ReplaceAll(t.Text[1:len(t.Text)-1], q+q, q)
}

// IsIdent reports whether the token is an identifier, quoted or not.
func (t Token) IsIdent() bool {
	return t.Kind == TokenIdent || t.Kind == TokenQuotedIdent
}

// Tokenize splits a SQL expression into tokens.
// It is a minimal quote-aware lexer, not a parser: it knows identifiers, quoted identifiers, string literals, numbers and comments,
// which is enough to find and rewrite references without confusing them with text inside strings or comments.
// It errors on unterminated strings, quoted identifiers and block comments.
func Tokenize(sql string) ([]Token, error) {
	var res []Token
	for i := 0; i < len(sql); {
		r, size := utf8.DecodeRuneInString(sql[i:])
		start := i
		var kind TokenKind
		switch {
		case unicode.IsSpace(r):
			kind = TokenSpace
			i += size
			for i < len(sql) {
				r, size := utf8.DecodeRuneInString(sql[i:])
				if !unicode.IsSpace(r) {
					break
				}
				i += size
			}
		case strings.HasPrefix(sql[i:], "--"):
			kind = TokenComment
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				i = len(sql)
			} else {
				i += end
			}
		case strings.HasPrefix(sql[i:], "/*"):
			kind = TokenComment
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("unterminated comment at offset %d", start)
			}
			i += 2 + end + 2
		case r == '\'':
			kind = TokenString
			end, ok := scanQuoted(sql, i, '\'', true)
			if !ok {
				return nil, fmt.Errorf("unterminated string at offset %d", start)
			}
			i = end
		case r == '"' || r == '`':
			kind = TokenQuotedIdent
			end, ok := scanQuoted(sql, i, byte(r), false)
			if !ok {
				return nil, fmt.Errorf("unterminated quoted identifier at offset %d", start)
			}
			i = end
		case r == '_' || unicode.IsLetter(r):
			kind = TokenIdent
			i += size
			for i < len(sql) {
				r, size := utf8.DecodeRuneInString(sql[i:])
				if r != '_' && r != '$' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					break
				}
				i += size
			}
		case isDigit(r) || (r == '.' && i+1 < len(sql) && isDigit(rune(sql[i+1]))):
			kind = TokenNumber
			i = scanNumber(sql, i)
		default:
			kind = TokenPunct
			i += size
		}
		res = append(res, Token{Kind: kind, Text: sql[start:i]})
	}
	return res, nil
}

// scanQuoted returns the offset after the quoted text starting at sql[start], which is the quote character.
// A doubled quote character escapes itself; if backslash is true, a backslash also escapes the next character.
func scanQuoted(sql string, start int, quote byte, backslash bool) (int, bool) {
	for i := start + 1; i < len(sql); i++ {
		switch sql[i] {
		case '\\':
			if backslash {
				i++
			}
		case quote:
			if i+1 < len(sql) && sql[i+1] == quote {
				i++
				continue
			}
			return i + 1, true
		}
	}
	return 0, false
}

// scanNumber returns the offset after the numeric literal starting at sql[start].
func scanNumber(sql string, start int) int {
	i := start
	for i < len(sql) && (isDigit(rune(sql[i])) || sql[i] == '.') {
		i++
	}
	if i < len(sql) && (sql[i] == 'e' || sql[i] == 'E') {
		j := i + 1
		if j < len(sql) && (sql[j] == '+' || sql[j] == '-') {
			j++
		}
		if j < len(sql) && isDigit(rune(sql[j])) {
			i = j
			for i < len(sql) && isDigit(rune(sql[i])) {
				i++
			}
		}
	}
	return i
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

// ErrSourceIsQuery is the error SplitSource returns for a source that is a SQL query.
var ErrSourceIsQuery = errors.New("the source is a SQL query")

// SplitSource splits a dataset source into its dot-separated identifier parts, such as ["sales", "public", "orders"].
// Parts may be quoted with double quotes or backticks; quotes are removed.
// A source that is anything else than one to three identifiers separated by dots, such as a query, a table function,
// a file path or a URL, is an error: imported documents may only reference tables.
// A source that starts with SELECT or WITH (ignoring case, leading whitespace and opening parentheses) is ErrSourceIsQuery.
func SplitSource(source string) ([]string, error) {
	start := strings.TrimLeftFunc(source, func(r rune) bool { return unicode.IsSpace(r) || r == '(' })
	for _, kw := range []string{"select", "with"} {
		if len(start) > len(kw) && strings.EqualFold(start[:len(kw)], kw) {
			// The keyword must end there: "selection" and "with_tax" are table names, and so is "select" alone.
			r, _ := utf8.DecodeRuneInString(start[len(kw):])
			if r != '_' && r != '$' && r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				return nil, ErrSourceIsQuery
			}
		}
	}

	toks, err := Tokenize(strings.TrimSpace(source))
	if err != nil {
		return nil, err
	}
	var parts []string
	wantIdent := true
	for _, t := range toks {
		switch {
		case t.Kind == TokenSpace:
			continue
		case wantIdent && t.IsIdent():
			name := t.Name()
			if name == "" {
				return nil, fmt.Errorf("empty identifier")
			}
			// Engines such as DuckDB read files when a quoted table name looks like a path or URL, so refuse names that could be one.
			if strings.ContainsFunc(name, func(r rune) bool { return strings.ContainsRune(`/\:*?'"`+"`{}", r) || unicode.IsControl(r) }) {
				return nil, fmt.Errorf("identifier %q contains characters that are not allowed in a table reference", name)
			}
			parts = append(parts, name)
			wantIdent = false
		case !wantIdent && t.Kind == TokenPunct && t.Text == ".":
			wantIdent = true
		default:
			return nil, fmt.Errorf("unexpected %q: only table references of the form [database.][schema.]table are supported", t.Text)
		}
	}
	if wantIdent || len(parts) == 0 {
		return nil, fmt.Errorf("incomplete table reference")
	}
	if len(parts) > 3 {
		return nil, fmt.Errorf("too many parts: only table references of the form [database.][schema.]table are supported")
	}
	// Database and schema names may contain dots, but a table name with a dot could name a file, such as "orders.csv".
	if table := parts[len(parts)-1]; strings.Contains(table, ".") {
		return nil, fmt.Errorf("table name %q contains a dot, which is not allowed because it could name a file", table)
	}
	return parts, nil
}
