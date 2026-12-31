package datagrids

import (
	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
)

// Parse reads a datagrid file, parses it with Prism, and returns its structural
// summary. Prism is error-tolerant: recoverable syntax errors are attached to
// the summary while whatever structure Prism could recover is still returned.
func Parse(datagridPath, railsRoot, datagridsPath string) (*Summary, error) {
	p, err := astutil.ParseFile(datagridPath)
	if err != nil {
		return nil, err
	}

	s := &Summary{}
	s.RelPath, s.ClassName = astutil.SummaryPath(datagridPath, railsRoot, datagridsPath)
	s.ParseErrors = p.Diagnostics
	if p.Program == nil {
		return s, nil
	}

	class := astutil.TopLevelClass(p.Program)
	if class == nil {
		return s, nil
	}
	if class.Superclass != nil {
		s.ParentClass = prism.Slice(p.Src, class.Superclass.GetLocation())
	}

	w := datagridWalker{Recorder: astutil.NewRecorder(p.Src, s.RelPath), summary: s}
	astutil.WalkClassBody(prism.BlockStatements(class.Body), astutil.ClassBody{
		Def:                 w.handleDef,
		Call:                w.handleCall,
		SkipVisibilityCalls: true,
	})
	return s, nil
}

type datagridWalker struct {
	astutil.Recorder
	summary *Summary
}

// handleDef collects an instance method (`def foo`, Receiver nil) only when it
// is public, and a class method (`def self.foo`, or a def inside a
// `class << self` block) regardless of visibility.
func (w *datagridWalker) handleDef(def *parser.DefNode, visibility string, singleton bool) {
	if singleton {
		w.Add(&w.summary.Methods, &w.summary.Locations.Methods, "  "+def.Name, def)
		return
	}
	if def.Receiver == nil && visibility == "public" {
		w.Add(&w.summary.Methods, &w.summary.Locations.Methods, "  "+def.Name, def)
	}
}

func (w *datagridWalker) handleCall(call *parser.CallNode) {
	if call.Receiver != nil {
		return
	}
	switch call.Name {
	case "include":
		w.handleInclude(call, prism.ArgNodes(call))
	case "filter":
		w.Add(&w.summary.Filters, &w.summary.Locations.Filters, w.renderCall(call), call)
	case "column":
		w.Add(&w.summary.Columns, &w.summary.Locations.Columns, w.renderCall(call), call)
	case "decorate":
		if block, ok := call.Block.(*parser.BlockNode); ok {
			w.summary.Decorate = w.decorateValue(block)
			w.summary.Locations.Decorate = w.At(call)
			return
		}
		w.Add(&w.summary.Macros, &w.summary.Locations.Macros, w.renderCall(call), call)
	case "scope":
		if _, ok := call.Block.(*parser.BlockNode); ok {
			w.summary.Scope = "(block)"
			w.summary.Locations.Scope = w.At(call)
			return
		}
		w.Add(&w.summary.Macros, &w.summary.Locations.Macros, w.renderCall(call), call)
	default:
		w.Add(&w.summary.Macros, &w.summary.Locations.Macros, w.renderCall(call), call)
	}
}

// handleInclude reports every included module. Datagrids have no framework base
// to suppress (unlike controllers' ActionController/ActiveSupport prefixes), so
// no prefix is filtered out.
func (w *datagridWalker) handleInclude(call *parser.CallNode, args []parser.Node) {
	for _, name := range astutil.IncludedConcerns(w.Src, args, nil) {
		w.Add(&w.summary.Concerns, &w.summary.Locations.Concerns, "  "+name, call)
	}
}

// renderCall renders a class-level call as `  name args` with whitespace
// collapsed, appending ` (block)` for a real block literal (`do…end` / `{…}`).
// A block-pass (`&:sym` / `&expr`) is carried on call.Block as a
// BlockArgumentNode, separate from the ArgumentsNode location, so it is folded
// into the rendered argument list rather than noted as a block.
func (w *datagridWalker) renderCall(call *parser.CallNode) string {
	entry := "  " + call.Name
	argSrc := ""
	if call.Arguments != nil {
		argSrc = astutil.JoinedSource(w.Src, call.Arguments.GetLocation())
	}
	if bp, ok := call.Block.(*parser.BlockArgumentNode); ok {
		passSrc := astutil.JoinedSource(w.Src, bp.GetLocation())
		if argSrc == "" {
			argSrc = passSrc
		} else {
			argSrc += ", " + passSrc
		}
	}
	if argSrc != "" {
		entry += " " + argSrc
	}
	if _, ok := call.Block.(*parser.BlockNode); ok {
		entry += " (block)"
	}
	return entry
}

// decorateValue extracts the decorator class from a `decorate { X }` block body
// when it is a single constant (e.g. `ExampleDecorator`); otherwise it falls
// back to "(block)".
func (w *datagridWalker) decorateValue(block *parser.BlockNode) string {
	stmts := prism.BlockStatements(block.Body)
	if len(stmts) == 1 {
		if name := astutil.ConstantName(w.Src, stmts[0]); name != "" {
			return name
		}
	}
	return "(block)"
}
