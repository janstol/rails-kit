package prism

import (
	"path/filepath"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"
)

// railsMacros mirrors the Rails DSL macro allowlist previously maintained in
// skeleton.rb, so calls like has_many/validates/scope are tagged distinctly
// from arbitrary bare-receiver calls.
var railsMacros = map[string]bool{
	"belongs_to": true, "has_and_belongs_to_many": true, "has_many": true, "has_one": true,
	"validates": true, "validate": true, "validates_absence_of": true, "validates_acceptance_of": true,
	"validates_confirmation_of": true, "validates_exclusion_of": true, "validates_format_of": true,
	"validates_inclusion_of": true, "validates_length_of": true, "validates_numericality_of": true,
	"validates_presence_of": true, "validates_size_of": true, "validates_uniqueness_of": true,
	"scope": true, "before_validation": true, "after_validation": true, "before_create": true, "after_create": true, "after_create_commit": true,
	"before_update": true, "after_update": true, "after_update_commit": true, "before_save": true, "after_save": true, "after_save_commit": true,
	"before_destroy": true, "after_destroy": true, "after_destroy_commit": true,
	"after_initialize": true, "before_commit": true, "after_commit": true, "after_rollback": true, "after_touch": true,
	"after_find": true, "around_validation": true, "around_create": true, "around_update": true, "around_save": true,
	"around_destroy": true, "enum": true, "delegate": true,
}

// isSelfReceiver reports whether receiver is the bare `self` of a `def
// self.foo` singleton method declaration.
func isSelfReceiver(receiver parser.Node) bool {
	_, ok := receiver.(*parser.SelfNode)
	return ok
}

// container accumulates the structural children found while walking a body
// scope (a file, class, or module), before being flattened into the
// exported File/Class/Module structs.
type container struct {
	classes   []Class
	modules   []Module
	constants []Constant
	calls     []Call
	methods   []Method
	includes  []Call
	extends   []Call
	prepends  []Call
}

type astWalker struct {
	src []byte
}

func (w *astWalker) slice(loc parser.Location) string         { return Slice(w.src, loc) }
func (w *astWalker) lineRange(loc parser.Location) (int, int) { return LineRange(w.src, loc) }

func buildFile(path string, src []byte, result *parser.ParseResult) File {
	file := File{Path: filepath.ToSlash(path), Diagnostics: Diagnostics(src, result.Errors)}
	for _, e := range result.Errors {
		file.ParseErrors = append(file.ParseErrors, e.Message)
	}
	if result.Value != nil {
		w := &astWalker{src: src}
		var c container
		w.walkBody(w.bodyNodes(result.Value), &c)
		file.Classes = c.classes
		file.Modules = c.modules
		file.Constants = c.constants
		file.Calls = c.calls
		file.Methods = c.methods
	}
	return file
}

func (w *astWalker) walkBody(nodes []parser.Node, c *container) {
	overrides := NamedVisibility(nodes)
	addDef := func(def *parser.DefNode, visibility string) {
		singleton := isSelfReceiver(def.Receiver)
		if singleton {
			visibility = "public"
		} else if override, ok := overrides[def]; ok {
			visibility = override
		}
		c.methods = append(c.methods, w.methodEntry(def, visibility, singleton))
	}

	// Track the latest class definition by index because appending methods can reallocate the slice.
	classMethods := make(map[string]int)
	visibility := "public"
	for _, node := range nodes {
		start := len(c.methods)
		switch n := node.(type) {
		case *parser.ClassNode:
			c.classes = append(c.classes, w.buildClass(n))
		case *parser.ModuleNode:
			c.modules = append(c.modules, w.buildModule(n))
		case *parser.ConstantWriteNode:
			c.constants = append(c.constants, w.constantEntry(n))
		case *parser.DefNode:
			addDef(n, visibility)
		case *parser.CallNode:
			if IsVisibilityCall(n) {
				if len(ArgNodes(n)) == 0 && n.Block == nil {
					visibility = n.Name
					continue
				}
				if def := InlineDef(n); def != nil {
					addDef(def, n.Name)
					break
				}
			} else if classVis := classVisibility(n); classVis != "" {
				if def := InlineDef(n); def != nil {
					c.methods = append(c.methods, w.methodEntry(def, classVis, true))
					break
				}
				for _, name := range visibilityNames(n) {
					if i, ok := classMethods[name]; ok {
						c.methods[i].Visibility = classVis
					}
				}
			}
			switch {
			case n.Name == "include":
				c.includes = append(c.includes, w.callEntry(n, "include"))
			case n.Name == "extend":
				c.extends = append(c.extends, w.callEntry(n, "extend"))
			case n.Name == "prepend":
				c.prepends = append(c.prepends, w.callEntry(n, "prepend"))
			case railsMacros[n.Name]:
				c.calls = append(c.calls, w.callEntry(n, "rails_macro"))
			case n.Receiver == nil && !strings.HasSuffix(n.Name, "="):
				c.calls = append(c.calls, w.callEntry(n, "macro"))
			}
		case *parser.SingletonClassNode:
			w.walkSingletonBody(n, c)
		}
		for i := start; i < len(c.methods); i++ {
			if m := c.methods[i]; m.Singleton {
				classMethods[m.Name] = i
			}
		}
	}
}

// walkSingletonBody folds a `class << self` block into the enclosing scope:
// its statements are walked into the same container c that walkBody itself
// is filling, then every method appended by the walk is marked Singleton --
// so a nested class/module, an attr_accessor, an include, and so on are all
// recorded exactly as they would be if declared directly in the class body,
// with only methods gaining the class-method marker. A `class << obj` block
// naming anything other than `self` declares methods on some other object,
// not on the class being summarized, and is skipped entirely.
func (w *astWalker) walkSingletonBody(n *parser.SingletonClassNode, c *container) {
	if !isSelfReceiver(n.Expression) {
		return
	}
	start := len(c.methods)
	w.walkBody(w.bodyNodes(n), c)
	for i := start; i < len(c.methods); i++ {
		c.methods[i].Singleton = true
	}
}

func (w *astWalker) buildClass(n *parser.ClassNode) Class {
	start, end := w.lineRange(n.Location)
	class := Class{
		Name:      w.nameFor(n.ConstantPath),
		Parent:    w.nameFor(n.Superclass),
		StartLine: start,
		EndLine:   end,
	}
	var c container
	w.walkBody(w.bodyNodes(n), &c)
	class.Includes = c.includes
	class.Extends = c.extends
	class.Prepends = c.prepends
	class.Classes = c.classes
	class.Modules = c.modules
	class.Constants = c.constants
	class.Calls = c.calls
	class.Methods = c.methods
	return class
}

func (w *astWalker) buildModule(n *parser.ModuleNode) Module {
	start, end := w.lineRange(n.Location)
	module := Module{
		Name:      w.nameFor(n.ConstantPath),
		StartLine: start,
		EndLine:   end,
	}
	var c container
	w.walkBody(w.bodyNodes(n), &c)
	module.Includes = c.includes
	module.Extends = c.extends
	module.Prepends = c.prepends
	module.Classes = c.classes
	module.Modules = c.modules
	module.Constants = c.constants
	module.Calls = c.calls
	module.Methods = c.methods
	return module
}

func (w *astWalker) constantEntry(n *parser.ConstantWriteNode) Constant {
	start, end := w.lineRange(n.Location)
	return Constant{
		Name:      n.Name,
		Source:    w.slice(n.Location),
		StartLine: start,
		EndLine:   end,
	}
}

func (w *astWalker) methodEntry(n *parser.DefNode, visibility string, singleton bool) Method {
	start, end := w.lineRange(n.Location)
	params := ""
	if n.Parameters != nil {
		params = w.slice(n.Parameters.Location)
	}
	return Method{
		Name:       n.Name,
		Params:     params,
		Visibility: visibility,
		Singleton:  singleton,
		StartLine:  start,
		EndLine:    end,
	}
}

func (w *astWalker) callEntry(n *parser.CallNode, kind string) Call {
	start, end := w.lineRange(n.Location)
	return Call{
		Name:      n.Name,
		Kind:      kind,
		Args:      w.argSlices(n),
		Source:    w.callSource(n),
		StartLine: start,
		EndLine:   end,
	}
}

func (w *astWalker) argSlices(n *parser.CallNode) []string {
	if n.Arguments == nil {
		return nil
	}
	args := make([]string, len(n.Arguments.Arguments))
	for i, a := range n.Arguments.Arguments {
		args[i] = w.slice(a.GetLocation())
	}
	return args
}

// callSource returns the full call source, unless it has a block and spans
// multiple lines, in which case only the first line is kept so a call's
// block body doesn't bloat the compact "source" field.
func (w *astWalker) callSource(n *parser.CallNode) string {
	source := w.slice(n.Location)
	if n.Block == nil {
		return source
	}
	if idx := strings.IndexByte(source, '\n'); idx >= 0 {
		return strings.TrimRight(source[:idx], "\r")
	}
	return source
}

// bodyNodes returns the top-level statements of a scope, matching
// skeleton.rb's body_nodes: only a plain StatementsNode body is walked, so a
// class/module/singleton-class body wrapped in a BeginNode (e.g. one with a
// top-level rescue) yields no children, same as before. This also means a
// def, call, or const nested inside an `if`/`unless` is not seen -- a known,
// deliberate gap, not a bug to be rediscovered. Whether a conditionally
// defined method belongs in a summary is a modeling question, not a
// walk-order one.
func (w *astWalker) bodyNodes(n parser.Node) []parser.Node {
	switch v := n.(type) {
	case *parser.ProgramNode:
		if v.Statements == nil {
			return nil
		}
		return v.Statements.Body
	case *parser.ClassNode:
		if st, ok := v.Body.(*parser.StatementsNode); ok {
			return st.Body
		}
	case *parser.ModuleNode:
		if st, ok := v.Body.(*parser.StatementsNode); ok {
			return st.Body
		}
	case *parser.SingletonClassNode:
		if st, ok := v.Body.(*parser.StatementsNode); ok {
			return st.Body
		}
	}
	return nil
}

func (w *astWalker) nameFor(n parser.Node) string {
	if n == nil {
		return ""
	}
	return w.slice(n.GetLocation())
}
