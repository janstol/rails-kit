package model

import (
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
	"github.com/janstol/rails-kit/internal/term"
)

// Inherited is a model together with its parent classes and included concerns.
type Inherited struct {
	Model      *Summary
	Sources    []Source     // the model's concerns, its parent, the parent's concerns and so on
	Unresolved []Unresolved // in the same order
	Files      []File       // every file that was read, the model first
}

// SourceKind says how a model gets the declarations of a Source.
type SourceKind string

const (
	KindConcern SourceKind = "concern"
	KindParent  SourceKind = "parent"
)

// Source is a parent class or an included concern. Its summary has only what the source declares on the model.
type Source struct {
	Kind       SourceKind
	IncludedBy []string // classes and modules that include a concern
	Summary    *Summary
}

// Unresolved is a parent class or an included module that was not followed.
type Unresolved struct {
	Kind         SourceKind
	Name         string // as written
	ReferencedBy string
	Reason       Reason
}

// File is a file with its syntax errors.
type File struct {
	Path        string
	ParseErrors []ParseDiagnostic
}

// railsNamespaces hold the constants of Rails and Ruby at which a search ends without a note.
var railsNamespaces = map[string]bool{
	"ActiveRecord": true, "ActiveModel": true, "ActiveSupport": true, "Comparable": true, "Enumerable": true, "Object": true, "BasicObject": true,
}

// ParseInherited is Parse that also follows the parent classes and included concerns that are in the project.
func ParseInherited(modelPath, railsRoot string, cfg config.Config) (*Inherited, error) {
	c, err := newConstants(railsRoot, cfg)
	if err != nil {
		return nil, err
	}
	defer c.close()

	f, err := c.inherited(modelPath, railsRoot, cfg.ModelsPath)
	if err != nil {
		return nil, err
	}
	return f.result, nil
}

// inherited returns a follower with the result of ParseInherited. Its model has no definitions if the file has no class or module statement for it.
func (c *constants) inherited(modelPath, railsRoot, modelsPath string) (*follower, error) {
	c.read = nil
	file := c.load(modelPath)
	if file.err != nil {
		return nil, file.err
	}
	f := &follower{
		constants: c,
		railsRoot: railsRoot,
		result:    &Inherited{Model: summarize(file.parsed, modelPath, railsRoot, modelsPath)},
		model:     constant{file: file},
		concerns:  map[string]*Source{},
	}
	if file.parsed.Program != nil {
		if main := mainDefinitions(file.parsed.Src, file.parsed.Program, f.result.Model.ClassName); len(main) > 0 {
			f.follow(constant{name: main[0].name, file: file, definitions: main})
		}
	}
	for _, file := range c.read {
		f.result.Files = append(f.result.Files, File{Path: file.path, ParseErrors: file.parsed.Diagnostics})
	}
	return f, nil
}

type follower struct {
	constants *constants
	railsRoot string
	result    *Inherited
	model     constant
	concerns  map[string]*Source // by name
}

// level is what one class of the parent chain adds to the result.
type level struct {
	sources    []*Source
	unresolved []Unresolved
}

func (f *follower) follow(model constant) {
	f.model = model
	if isModule(model.definitions[0]) {
		f.concerns[model.name] = &Source{} // a concern that includes itself
	}
	chain, end := f.parents()

	// Rails applies a concern at the topmost class that includes it, so start there.
	levels := make([]level, len(chain))
	for i := len(chain) - 1; i >= 0; i-- {
		var ancestors []string
		for _, class := range chain[i+1:] {
			ancestors = append(ancestors, class.name)
		}
		if i > 0 && chain[i].file != model.file { // the model already lists everything in its file
			levels[i].sources = append(levels[i].sources, &Source{Kind: KindParent, Summary: f.summary(chain[i])})
		}
		f.followIncludes(chain[i], ancestors, &levels[i])
	}
	if end != nil {
		last := &levels[len(levels)-1]
		last.unresolved = append(last.unresolved, *end)
	}
	for _, l := range levels {
		for _, s := range l.sources {
			f.result.Sources = append(f.result.Sources, *s)
		}
		f.result.Unresolved = append(f.result.Unresolved, l.unresolved...)
	}
}

// parents returns the model and its parent classes, and the parent at which the chain ends if it was not followed.
func (f *follower) parents() ([]constant, *Unresolved) {
	chain := []constant{f.model}
	for {
		class := chain[len(chain)-1]
		ref, parent, reason := f.constants.superclass(class)
		if ref == nil {
			return chain, nil
		}
		if reason == "" && slices.ContainsFunc(chain, func(c constant) bool { return c.name == parent.name }) {
			reason = ReasonCycle
		}
		if reason != "" {
			return chain, f.unresolved(KindParent, *ref, class, reason)
		}
		chain = append(chain, parent)
	}
}

// unresolved returns the note about a reference that was not followed, or nil if it is a part of Rails.
func (f *follower) unresolved(kind SourceKind, ref reference, from constant, reason Reason) *Unresolved {
	if segments, _, ok := constantPath(ref.node); ok && reason == ReasonNotFound && railsNamespaces[segments[0]] {
		return nil
	}
	return &Unresolved{Kind: kind, Name: astutil.IncludedModule(ref.file.parsed.Src, ref.node), ReferencedBy: f.displayName(from), Reason: reason}
}

// displayName returns the name shown for a constant. For the model it is the one in the title, which comes from the path.
func (f *follower) displayName(c constant) string {
	if c.name == f.model.name {
		return f.result.Model.ClassName
	}
	return c.name
}

// followIncludes adds the concerns that from includes to l, each one followed by the concerns it includes itself.
func (f *follower) followIncludes(from constant, ancestors []string, l *level) {
	for _, ref := range includes(from) {
		module, reason := f.constants.resolve(ref, "", ancestors, isModule)
		if reason != "" {
			if u := f.unresolved(KindConcern, ref, from, reason); u != nil && !slices.Contains(l.unresolved, *u) {
				l.unresolved = append(l.unresolved, *u)
			}
			continue
		}
		s, visited := f.concerns[module.name]
		if !visited {
			s = &Source{Kind: KindConcern}
			f.concerns[module.name] = s
			if module.file != f.model.file {
				s.Summary = f.summary(module)
				l.sources = append(l.sources, s)
			}
		}
		if name := f.displayName(from); !slices.Contains(s.IncludedBy, name) {
			s.IncludedBy = append(s.IncludedBy, name)
		}
		if !visited {
			f.followIncludes(module, nil, l)
		}
	}
}

// includes returns every argument of the include calls that c runs on the model.
func includes(c constant) []reference {
	var refs []reference
	allowed := declarationCalls(c.file.parsed.Src, c.file.parsed.Program)
	for _, d := range c.definitions {
		nesting := slices.Concat(d.nesting, []string{d.name})
		for _, node := range declarationNodes(c, d) {
			call, ok := node.(*parser.CallNode)
			if !ok || call.Name != "include" || !allowed[call] {
				continue
			}
			for _, arg := range prism.ArgNodes(call) {
				if presentArgument(arg) {
					refs = append(refs, reference{node: arg, file: c.file, nesting: nesting, offset: call.Location.StartOffset})
				}
			}
		}
	}
	return refs
}

// summary returns what a parent class or a concern declares on the model.
func (f *follower) summary(c constant) *Summary {
	src := c.file.parsed.Src
	s := &Summary{ClassName: c.name, ParentClass: parentClass(src, c.definitions), RelPath: source.RelPath(f.railsRoot, c.file.path)}
	w := newModelWalker(c.file.parsed, s)
	var nodes []parser.Node
	for _, d := range c.definitions {
		nodes = append(nodes, declarationNodes(c, d)...)
	}
	w.handle(c.file.parsed.Program, nodes)
	for _, d := range c.definitions {
		w.collectMethods(d.body)
	}
	return s
}

// declarationNodes returns the calls and methods that d, one of the definitions of c, evaluates in the class of the model, in source order. For a class that is its body. For a module it is the blocks run by the included hook, and in a concern also the include calls in its body.
func declarationNodes(c constant, d definition) []parser.Node {
	src := c.file.parsed.Src
	if isClass(d) {
		return classBodyNodes(src, d.name, slices.Concat(d.nesting, []string{d.name}), "", d.body)
	}
	concern := slices.ContainsFunc(c.definitions, func(d definition) bool { return extendsConcern(src, d.body) })
	var nodes []parser.Node
	walkModuleBody(d.body, func(node parser.Node) {
		switch n := node.(type) {
		case *parser.DefNode:
			if _, onSelf := n.Receiver.(*parser.SelfNode); onSelf && n.Name == "included" {
				for _, block := range classEvalBlocks(n.Body) {
					nodes = append(nodes, classBodyNodes(src, "", nil, hookBase(n), block)...)
				}
			}
		case *parser.CallNode:
			block, hasBlock := n.Block.(*parser.BlockNode)
			if n.Receiver == nil && n.Name == "included" && hasBlock {
				base, _ := includedBlockBase(n)
				nodes = append(nodes, classBodyNodes(src, "", nil, base, block.Body)...)
			} else if n.Name == "include" && concern {
				nodes = append(nodes, n)
			}
		}
	})
	return nodes
}

// walkModuleBody calls visit for the calls and methods directly in the body of a module, also inside an if.
func walkModuleBody(node parser.Node, visit func(parser.Node)) {
	switch node.(type) {
	case nil, *parser.ClassNode, *parser.ModuleNode, *parser.SingletonClassNode:
		return
	case *parser.CallNode, *parser.DefNode:
		visit(node)
		return
	}
	for _, child := range node.CompactChildNodes() {
		walkModuleBody(child, visit)
	}
}

func extendsConcern(src []byte, body parser.Node) bool {
	found := false
	walkModuleBody(body, func(node parser.Node) {
		if call, ok := node.(*parser.CallNode); ok && call.Receiver == nil && call.Name == "extend" {
			for _, arg := range prism.ArgNodes(call) {
				found = found || strings.TrimPrefix(prism.Slice(src, arg.GetLocation()), "::") == "ActiveSupport::Concern"
			}
		}
	})
	return found
}

// classEvalBlocks returns the bodies of blocks such as `base.class_eval do` in the body of a method.
func classEvalBlocks(node parser.Node) []parser.Node {
	if node == nil {
		return nil
	}
	if call, ok := node.(*parser.CallNode); ok && isEval(call) {
		_, onVariable := call.Receiver.(*parser.LocalVariableReadNode)
		if block, ok := call.Block.(*parser.BlockNode); ok && onVariable {
			return []parser.Node{block.Body}
		}
	}
	var blocks []parser.Node
	for _, child := range node.CompactChildNodes() {
		blocks = append(blocks, classEvalBlocks(child)...)
	}
	return blocks
}

// classBodyNodes returns the calls and table_name getters in the body of a class in source order, including eval blocks inside methods but excluding nested classes, also those from Class.new, and modules. The same goes for blocks run in another class, see evalScope for name, nesting and base. An include in `class << self` is left out, because it doesn't add the module to the class itself.
func classBodyNodes(src []byte, name string, nesting []string, base string, body parser.Node) []parser.Node {
	var nodes []parser.Node
	var collect func(node parser.Node, scope tableScope, inMethod bool)
	collect = func(node parser.Node, scope tableScope, inMethod bool) {
		switch n := node.(type) {
		case nil, *parser.ClassNode, *parser.ModuleNode:
			return
		case *parser.DefNode:
			if !inMethod && scope.tableGetter(n) {
				nodes = append(nodes, n)
			}
			inMethod = true
		case *parser.SingletonClassNode:
			scope = scope.singleton(n)
		case *parser.CallNode:
			if isClassNew(src, n) {
				return
			}
			if scope = evalScope(n, []string{name}, nesting, base, scope); scope == otherScope && n.Receiver != nil && isEval(n) {
				return
			}
			if isEval(n) {
				inMethod = false
			}
			if !inMethod && (scope == modelScope || (n.Name != "include" && n.Name != "table_name=")) {
				nodes = append(nodes, n)
			}
		}
		for _, child := range node.CompactChildNodes() {
			collect(child, scope, inMethod)
		}
	}
	collect(body, modelScope, false)
	slices.SortStableFunc(nodes, func(a, b parser.Node) int { return a.GetLocation().StartOffset - b.GetLocation().StartOffset })
	return nodes
}

// FormatInherited renders the model like Format, then every source in the same way, and then what was not followed. With locations it is like FormatWithLocations.
func FormatInherited(in *Inherited, locations bool, st term.Styler) string {
	format := Format
	if locations {
		format = FormatWithLocations
	}
	var sb strings.Builder
	sb.WriteString(format(in.Model, st))
	for _, s := range in.Sources {
		summary := *s.Summary
		if s.Kind == KindConcern {
			summary.ClassName += ", included by " + strings.Join(s.IncludedBy, ", ")
		}
		sb.WriteString(format(&summary, st))
		if !summary.hasDeclarations() && (!locations || len(summary.Methods) == 0) {
			sb.WriteString("  (no declarations)\n\n")
		}
	}
	if len(in.Unresolved) == 0 {
		return sb.String()
	}
	sb.WriteString(st.Bold("Not followed:") + "\n")
	for _, u := range in.Unresolved {
		relation := ", included by "
		if u.Kind == KindParent {
			relation = ", parent of "
		}
		sb.WriteString("  " + u.Name + relation + u.ReferencedBy + ": " + reasonTexts[u.Reason] + "\n")
	}
	sb.WriteString("\n")
	return sb.String()
}

var reasonTexts = map[Reason]string{
	ReasonNotFound:   "not found in the project",
	ReasonDynamic:    "defined dynamically",
	ReasonCycle:      "already in the chain of parent classes",
	ReasonUnreadable: "the file can't be read",
}

func (s *Summary) hasDeclarations() bool {
	return s.TableName != "" || len(s.Concerns)+len(s.Assocs)+len(s.Valids)+len(s.Scopes)+len(s.Callbacks)+len(s.Enums)+len(s.Delegates) > 0
}
