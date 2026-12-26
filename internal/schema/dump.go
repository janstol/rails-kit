package schema

import (
	"bytes"
	"regexp"
)

// Only accept complete lines of the generated DSL. Anything else, including a possible multiline string or a nested block, requires Prism for the entire file.
const (
	dumpName    = `(?:"\w+"|'\w+'|:[a-zA-Z_]\w*)`
	dumpValue   = `(?:` + dumpName + `|true|false|nil|-?\d+(?:\.\d+)?)`
	dumpList    = `\[` + dumpName + `(?:, ` + dumpName + `)*\]`
	dumpOptions = `(?:, \w+: ` + dumpValue + `)*`
)

var (
	dumpHeader     = regexp.MustCompile(`^ActiveRecord::Schema(?:\[[\d.]+\])?\.define\(version: [\d_]+\) do$`)
	dumpTable      = regexp.MustCompile(`^create_table (` + dumpName + `)` + dumpOptions + ` do \|t\|$`)
	dumpJoin       = regexp.MustCompile(`^create_join_table (` + dumpName + `), (` + dumpName + `) do \|t\|$`)
	dumpColumn     = regexp.MustCompile(`^t\.\w+ (?:` + dumpName + `|` + dumpList + `)` + dumpOptions + `$`)
	dumpDefinition = regexp.MustCompile(`^(add_index|add_foreign_key) (` + dumpName + `), (?:` + dumpName + `|` + dumpList + `)` + dumpOptions + `$`)
)

func dumpLiteral(b []byte) string {
	if b[0] == ':' {
		return string(b[1:])
	}
	return string(b[1 : len(b)-1])
}

func scanDump(src []byte) ([]rubySpan, bool) {
	var spans []rubySpan
	var block *rubySpan
	wrapper := false
	offset := 0
	for raw := range bytes.Lines(src) {
		start := offset
		offset += len(raw)
		line := bytes.Trim(raw, " \t\r\n")
		switch {
		case len(line) == 0 || line[0] == '#':
		case bytes.Equal(line, []byte("end")):
			switch {
			case block != nil:
				block.end = offset
				block = nil
			case wrapper:
				wrapper = false
			default:
				return nil, false
			}
		case block != nil:
			if !dumpColumn.Match(line) {
				return nil, false
			}
		case dumpHeader.Match(line) && !wrapper:
			wrapper = true
		default:
			span := rubySpan{start: start, end: offset}
			if m := dumpTable.FindSubmatch(line); m != nil {
				span.kind, span.table = "create_table", dumpLiteral(m[1])
			} else if m := dumpJoin.FindSubmatch(line); m != nil {
				span.kind, span.table = "create_join_table", JoinTableName(dumpLiteral(m[1]), dumpLiteral(m[2]))
			} else if m := dumpDefinition.FindSubmatch(line); m != nil {
				span.kind, span.table = string(m[1]), dumpLiteral(m[2])
				spans = append(spans, span)
				continue
			} else {
				return nil, false
			}
			spans = append(spans, span)
			block = &spans[len(spans)-1]
		}
	}
	return spans, block == nil && !wrapper
}
