package controllers

import (
	"fmt"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"
	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
)

var filterMacros = map[string]bool{
	"before_action": true, "after_action": true, "around_action": true,
	"skip_before_action": true, "skip_after_action": true, "skip_around_action": true,
}

var skippedConcernPrefixes = []string{
	"ActionController", "AbstractController", "ActiveSupport",
}

// Parse reads a controller file, parses it with Prism, and returns its
// structural summary. Prism is error-tolerant: recoverable syntax errors are
// attached to the summary while whatever structure Prism could recover is
// still returned.
func Parse(controllerPath, railsRoot, controllersPath string) (*Summary, error) {
	p, err := astutil.ParseFile(controllerPath)
	if err != nil {
		return nil, err
	}

	s := &Summary{}
	s.RelPath, s.ClassName = astutil.SummaryPath(controllerPath, railsRoot, controllersPath)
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

	w := controllerWalker{Recorder: astutil.NewRecorder(p.Src, s.RelPath), summary: s, latest: make(map[string]*parser.DefNode)}
	astutil.WalkClassBody(prism.BlockStatements(class.Body), astutil.ClassBody{
		Def:  w.handleDef,
		Call: w.handleCall,
	})
	// Only the last definition of each action survives, in the order those definitions appear.
	for _, def := range w.publicDefs {
		if w.latest[def.Name] == def {
			w.Add(&s.Actions, &s.Locations.Actions, "  "+def.Name, def)
		}
	}
	return s, nil
}

type controllerWalker struct {
	astutil.Recorder
	summary    *Summary
	latest     map[string]*parser.DefNode
	publicDefs []*parser.DefNode
}

func (w *controllerWalker) handleDef(def *parser.DefNode, visibility string, singleton bool) {
	if !singleton && def.Receiver == nil {
		w.latest[def.Name] = def
		if visibility == "public" {
			w.publicDefs = append(w.publicDefs, def)
		}
	}
	w.collectStrongParams(def)
}

func (w *controllerWalker) handleCall(call *parser.CallNode) {
	if call.Receiver != nil {
		return
	}
	args := prism.ArgNodes(call)
	switch {
	case call.Name == "include":
		w.handleInclude(call, args)
	case filterMacros[call.Name]:
		w.handleFilter(call, args)
	case call.Name == "rescue_from":
		w.handleRescueFrom(call, args)
	case call.Name == "helper_method":
		w.handleHelperMethod(call, args)
	case call.Name == "layout":
		w.handleLayout(call, args)
	case call.Name == "respond_to" && call.Block == nil:
		w.handleRespondTo(call, args)
	}
}

func (w *controllerWalker) handleInclude(call *parser.CallNode, args []parser.Node) {
	for _, name := range astutil.IncludedConcerns(w.Src, args, skippedConcernPrefixes) {
		w.Add(&w.summary.Concerns, &w.summary.Locations.Concerns, "  "+name, call)
	}
}

func (w *controllerWalker) handleFilter(call *parser.CallNode, args []parser.Node) {
	var names []string
	var opts []string
	hasBlock := call.Block != nil
	for _, arg := range args {
		if name, ok := prism.SymbolValue(arg); ok {
			names = append(names, ":"+name)
			continue
		}
		if assocs := prism.KeywordAssocs(arg); len(assocs) > 0 {
			opts = append(opts, filterOptions(w.Src, assocs)...)
		}
	}
	entry := "  " + call.Name
	if len(names) > 0 {
		entry += " " + strings.Join(names, ", ")
	} else if hasBlock {
		entry += " (block)"
	}
	if len(opts) > 0 {
		entry += ", " + strings.Join(opts, ", ")
	}
	w.Add(&w.summary.Filters, &w.summary.Locations.Filters, entry, call)
}

// filterOptions extracts only:/except:/if:/unless: from a filter's trailing
// keyword hash, always in that order regardless of source order, so entries
// are deterministic.
func filterOptions(src []byte, assocs []*parser.AssocNode) []string {
	byKey := astutil.AssocsBySymbolKey(assocs)
	var opts []string
	for _, key := range []string{"only", "except"} {
		if value, ok := byKey[key]; ok {
			opts = append(opts, key+": "+actionListValue(src, value))
		}
	}
	for _, key := range []string{"if", "unless"} {
		if value, ok := byKey[key]; ok {
			opts = append(opts, key+": "+conditionValue(src, value))
		}
	}
	return opts
}

func actionListValue(src []byte, node parser.Node) string {
	if name, ok := prism.SymbolValue(node); ok {
		return ":" + name
	}
	if arr, ok := node.(*parser.ArrayNode); ok {
		var names []string
		for _, el := range arr.Elements {
			if name, ok := prism.SymbolValue(el); ok {
				names = append(names, ":"+name)
			}
		}
		if len(names) > 0 {
			return "[" + strings.Join(names, ", ") + "]"
		}
	}
	return astutil.JoinedSource(src, node.GetLocation())
}

func conditionValue(src []byte, node parser.Node) string {
	if name, ok := prism.SymbolValue(node); ok {
		return ":" + name
	}
	return astutil.JoinedSource(src, node.GetLocation())
}

func (w *controllerWalker) handleRescueFrom(call *parser.CallNode, args []parser.Node) {
	if len(args) == 0 {
		return
	}
	var classes []string
	var withTarget string
	for _, arg := range args {
		if assocs := prism.KeywordAssocs(arg); len(assocs) > 0 {
			for _, assoc := range assocs {
				if key, ok := prism.SymbolValue(assoc.Key); ok && key == "with" {
					if name, ok := prism.SymbolValue(assoc.Value); ok {
						withTarget = name
					}
				}
			}
			continue
		}
		if name := astutil.ConstantName(w.Src, arg); name != "" {
			classes = append(classes, name)
		}
	}
	if len(classes) == 0 {
		return
	}
	entry := "  rescue_from " + strings.Join(classes, ", ")
	if withTarget != "" {
		entry += ", with: :" + withTarget
	} else if call.Block != nil {
		entry += " (block)"
	}
	w.Add(&w.summary.RescueFrom, &w.summary.Locations.RescueFrom, entry, call)
}

func (w *controllerWalker) handleHelperMethod(call *parser.CallNode, args []parser.Node) {
	for _, arg := range args {
		if name, ok := prism.SymbolValue(arg); ok {
			w.Add(&w.summary.HelperMethods, &w.summary.Locations.HelperMethods, "  "+name, call)
		}
	}
}

func (w *controllerWalker) handleLayout(call *parser.CallNode, args []parser.Node) {
	if value := astutil.LayoutValue(w.Src, args); value != "" {
		w.summary.Layout = value
		w.summary.Locations.Layout = w.At(call)
	}
}

func (w *controllerWalker) handleRespondTo(call *parser.CallNode, args []parser.Node) {
	var names []string
	for _, arg := range args {
		if name, ok := prism.SymbolValue(arg); ok {
			names = append(names, name)
		}
	}
	for _, n := range names {
		w.Add(&w.summary.RespondTo, &w.summary.Locations.RespondTo, "  "+n, call)
	}
}

// collectStrongParams finds every `params.require(:x).permit(...)` chain
// reachable anywhere in def's body -- not just as its sole statement -- and
// reports it against def's name, in source order.
func (w *controllerWalker) collectStrongParams(def *parser.DefNode) {
	calls := astutil.CollectCalls(def.Body, func(call *parser.CallNode) bool {
		_, ok := requirePermitKey(call)
		return ok
	})
	for _, call := range calls {
		key, _ := requirePermitKey(call)
		permitArgs := ""
		if call.Arguments != nil {
			permitArgs = astutil.JoinedSource(w.Src, call.Arguments.GetLocation())
		}
		entry := fmt.Sprintf("  %s: params.require(:%s).permit(%s)", def.Name, key, permitArgs)
		w.Add(&w.summary.StrongParams, &w.summary.Locations.StrongParams, entry, call)
	}
}

// requirePermitKey reports whether call is a `params.require(:key).permit(...)`
// chain, and if so, the required key.
func requirePermitKey(call *parser.CallNode) (string, bool) {
	if call.Name != "permit" {
		return "", false
	}
	requireCall, ok := call.Receiver.(*parser.CallNode)
	if !ok || requireCall.Name != "require" {
		return "", false
	}
	paramsCall, ok := requireCall.Receiver.(*parser.CallNode)
	if !ok || paramsCall.Name != "params" || paramsCall.Receiver != nil {
		return "", false
	}
	requireArgs := prism.ArgNodes(requireCall)
	if len(requireArgs) != 1 {
		return "", false
	}
	return prism.SymbolValue(requireArgs[0])
}
