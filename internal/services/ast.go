package services

import (
	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
)

// Parse reads a service file, parses it with Prism, and returns its structural
// summary. Prism is error-tolerant: recoverable syntax errors are attached to
// the summary while whatever structure Prism could recover is still returned.
func Parse(servicePath, railsRoot, servicesPath string) (*Summary, error) {
	p, err := astutil.ParseFile(servicePath)
	if err != nil {
		return nil, err
	}

	s := &Summary{}
	s.RelPath, s.ClassName = astutil.SummaryPath(servicePath, railsRoot, servicesPath)
	s.ParseErrors = p.Diagnostics
	if p.Program == nil {
		return s, nil
	}

	class, module := astutil.TopLevelClassOrModule(p.Program)
	if class == nil && module == nil {
		return s, nil
	}

	var body parser.Node
	if class != nil {
		s.Kind = "class"
		if class.Superclass != nil {
			s.ParentClass = prism.Slice(p.Src, class.Superclass.GetLocation())
		}
		body = class.Body
	} else {
		s.Kind = "module"
		body = module.Body
	}

	w := serviceWalker{Recorder: astutil.NewRecorder(p.Src, s.RelPath), summary: s}
	astutil.WalkClassBody(prism.BlockStatements(body), astutil.ClassBody{
		Def:   w.handleDef,
		Call:  w.handleCall,
		Const: w.handleConstant,
	})
	return s, nil
}

type serviceWalker struct {
	astutil.Recorder
	summary *Summary
}

// handleDef collects an instance method (`def foo`, Receiver nil) only when it
// is public, and a class method (`def self.foo`, or a def inside a
// `class << self` block) regardless of visibility.
func (w *serviceWalker) handleDef(def *parser.DefNode, visibility string, singleton bool) {
	if singleton {
		w.handleSingletonDef(def)
		return
	}
	if def.Receiver == nil && visibility == "public" {
		w.Add(&w.summary.Methods, &w.summary.Locations.Methods, "  "+def.Name, def)
	}
}

// handleSingletonDef collects a `def self.foo` method. Singleton-method
// visibility is unconventional and rare, so these are collected regardless of
// the surrounding visibility switch.
func (w *serviceWalker) handleSingletonDef(def *parser.DefNode) {
	w.Add(&w.summary.Methods, &w.summary.Locations.Methods, "  "+def.Name, def)
}

func (w *serviceWalker) handleCall(call *parser.CallNode) {
	if call.Receiver != nil {
		return
	}
	args := prism.ArgNodes(call)
	switch call.Name {
	case "include":
		w.handleInclude(call, args)
	}
}

// handleInclude reports every included module. Services have no framework base
// (unlike ActionController/ActiveJob), so no prefix is filtered out.
func (w *serviceWalker) handleInclude(call *parser.CallNode, args []parser.Node) {
	for _, name := range astutil.IncludedConcerns(w.Src, args, nil) {
		w.Add(&w.summary.Concerns, &w.summary.Locations.Concerns, "  "+name, call)
	}
}

// handleConstant renders a class-level constant assignment as
// `  NAME = value`, collapsing any whitespace in the value expression.
func (w *serviceWalker) handleConstant(n *parser.ConstantWriteNode) {
	if n.Value == nil {
		return
	}
	w.Add(&w.summary.Constants, &w.summary.Locations.Constants, "  "+n.Name+" = "+astutil.JoinedSource(w.Src, n.Value.GetLocation()), n)
}
