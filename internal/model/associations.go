package model

import (
	"slices"
	"strconv"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

// Association is the structured form of one association declaration. It holds only what the source says, without Rails defaults or an inferred class.
type Association struct {
	Kind     string          `json:"kind"` // the macro, such as has_many
	Name     string          `json:"name"`
	Location source.Location `json:"location"`

	// Options holds the options from associationOptionNames with a literal value: a string (also for a symbol), bool, int64, nil, []any or map[string]any.
	Options map[string]any `json:"options"`
	// DynamicOptions lists, in alphabetical order, the options from associationOptionNames that are given but whose value is not a supported literal.
	DynamicOptions []string `json:"dynamic_options,omitempty"`
	// UnknownOptions is set when the declaration can have options that are not visible in the source, such as from **defaults. They can also override those in Options.
	UnknownOptions bool `json:"unknown_options,omitempty"`

	// Main is false for a declaration in another class than the one that the summary is about.
	Main bool `json:"-"`
}

// associationOptionNames are the options reported in Association, in alphabetical order.
var associationOptionNames = []string{
	"autosave", "class_name", "counter_cache", "dependent", "foreign_key", "inverse_of", "optional",
	"polymorphic", "primary_key", "source", "source_type", "strict_loading", "through", "touch",
}

// associationOptions returns the options passed directly to an association, by name, and whether there can be others that are not visible. The args are those after the name. Keys inside a scope lambda, a nested hash or an extension block are not options of the association.
func associationOptions(src []byte, args []parser.Node) (options map[string]parser.Node, unknown bool) {
	options = make(map[string]parser.Node)
	found := false
	for i := len(args) - 1; i >= 0; i-- {
		var elements []parser.Node
		switch n := withoutParentheses(args[i]).(type) {
		case *parser.KeywordHashNode:
			elements = n.Elements
		case *parser.HashNode:
			elements = n.Elements
		case *parser.SplatNode, *parser.ForwardingArgumentsNode:
			unknown = true
			continue
		default:
			// A variable in the last place can be a hash of options as well as a scope.
			unknown = unknown || i == len(args)-1 && !isScope(src, n)
			continue
		}
		if found {
			continue
		}
		found = true
		for _, element := range elements {
			if assoc, ok := element.(*parser.AssocNode); ok {
				if key, ok := prism.SymbolValue(withoutParentheses(assoc.Key)); ok {
					options[key] = assoc.Value
					continue
				}
			}
			unknown = true // **options or a computed key
		}
	}
	return options, unknown
}

// isScope reports whether an argument is a scope and not a hash of options: a lambda, a proc or nil. Any other call can return a hash.
func isScope(src []byte, node parser.Node) bool {
	switch n := node.(type) {
	case *parser.LambdaNode, *parser.NilNode:
		return true
	case *parser.CallNode:
		switch {
		case n.Block == nil:
			return false
		case n.Receiver == nil:
			return n.Name == "lambda" || n.Name == "proc"
		}
		return n.Name == "new" && strings.TrimPrefix(prism.Slice(src, n.Receiver.GetLocation()), "::") == "Proc"
	}
	return false
}

// withoutParentheses returns the expression inside any parentheses around node. Parentheses with several expressions or none are kept.
func withoutParentheses(node parser.Node) parser.Node {
	for {
		parentheses, ok := node.(*parser.ParenthesesNode)
		if !ok {
			return node
		}
		body := prism.BlockStatements(parentheses.Body)
		if len(body) != 1 {
			return node
		}
		node = body[0]
	}
}

func (w *modelWalker) association(call *parser.CallNode, name string, args []parser.Node) Association {
	options, unknown := associationOptions(w.src, args)
	a := Association{
		Kind:           call.Name,
		Name:           name,
		Location:       prism.Locate(w.path, w.src, call.GetLocation()),
		Options:        make(map[string]any),
		UnknownOptions: unknown,
		Main:           w.callScope[call] == modelScope,
	}
	for _, option := range associationOptionNames {
		node, given := options[option]
		if !given {
			continue
		}
		if value, ok := literalValue(w.src, node); ok {
			a.Options[option] = value
		} else {
			a.DynamicOptions = append(a.DynamicOptions, option)
		}
	}
	return a
}

// associationDeclaration is an association call in any form, also one with a computed name.
type associationDeclaration struct {
	Association                        // the name is empty if it is computed
	raw         map[string]parser.Node // all visible options, also those that Association leaves out
	args        []parser.Node          // those after the name
}

// overridable reports whether options that are not visible in the source follow the given option, so that they can replace it, as in `class_name: "User", **opts`.
func (d associationDeclaration) overridable(option string) bool {
	for _, arg := range slices.Backward(d.args) {
		elements, isHash := hashElements(withoutParentheses(arg))
		if !isHash {
			return true
		}
		for _, element := range slices.Backward(elements) {
			assoc, ok := element.(*parser.AssocNode)
			if !ok {
				return true
			}
			switch key, ok := prism.SymbolValue(withoutParentheses(assoc.Key)); {
			case !ok:
				return true
			case key == option:
				return false
			}
		}
	}
	return true
}

// associationDeclaration reads an association call. It is not ok if the call has no arguments.
func (w *modelWalker) associationDeclaration(call *parser.CallNode) (associationDeclaration, bool) {
	args := prism.ArgNodes(call)
	if len(args) == 0 || !presentArgument(args[0]) {
		return associationDeclaration{}, false
	}
	name, _ := literalName(args[0])
	raw, _ := associationOptions(w.src, args[1:])
	return associationDeclaration{Association: w.association(call, name, args[1:]), raw: raw, args: args[1:]}, true
}

// literalValue returns the value of a literal that has an equivalent in JSON. A symbol becomes a string. An array or a hash counts only if everything in it does.
func literalValue(src []byte, node parser.Node) (any, bool) {
	switch n := withoutParentheses(node).(type) {
	case *parser.SymbolNode:
		return n.Unescaped.Value, true
	case *parser.StringNode:
		return n.Unescaped.Value, true
	case *parser.TrueNode:
		return true, true
	case *parser.FalseNode:
		return false, true
	case *parser.NilNode:
		return nil, true
	case *parser.IntegerNode:
		// Prism's own value is cut to 64 bits without an error.
		value, err := strconv.ParseInt(prism.Slice(src, n.Location), 0, 64)
		return value, err == nil
	case *parser.ArrayNode:
		values := make([]any, 0, len(n.Elements))
		for _, element := range n.Elements {
			value, ok := literalValue(src, element)
			if !ok {
				return nil, false
			}
			values = append(values, value)
		}
		return values, true
	case *parser.HashNode:
		values := make(map[string]any, len(n.Elements))
		for _, element := range n.Elements {
			assoc, ok := element.(*parser.AssocNode)
			if !ok {
				return nil, false
			}
			key, ok := literalValue(src, assoc.Key)
			name, isText := key.(string)
			if !ok || !isText {
				return nil, false
			}
			value, ok := literalValue(src, assoc.Value)
			if _, taken := values[name]; !ok || taken { // :a and "a" are different keys in Ruby
				return nil, false
			}
			values[name] = value
		}
		return values, true
	}
	return nil, false
}
