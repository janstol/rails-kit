package astutil

import (
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/prism"
)

// IncludedConcerns returns the modules of an `include A, B` call, given its args, in source order and with repeats. Each module that starts with one of skippedPrefixes (the framework bases a reader suppresses) is left out on its own. Callers apply their own indent.
func IncludedConcerns(src []byte, args []parser.Node, skippedPrefixes []string) []string {
	var names []string
	for _, arg := range args {
		if _, missing := arg.(*parser.MissingNode); missing { // syntax error, such as a comma at the end
			continue
		}
		name := IncludedModule(src, arg)
		if name == "" || hasAnyPrefix(name, skippedPrefixes) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// IncludedModule returns the source of one argument of an include call on one line, without a block that belongs to it, so `Module.new { ... }` is `Module.new`.
func IncludedModule(src []byte, arg parser.Node) string {
	location := arg.GetLocation()
	if splat, ok := arg.(*parser.SplatNode); ok {
		arg = splat.Expression
	}
	if call, ok := arg.(*parser.CallNode); ok {
		if block, ok := call.Block.(*parser.BlockNode); ok {
			location.Length = block.Location.StartOffset - location.StartOffset
		}
	}
	return JoinedSource(src, location)
}

func hasAnyPrefix(name string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// LayoutValue renders a `layout` declaration's argument: `false` for the
// opt-out, a quoted string, a `:symbol`, or the joined source. Returns "" when
// there are no args.
func LayoutValue(src []byte, args []parser.Node) string {
	if len(args) == 0 {
		return ""
	}
	if IsFalseNode(args[0]) {
		return "false"
	}
	if name, ok := prism.StringValue(args[0]); ok {
		return "\"" + name + "\""
	}
	if name, ok := prism.SymbolValue(args[0]); ok {
		return ":" + name
	}
	return JoinedSource(src, args[0].GetLocation())
}

// AssocsBySymbolKey indexes a trailing keyword hash's assocs by their symbol
// key, so callers can emit options in a fixed order regardless of source order.
func AssocsBySymbolKey(assocs []*parser.AssocNode) map[string]parser.Node {
	byKey := make(map[string]parser.Node, len(assocs))
	for _, assoc := range assocs {
		if key, ok := prism.SymbolValue(assoc.Key); ok {
			byKey[key] = assoc.Value
		}
	}
	return byKey
}
