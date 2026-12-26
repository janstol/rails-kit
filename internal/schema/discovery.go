package schema

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
)

// rubySpan identifies the owning table and the original bytes of one Ruby definition.
type rubySpan struct {
	kind, table string
	start, end  int
}

type rubyCall struct {
	rubySpan
	call      *parser.CallNode
	args      []parser.Node
	options   map[string]parser.Node
	joinNames []string
}

// discover keeps recoverable calls for display. A partial structure would look like dropped tables and columns in a diff.
func (r *rubyReader) discover(strict bool) ([]rubyCall, error) {
	parsed, err := astutil.ParseSource(r.src)
	if err != nil {
		return nil, err
	}
	if strict && len(parsed.Diagnostics) > 0 {
		d := parsed.Diagnostics[0]
		return nil, fmt.Errorf("line %d: Ruby syntax error: %s", d.Line, d.Message)
	}
	if parsed.Program == nil {
		return nil, nil
	}
	calls := astutil.CollectCalls(parsed.Program, func(call *parser.CallNode) bool {
		_, definition := rubyDefinitions[call.Name]
		return call.Receiver == nil && (call.Name == "create_table" || call.Name == "create_join_table" || (definition && strings.HasPrefix(call.Name, "add_")))
	})
	var result []rubyCall
	for _, call := range calls {
		args, options := r.arguments(call)
		d := rubyCall{call: call, args: args, options: options}
		d.kind = call.Name
		if !d.resolveName() {
			if strict {
				r.skip(call)
			}
			continue
		}
		d.start, d.end = sourceRange(r.src, call.Location)
		result = append(result, d)
	}
	return result, nil
}

func (d *rubyCall) resolveName() bool {
	if len(d.args) == 0 {
		return false
	}
	first, ok := rubyName(d.args[0])
	if !ok {
		return false
	}
	d.table = first
	if d.kind != "create_join_table" {
		return true
	}
	if len(d.args) != 2 {
		return false
	}
	second, ok := rubyName(d.args[1])
	if !ok {
		return false
	}
	d.joinNames = []string{first, second}
	if custom, found := d.options["table_name"]; found {
		d.table, ok = rubyName(custom)
		return ok
	}
	d.table = JoinTableName(first, second)
	return true
}

// Include indentation, trailing comments and line endings without swallowing adjacent calls on the same line.
func sourceRange(src []byte, loc parser.Location) (int, int) {
	start := min(loc.StartOffset, len(src))
	end := min(start+loc.Length, len(src))
	left := bytes.LastIndexByte(src[:start], '\n') + 1
	if len(bytes.TrimSpace(src[left:start])) == 0 {
		start = left
	}
	right := len(src)
	if i := bytes.IndexByte(src[end:], '\n'); i >= 0 {
		right = end + i + 1
	}
	if tail := bytes.TrimSpace(src[end:right]); len(tail) == 0 || tail[0] == '#' {
		end = right
	}
	return start, end
}

func parseRubySchema(src []byte) (*Schema, error) {
	spans, ok := scanDump(src)
	if !ok {
		r := rubyReader{src: src}
		calls, err := r.discover(false)
		if err != nil {
			return nil, err
		}
		spans = make([]rubySpan, len(calls))
		for i, d := range calls {
			spans[i] = d.rubySpan
		}
	}
	s := &Schema{tables: make(map[string]bool), blocks: make(map[string][]string), indexes: make(map[string][]string), fkeys: make(map[string][]string)}
	for _, d := range spans {
		text := string(src[d.start:d.end])
		switch d.kind {
		case "create_table", "create_join_table":
			s.tables[d.table] = true
			s.blocks[d.table] = []string{text}
		case "add_index":
			s.indexes[d.table] = append(s.indexes[d.table], text)
		case "add_foreign_key":
			s.fkeys[d.table] = append(s.fkeys[d.table], text)
		}
	}
	return s, nil
}
