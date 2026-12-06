package ossie

import (
	"regexp"
	"strings"
)

// regularIdentRegex matches identifiers that need no quotes in OSSIE_SQL_2026.
var regularIdentRegex = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedWords are the SQL reserved words that cannot be used as bare identifiers.
// Identifiers spelled like them are quoted when written, and bare tokens spelled like them are never read as column references.
var reservedWords = map[string]bool{
	"ALL": true, "AND": true, "ANY": true, "AS": true, "ASC": true, "BETWEEN": true, "BY": true, "CASE": true, "CAST": true,
	"CHECK": true, "COLUMN": true, "CREATE": true, "CROSS": true, "DEFAULT": true, "DESC": true, "DISTINCT": true, "ELSE": true,
	"END": true, "EXCEPT": true, "EXISTS": true, "FALSE": true, "FETCH": true, "FILTER": true, "FOR": true, "FROM": true,
	"FULL": true, "GROUP": true, "HAVING": true, "IN": true, "INNER": true, "INTERSECT": true, "INTERVAL": true, "INTO": true,
	"IS": true, "JOIN": true, "LEFT": true, "LIKE": true, "LIMIT": true, "NOT": true, "NULL": true, "OFFSET": true, "ON": true,
	"OR": true, "ORDER": true, "OUTER": true, "OVER": true, "PARTITION": true, "PRIMARY": true, "RIGHT": true, "SELECT": true,
	"TABLE": true, "THEN": true, "TO": true, "TRUE": true, "UNION": true, "UNIQUE": true, "USING": true, "WHEN": true,
	"WHERE": true, "WINDOW": true, "WITH": true,
}

// quoteIdent writes a name as an OSSIE_SQL_2026 identifier: bare when it is a regular identifier and not a reserved word,
// and double-quoted otherwise, with embedded double quotes doubled.
func quoteIdent(name string) string {
	if regularIdentRegex.MatchString(name) && !reservedWords[strings.ToUpper(name)] {
		return name
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// sourceRef writes a dataset source from a table's database, schema and name, leaving out empty parts.
func sourceRef(database, schema, table string) string {
	var parts []string
	for _, p := range []string{database, schema, table} {
		if p != "" {
			parts = append(parts, quoteIdent(p))
		}
	}
	return strings.Join(parts, ".")
}

// isReference reports whether toks[i] is an unqualified reference to a column, field or measure.
// That excludes identifiers that are qualified (`t.x`) or qualify something (`x.y`), function names (`sum(`),
// reserved words, the keyword of a typed literal (`DATE '2024-01-01'`) and the type or alias after AS.
// It is a lexical approximation: Rill expressions are engine SQL, which no parser here understands fully.
func isReference(toks []Token, i int) bool {
	t := toks[i]
	if !t.IsIdent() {
		return false
	}
	if t.Kind == TokenIdent && reservedWords[strings.ToUpper(t.Text)] {
		return false
	}
	if p := prevSignificant(toks, i); p >= 0 {
		if toks[p].Kind == TokenPunct && toks[p].Text == "." {
			return false
		}
		if toks[p].Kind == TokenIdent && strings.EqualFold(toks[p].Text, "AS") {
			return false
		}
	}
	if n := nextSignificant(toks, i); n >= 0 {
		if toks[n].Kind == TokenPunct && (toks[n].Text == "(" || toks[n].Text == ".") {
			return false
		}
		if t.Kind == TokenIdent && toks[n].Kind == TokenString {
			return false
		}
	}
	return true
}

// prevSignificant returns the index of the closest token before i that is not whitespace or a comment, or -1.
func prevSignificant(toks []Token, i int) int {
	for j := i - 1; j >= 0; j-- {
		if toks[j].Kind != TokenSpace && toks[j].Kind != TokenComment {
			return j
		}
	}
	return -1
}

// nextSignificant returns the index of the closest token after i that is not whitespace or a comment, or -1.
func nextSignificant(toks []Token, i int) int {
	for j := i + 1; j < len(toks); j++ {
		if toks[j].Kind != TokenSpace && toks[j].Kind != TokenComment {
			return j
		}
	}
	return -1
}

// parenthesize wraps an expression in parentheses for inlining into another expression,
// unless it is an identifier or a single function call, which cannot bind differently.
func parenthesize(expr string) string {
	toks, err := Tokenize(strings.TrimSpace(expr))
	if err == nil && len(toks) > 0 && toks[0].IsIdent() {
		if len(toks) == 1 {
			return expr
		}
		// A call is an identifier, then an opening parenthesis whose match is the last token.
		if toks[1].Text == "(" {
			depth := 0
			for i := 1; i < len(toks); i++ {
				switch toks[i].Text {
				case "(":
					depth++
				case ")":
					depth--
				}
				if depth == 0 {
					if i == len(toks)-1 {
						return expr
					}
					break
				}
			}
		}
	}
	return "(" + expr + ")"
}

// joinTokens concatenates token texts, using replacements[i] instead of the text of token i where one is set.
func joinTokens(toks []Token, replacements map[int]string) string {
	var b strings.Builder
	for i, t := range toks {
		if r, ok := replacements[i]; ok {
			b.WriteString(r)
		} else {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
