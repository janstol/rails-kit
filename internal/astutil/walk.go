package astutil

import (
	"sort"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/prism"
)

// ClassBody holds the per-reader callbacks WalkClassBody dispatches to. A nil
// callback means that node kind is ignored.
type ClassBody struct {
	// Def receives every def in the body along with its final visibility
	// ("public"/"private"/"protected") and whether it declares a class
	// method -- `def self.foo`, or a def inside a `class << self` block.
	// Readers decide for themselves whether to filter on either.
	Def func(def *parser.DefNode, visibility string, singleton bool)
	// Call receives every receiverless class-level call.
	Call func(call *parser.CallNode)
	// Const receives class-level constant assignments (services only).
	Const func(n *parser.ConstantWriteNode)
	// SkipVisibilityCalls drops the `private :foo, :bar` symbol-list form
	// rather than forwarding it to Call. datagrids sets this so the form does
	// not leak into its Macros catch-all.
	SkipVisibilityCalls bool
}

// WalkClassBody scans a class's or module's top-level statements, tracking
// `private`/`protected`/`public` visibility switches (bare, inline and named forms) and dispatching each
// def, receiverless call, and constant assignment to body's callbacks. A
// `class << self` block is descended into, its defs forwarded with
// singleton=true and its calls/consts forwarded as class-level declarations;
// a `class << obj` block naming anything other than `self` is skipped, since
// it declares methods on some other object, not on the class being
// summarized.
//
// A def, call, or const nested inside an `if`/`unless`/`begin` is not seen --
// conditional or rescue-wrapped declarations are a known, deliberate gap.
// Whether a conditionally defined method belongs in a summary is a modeling
// question, not a walk-order bug.
func WalkClassBody(nodes []parser.Node, body ClassBody) {
	walkStatements(nodes, body, prism.ResolveMethods(nodes))
}

func walkStatements(nodes []parser.Node, body ClassBody, methods map[*parser.DefNode]prism.MethodInfo) {
	dispatchDef := func(def *parser.DefNode) {
		if body.Def != nil {
			body.Def(def, methods[def].Visibility, methods[def].Singleton)
		}
	}
	for _, node := range nodes {
		switch n := node.(type) {
		case *parser.ConstantWriteNode:
			if body.Const != nil {
				body.Const(n)
			}
		case *parser.CallNode:
			if n.Receiver != nil {
				continue
			}
			visibilityCall := prism.IsVisibilityCall(n)
			if visibilityCall && len(prism.ArgNodes(n)) == 0 && n.Block == nil {
				continue
			}
			if visibilityCall || prism.IsClassVisibilityCall(n) {
				if def := prism.InlineDef(n); def != nil {
					dispatchDef(def)
					continue
				}
			}
			if visibilityCall && body.SkipVisibilityCalls {
				continue
			}
			if body.Call != nil {
				body.Call(n)
			}
		case *parser.DefNode:
			dispatchDef(n)
		case *parser.SingletonClassNode:
			if _, self := n.Expression.(*parser.SelfNode); self {
				walkStatements(prism.BlockStatements(n.Body), body, methods)
			}
		}
	}
}

// CollectCalls walks node's subtree and returns every CallNode matching, in
// source order. Used to find declarations that can appear anywhere inside a
// method body rather than only as its sole statement.
func CollectCalls(node parser.Node, match func(*parser.CallNode) bool) []*parser.CallNode {
	var calls []*parser.CallNode
	var walk func(parser.Node)
	walk = func(n parser.Node) {
		if n == nil {
			return
		}
		if call, ok := n.(*parser.CallNode); ok && match(call) {
			calls = append(calls, call)
		}
		for _, child := range n.CompactChildNodes() {
			walk(child)
		}
	}
	walk(node)
	sort.SliceStable(calls, func(i, j int) bool {
		return calls[i].GetLocation().StartOffset < calls[j].GetLocation().StartOffset
	})
	return calls
}
