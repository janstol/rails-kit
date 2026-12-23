package schema

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

type sqlTokenKind int

const (
	sqlWord   sqlTokenKind = iota // keyword, plain identifier or number
	sqlQuoted                     // "identifier"
	sqlString                     // 'text', E'text' or $tag$text$tag$
	sqlSymbol                     // any other single character
)

type sqlToken struct {
	kind  sqlTokenKind
	text  string
	start int // offset in the source
}

func (t sqlToken) end() int { return t.start + len(t.text) }

// is reports whether t is the given keyword, in upper case, or symbol.
func (t sqlToken) is(text string) bool {
	return (t.kind == sqlWord || t.kind == sqlSymbol) && strings.EqualFold(t.text, text)
}

// sqlTokens is a statement or a part of one.
type sqlTokens []sqlToken

// match reports whether the tokens start with the given keywords and symbols.
func (ts sqlTokens) match(words ...string) bool {
	if len(ts) < len(words) {
		return false
	}
	for i, word := range words {
		if !ts[i].is(word) {
			return false
		}
	}
	return true
}

// after returns the tokens after the given keywords, or ts itself if it does not start with them.
func (ts sqlTokens) after(words ...string) sqlTokens {
	if ts.match(words...) {
		return ts[len(words):]
	}
	return ts
}

// index returns the position of the first token at the top level, from position from on, for which found returns true, or len(ts).
func (ts sqlTokens) index(from int, found func(i int) bool) int {
	depth := 0
	for i := from; i < len(ts); i++ {
		if depth == 0 && found(i) {
			return i
		}
		depth += ts[i].nesting()
	}
	return len(ts)
}

func (t sqlToken) nesting() int {
	if t.kind == sqlSymbol {
		switch t.text {
		case "(", "[":
			return 1
		case ")", "]":
			return -1
		}
	}
	return 0
}

// splitCommas splits ts at commas that are not inside parentheses.
func (ts sqlTokens) splitCommas() []sqlTokens {
	var parts []sqlTokens
	for len(ts) > 0 {
		end := ts.index(0, func(i int) bool { return ts[i].is(",") })
		parts = append(parts, ts[:end])
		ts = ts[min(end+1, len(ts)):]
	}
	return parts
}

// tableName reads a name with an optional schema and returns the key and short name as in sqlTable, and the remaining tokens. The key is empty if there is no name.
func (ts sqlTokens) tableName() (key, short string, rest sqlTokens) {
	name := func(i int) (string, bool) {
		if i >= len(ts) || (ts[i].kind != sqlWord && ts[i].kind != sqlQuoted) {
			return "", false
		}
		return unquoteSQLIdent(ts[i].text), true
	}
	first, ok := name(0)
	if !ok {
		return "", "", ts
	}
	if len(ts) > 1 && ts[1].is(".") {
		if second, ok := name(2); ok {
			return first + "." + second, second, ts[3:]
		}
	}
	return first, first, ts[1:]
}

// value returns the source text of ts with line breaks and indentation between tokens reduced to single spaces.
func (ts sqlTokens) value() Value {
	var source, normalized strings.Builder
	for i, t := range ts {
		if i > 0 {
			prev := ts[i-1]
			if t.start > prev.end() && !prev.is("(") && !t.is(")") {
				source.WriteByte(' ')
			}
			normalized.WriteByte(' ')
		}
		source.WriteString(t.text)
		normalized.WriteString(t.normalized())
	}
	return Value{Source: source.String(), normalized: normalized.String()}
}

var rePlainSQLIdent = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// normalized folds the case of words and removes quotes that have no effect. pg_dump versions differ in which names they quote.
func (t sqlToken) normalized() string {
	switch t.kind {
	case sqlWord:
		return strings.ToLower(t.text)
	case sqlQuoted:
		if name := unquoteSQLIdent(t.text); rePlainSQLIdent.MatchString(name) {
			return name
		}
	}
	return t.text
}

// scanSQL splits a PostgreSQL dump into statements at top-level semicolons. Comments and psql commands such as \restrict are left out. If the file ends inside a string, comment or parenthesis, the statements before that point are returned with the error, the last one incomplete.
func scanSQL(src []byte) ([]sqlTokens, error) {
	var statements []sqlTokens
	var current sqlTokens
	depth := 0

	flush := func() {
		if len(current) > 0 {
			statements = append(statements, current)
		}
		current, depth = nil, 0
	}
	unclosed := func(what string, offset int) ([]sqlTokens, error) {
		flush()
		return statements, fmt.Errorf("line %d: %s is not closed", bytes.Count(src[:offset], []byte("\n"))+1, what)
	}

	for i := 0; i < len(src); {
		start := i
		ch := src[i]
		rest := src[i:]
		switch {
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f' || ch == '\v':
			i++
			continue
		case bytes.HasPrefix(rest, []byte("--")), ch == '\\' && len(current) == 0:
			if n := bytes.IndexByte(rest, '\n'); n >= 0 {
				i += n + 1
			} else {
				i = len(src)
			}
			continue
		case bytes.HasPrefix(rest, []byte("/*")):
			n := sqlCommentLength(rest)
			if n < 0 {
				return unclosed("comment", start)
			}
			i += n
			continue
		case ch == ';' && depth == 0:
			flush()
			i++
			continue
		}

		token := sqlToken{kind: sqlSymbol, start: start}
		length := 1
		switch {
		case ch == '\'':
			token.kind, length = sqlString, quotedLength(rest, false)
		case (ch == 'E' || ch == 'e') && len(rest) > 1 && rest[1] == '\'':
			token.kind, length = sqlString, quotedLength(rest[1:], true)
			if length > 0 {
				length++
			}
		case ch == '"':
			token.kind, length = sqlQuoted, quotedLength(rest, false)
		case ch == '$':
			if tag := dollarTag(rest); tag != "" {
				token.kind, length = sqlString, -1
				if n := bytes.Index(rest[len(tag):], []byte(tag)); n >= 0 {
					length = n + 2*len(tag)
				}
			}
		case isSQLWordByte(ch):
			token.kind = sqlWord
			for length < len(rest) && (isSQLWordByte(rest[length]) || rest[length] == '$') {
				length++
			}
		}
		if length < 0 {
			return unclosed("quoted text", start)
		}
		token.text = string(rest[:length])
		current = append(current, token)
		depth = max(0, depth+token.nesting())
		i += length
	}
	if depth > 0 {
		return unclosed("parenthesis in the statement", current[0].start)
	}
	flush()
	return statements, nil
}

func isSQLWordByte(ch byte) bool {
	return isRubyWordByte(ch) || ch >= 0x80
}

// quotedLength returns the length of the quoted text at the start of src, or -1 if it is not closed. A doubled quote stands for the quote itself.
func quotedLength(src []byte, backslashes bool) int {
	quote := src[0]
	for i := 1; i < len(src); i++ {
		switch {
		case backslashes && src[i] == '\\':
			i++
		case src[i] == quote:
			if i+1 < len(src) && src[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return -1
}

// dollarTag returns the opening tag of a dollar-quoted string, such as $$ or $body$, or an empty string.
func dollarTag(src []byte) string {
	for i := 1; i < len(src); i++ {
		if src[i] == '$' {
			return string(src[:i+1])
		}
		if !isSQLWordByte(src[i]) || (i == 1 && src[i] >= '0' && src[i] <= '9') {
			break
		}
	}
	return ""
}

// sqlCommentLength returns the length of the block comment at the start of src, or -1 if it is not closed. Comments can be nested.
func sqlCommentLength(src []byte) int {
	depth := 0
	for i := 0; i+1 < len(src); i++ {
		switch {
		case src[i] == '/' && src[i+1] == '*':
			depth++
			i++
		case src[i] == '*' && src[i+1] == '/':
			depth--
			i++
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}
