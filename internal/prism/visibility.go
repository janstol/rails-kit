package prism

import (
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"
)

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

// IsClassVisibilityCall reports whether a call sets class method visibility without an explicit receiver.
func IsClassVisibilityCall(call *parser.CallNode) bool {
	return call.Receiver == nil && (call.Name == "private_class_method" || call.Name == "public_class_method")
}

// MethodInfo is the final state of a definition in a class or module body.
type MethodInfo struct {
	Visibility string // "public", "private" or "protected"
	Singleton  bool   // a class method: `def self.foo` or any def inside `class << self`
}

// methodScope holds the definitions in effect for the instances of a class. Its class methods are the instance methods of its singleton class.
type methodScope struct {
	latest    map[string]*parser.DefNode
	singleton *methodScope
}

func newMethodScope() *methodScope {
	return &methodScope{latest: make(map[string]*parser.DefNode)}
}

func (s *methodScope) singletonScope() *methodScope {
	if s.singleton == nil {
		s.singleton = newMethodScope()
	}
	return s.singleton
}

// ResolveMethods returns the visibility of every def among the statements of a class or module body, including those in its `class << self` blocks. Statements are read in source order, so a named change applies to the definition in effect at that point and not to later redefinitions. Nested classes and modules have to be resolved on their own.
func ResolveMethods(nodes []parser.Node) map[*parser.DefNode]MethodInfo {
	methods := make(map[*parser.DefNode]MethodInfo)
	resolveMethods(nodes, newMethodScope(), false, methods)
	return methods
}

func resolveMethods(nodes []parser.Node, scope *methodScope, inSingleton bool, methods map[*parser.DefNode]MethodInfo) {
	visibility := "public"
	define := func(def *parser.DefNode) {
		switch {
		case def.Receiver == nil:
			methods[def] = MethodInfo{Visibility: visibility, Singleton: inSingleton}
			scope.latest[def.Name] = def
		case isSelfReceiver(def.Receiver):
			methods[def] = MethodInfo{Visibility: "public", Singleton: true} // bare switches only affect instance methods
			scope.singletonScope().latest[def.Name] = def
		default: // a method of another object, which no change by name can reach
			methods[def] = MethodInfo{Visibility: visibility, Singleton: inSingleton}
		}
	}
	for _, node := range nodes {
		switch n := node.(type) {
		case *parser.DefNode:
			define(n)
		case *parser.SingletonClassNode:
			if isSelfReceiver(n.Expression) {
				resolveMethods(BlockStatements(n.Body), scope.singletonScope(), true, methods)
			}
		case *parser.CallNode:
			target, changed := scope, n.Name
			switch {
			case IsVisibilityCall(n):
				if len(ArgNodes(n)) == 0 && n.Block == nil {
					visibility = n.Name
					continue
				}
			case IsClassVisibilityCall(n):
				target, changed = scope.singletonScope(), strings.TrimSuffix(n.Name, "_class_method")
			default:
				continue
			}
			names := visibilityNames(n)
			if def := InlineDef(n); def != nil { // def returns the name of the method
				define(def)
				names = []string{def.Name}
			}
			for _, name := range names {
				if def := target.latest[name]; def != nil {
					info := methods[def]
					info.Visibility = changed
					methods[def] = info
				}
			}
		}
	}
}
