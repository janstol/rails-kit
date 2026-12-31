package concerns

import (
	"github.com/danielgatis/go-ruby-prism/parser"
	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

// Parse reads a concern .rb file, parses it with Prism, and returns its
// structural detail. Prism is error-tolerant: recoverable syntax errors are
// attached to the detail while whatever structure Prism could recover is
// still returned.
func Parse(filePath, relPath, concernType string) (*ConcernDetail, error) {
	p, err := astutil.ParseFile(filePath)
	if err != nil {
		return nil, err
	}

	d := &ConcernDetail{
		Path:      relPath,
		Type:      concernType,
		Locations: &Locations{},
	}
	d.ParseErrors = p.Diagnostics
	if p.Program == nil {
		return d, nil
	}

	module := topLevelModule(p.Program)
	if module == nil {
		return d, nil
	}
	d.Name = prism.Slice(p.Src, module.ConstantPath.GetLocation())

	w := concernWalker{Recorder: astutil.NewRecorder(p.Src, relPath), detail: d}
	w.walkModuleBody(prism.BlockStatements(module.Body))
	return d, nil
}

// topLevelModule returns the first *parser.ModuleNode among the program's
// top-level statements. A concern file with true nested-keyword modules
// ("module A; module B; ...; end; end") reports the outer module's name
// only, not "A::B" -- a known divergence from the regex scanner's behavior,
// decided per real-app occurrence rather than fixed unconditionally.
func topLevelModule(program *parser.ProgramNode) *parser.ModuleNode {
	if program.Statements == nil {
		return nil
	}
	for _, node := range program.Statements.Body {
		if m, ok := node.(*parser.ModuleNode); ok {
			return m
		}
	}
	return nil
}

type concernWalker struct {
	astutil.Recorder
	detail *ConcernDetail
}

// walkModuleBody scans a module's top-level statements for the constructs a
// concern file is built from: instance methods, an `included do` block, a
// `class_methods do` block, and a `class << self` singleton body. A nested
// module is walked transparently (its methods still count) so a concern
// wrapped in an extra namespace does not lose its content, even though the
// reported Name only reflects the outermost module.
func (w *concernWalker) walkModuleBody(nodes []parser.Node) {
	for _, node := range nodes {
		switch n := node.(type) {
		case *parser.ModuleNode:
			w.walkModuleBody(prism.BlockStatements(n.Body))
		case *parser.DefNode:
			if n.Receiver == nil {
				w.Add(&w.detail.Methods, &w.detail.Locations.Methods, n.Name, n)
				continue
			}
			if _, ok := n.Receiver.(*parser.SelfNode); ok && n.Name == "included" {
				w.walkLegacyIncludedHook(n)
			}
		case *parser.SingletonClassNode:
			if _, ok := n.Expression.(*parser.SelfNode); ok {
				w.addDefs(&w.detail.ClassMethods, &w.detail.Locations.ClassMethods, prism.BlockStatements(n.Body))
			}
		case *parser.CallNode:
			w.walkCall(n)
		}
	}
}

func (w *concernWalker) walkCall(n *parser.CallNode) {
	if n.Receiver != nil || n.Block == nil {
		return
	}
	block, ok := n.Block.(*parser.BlockNode)
	if !ok {
		return
	}
	switch n.Name {
	case "class_methods":
		w.detail.HasClassMethodsBlock = true
		w.addDefs(&w.detail.ClassMethods, &w.detail.Locations.ClassMethods, prism.BlockStatements(block.Body))
	case "included":
		w.detail.HasIncludedBlock = true
		w.addDefs(&w.detail.Methods, &w.detail.Locations.Methods, prism.BlockStatements(block.Body))
	}
}

// walkLegacyIncludedHook handles the pre-ActiveSupport::Concern idiom
// `def self.included(base); base.class_eval do ... end; end`, treating a
// `class_eval`/`instance_eval` block found in its body the same as an
// `included do...end` block: the defs nested inside are instance methods
// added to the includer, not methods of the hook itself.
func (w *concernWalker) walkLegacyIncludedHook(n *parser.DefNode) {
	for _, node := range prism.BlockStatements(n.Body) {
		call, ok := node.(*parser.CallNode)
		if !ok || call.Block == nil {
			continue
		}
		if call.Name != "class_eval" && call.Name != "instance_eval" {
			continue
		}
		block, ok := call.Block.(*parser.BlockNode)
		if !ok {
			continue
		}
		w.detail.HasIncludedBlock = true
		w.addDefs(&w.detail.Methods, &w.detail.Locations.Methods, prism.BlockStatements(block.Body))
		return
	}
}

// addDefs adds the names and locations of top-level, non-singleton def nodes
// among nodes, in source order.
func (w *concernWalker) addDefs(names *[]string, locations *[]source.Location, nodes []parser.Node) {
	for _, node := range nodes {
		if d, ok := node.(*parser.DefNode); ok && d.Receiver == nil {
			w.Add(names, locations, d.Name, d)
		}
	}
}
