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
	overrides := namedVisibility(nodes)
	dispatchDef := func(def *parser.DefNode, visibility string) {
		if body.Def == nil {
			return
		}
		if override, ok := overrides[def]; ok {
			visibility = override
		}
		body.Def(def, visibility, isSelfReceiver(def.Receiver))
	}

	visibility := "public"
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
			if isVisibilityCall(n) {
				if len(prism.ArgNodes(n)) == 0 && n.Block == nil {
					visibility = n.Name
					continue
				}
				if def := inlineDef(n); def != nil {
					dispatchDef(def, n.Name)
					continue
				}
				if body.SkipVisibilityCalls {
					continue
				}
			}
			if body.Call != nil {
				body.Call(n)
			}
		case *parser.DefNode:
			dispatchDef(n, visibility)
		case *parser.SingletonClassNode:
			walkSingletonBody(n, body)
		}
	}
}

func isVisibilityCall(call *parser.CallNode) bool {
	return call.Receiver == nil && (call.Name == "private" || call.Name == "protected" || call.Name == "public")
}

func inlineDef(call *parser.CallNode) *parser.DefNode {
	if args := prism.ArgNodes(call); len(args) == 1 {
		def, _ := args[0].(*parser.DefNode)
		return def
	}
	return nil
}

// visibilityNames reads literal symbols and strings. Ruby accepts a single array argument, while a splat can expand among other names.
func visibilityNames(call *parser.CallNode) []string {
	var names []string
	add := func(node parser.Node) {
		if name, ok := prism.SymbolValue(node); ok {
			names = append(names, name)
		} else if name, ok := prism.StringValue(node); ok {
			names = append(names, name)
		}
	}
	args := prism.ArgNodes(call)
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

// namedVisibility binds each literal name to the definition in effect at the call site. Keying overrides by node keeps later redefinitions independent.
func namedVisibility(nodes []parser.Node) map[*parser.DefNode]string {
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
			if !isVisibilityCall(n) {
				continue
			}
			if def := inlineDef(n); def != nil {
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

// isSelfReceiver reports whether receiver is the bare `self` of a `def
// self.foo` singleton method declaration.
func isSelfReceiver(receiver parser.Node) bool {
	_, ok := receiver.(*parser.SelfNode)
	return ok
}

// walkSingletonBody handles a `class << self` (or `class << obj`) block found
// inside a class/module body. A block naming anything but `self` declares
// methods on some other object, not on the class being summarized, and is
// skipped entirely.
//
// The block's own statements are walked by recursing into WalkClassBody, with
// only the Def callback wrapped to force singleton=true -- Call and Const are
// passed straight through, so a call or constant assignment inside the block
// is forwarded exactly as it would be at the enclosing level (an
// attr_accessor there really is a class-level attribute). Recursing, rather
// than inlining a second loop here, means private/protected/public inside the
// block is tracked in its own local `visibility` and cannot leak back out to
// the enclosing body, the `private def foo` single-method form keeps working,
// and a nested `class << self` needs no extra code.
func walkSingletonBody(n *parser.SingletonClassNode, body ClassBody) {
	if !isSelfReceiver(n.Expression) {
		return
	}
	WalkClassBody(prism.BlockStatements(n.Body), ClassBody{
		Def: func(def *parser.DefNode, visibility string, _ bool) {
			if body.Def != nil {
				body.Def(def, visibility, true)
			}
		},
		Call:                body.Call,
		Const:               body.Const,
		SkipVisibilityCalls: body.SkipVisibilityCalls,
	})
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
