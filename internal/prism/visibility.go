package prism

import "github.com/danielgatis/go-ruby-prism/parser"

// IsVisibilityCall reports whether a call sets instance method visibility without an explicit receiver.
func IsVisibilityCall(call *parser.CallNode) bool {
	return call.Receiver == nil && (call.Name == "private" || call.Name == "protected" || call.Name == "public")
}

// InlineDef returns the definition when it is the only argument to a call.
func InlineDef(call *parser.CallNode) *parser.DefNode {
	if args := ArgNodes(call); len(args) == 1 {
		def, _ := args[0].(*parser.DefNode)
		return def
	}
	return nil
}

// visibilityNames reads literal symbols and strings. Ruby accepts a single array argument, while a splat can expand among other names.
func visibilityNames(call *parser.CallNode) []string {
	var names []string
	add := func(node parser.Node) {
		if name, ok := SymbolValue(node); ok {
			names = append(names, name)
		} else if name, ok := StringValue(node); ok {
			names = append(names, name)
		}
	}
	args := ArgNodes(call)
	for _, arg := range args {
		splat, expanded := arg.(*parser.SplatNode)
		if expanded {
			arg = splat.Expression
		}
		if array, ok := arg.(*parser.ArrayNode); ok && (expanded || len(args) == 1) {
			for _, element := range array.Elements {
				add(element)
			}
		} else if !expanded {
			add(arg)
		}
	}
	return names
}

// NamedVisibility binds each literal name to the definition in effect at the call site. Keying overrides by node keeps later redefinitions independent.
func NamedVisibility(nodes []parser.Node) map[*parser.DefNode]string {
	latest := make(map[string]*parser.DefNode)
	overrides := make(map[*parser.DefNode]string)
	record := func(def *parser.DefNode) {
		if def.Receiver == nil {
			latest[def.Name] = def
		}
	}
	for _, node := range nodes {
		switch n := node.(type) {
		case *parser.DefNode:
			record(n)
		case *parser.CallNode:
			if !IsVisibilityCall(n) {
				continue
			}
			if def := InlineDef(n); def != nil {
				record(def)
				continue
			}
			for _, name := range visibilityNames(n) {
				if target := latest[name]; target != nil {
					overrides[target] = n.Name
				}
			}
		}
	}
	return overrides
}

func classVisibility(call *parser.CallNode) string {
	if call.Receiver == nil {
		switch call.Name {
		case "private_class_method":
			return "private"
		case "public_class_method":
			return "public"
		}
	}
	return ""
}
