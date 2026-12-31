package validators

import (
	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
)

// Parse reads a validator file, parses it with Prism, and returns its
// structural summary. Prism is error-tolerant: recoverable syntax errors are
// attached to the summary while whatever structure Prism could recover is
// still returned.
func Parse(validatorPath, railsRoot, validatorsPath string) (*Summary, error) {
	p, err := astutil.ParseFile(validatorPath)
	if err != nil {
		return nil, err
	}

	s := &Summary{}
	s.RelPath, s.ClassName = astutil.SummaryPath(validatorPath, railsRoot, validatorsPath)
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

	w := validatorWalker{Recorder: astutil.NewRecorder(p.Src, s.RelPath), summary: s}
	astutil.WalkClassBody(prism.BlockStatements(body), astutil.ClassBody{
		Def:                 w.handleDef,
		Call:                w.handleCall,
		Const:               w.handleConstant,
		SkipVisibilityCalls: true,
	})
	return s, nil
}

type validatorWalker struct {
	astutil.Recorder
	summary *Summary
}

// handleDef collects an instance method (`def foo`, Receiver nil) only when
// it is public, and a class method (`def self.foo`, or a def inside a
// `class << self` block) regardless of visibility. Every collected method is
// rendered as a signature -- validate/validate_each's parameters are part of
// what distinguishes an EachValidator from a Validator, same reasoning as
// helpers, decorators, formers, and presenters.
func (w *validatorWalker) handleDef(def *parser.DefNode, visibility string, singleton bool) {
	if singleton {
		w.Add(&w.summary.Methods, &w.summary.Locations.Methods, "  "+astutil.Signature(w.Src, def), def)
		return
	}
	if def.Receiver == nil && visibility == "public" {
		w.Add(&w.summary.Methods, &w.summary.Locations.Methods, "  "+astutil.Signature(w.Src, def), def)
	}
}

// handleCall reports `include`d concerns separately and every other
// class-level call (validates, attr_reader, delegate, and anything a custom
// validator implementation makes) as a Macros catch-all. SkipVisibilityCalls
// keeps bare private/protected/public switches and the `private :a, :b`
// symbol-list form from leaking into Macros as noise.
func (w *validatorWalker) handleCall(call *parser.CallNode) {
	if call.Receiver != nil {
		return
	}
	switch call.Name {
	case "include":
		w.handleInclude(call, prism.ArgNodes(call))
	default:
		w.Add(&w.summary.Macros, &w.summary.Locations.Macros, w.renderCall(call), call)
	}
}

// handleInclude reports every included module. No framework prefix to
// filter, same reasoning as services, helpers, decorators, formers, and
// presenters.
func (w *validatorWalker) handleInclude(call *parser.CallNode, args []parser.Node) {
	for _, name := range astutil.IncludedConcerns(w.Src, args, nil) {
		w.Add(&w.summary.Concerns, &w.summary.Locations.Concerns, "  "+name, call)
	}
}

// handleConstant renders a class-level constant assignment as
// `  NAME = value`, collapsing any whitespace in the value expression. This
// is where a validator's actual rule usually lives -- a format regexp or an
// allowed-value list.
func (w *validatorWalker) handleConstant(n *parser.ConstantWriteNode) {
	if n.Value == nil {
		return
	}
	w.Add(&w.summary.Constants, &w.summary.Locations.Constants, "  "+n.Name+" = "+astutil.JoinedSource(w.Src, n.Value.GetLocation()), n)
}

// renderCall renders a class-level call as `  name args` with whitespace
// collapsed, appending ` (block)` for a real block literal (`do…end` / `{…}`).
// A block-pass (`&:sym` / `&expr`) is carried on call.Block as a
// BlockArgumentNode, separate from the ArgumentsNode location, so it is folded
// into the rendered argument list rather than noted as a block.
func (w *validatorWalker) renderCall(call *parser.CallNode) string {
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
