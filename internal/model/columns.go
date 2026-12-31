package model

import (
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

// ColumnReader reads what models declare about their own table. It uses one Prism parser and reads each file only once, so it suits many models.
type ColumnReader struct {
	constants *constants
	railsRoot string
	cfg       config.Config
	hints     map[*sourceFile]columnHints
}

// ClassKind says what the main class or module of a model file is.
type ClassKind string

const (
	ClassRecord   ClassKind = "record"   // descends from ActiveRecord::Base
	ClassAbstract ClassKind = "abstract" // an Active Record class without a table
	ClassModule   ClassKind = "module"
	ClassPlain    ClassKind = "plain"   // a class that is not an Active Record model
	ClassUnknown  ClassKind = "unknown" // see ColumnModel.Unknown
)

// ColumnModel holds the declarations of a model that need a column in its table, and what is known about that table.
type ColumnModel struct {
	Summary  *Summary
	Location source.Location // the first line of the class
	Class    string          // full name as written, or "" if there is no class statement
	Kind     ClassKind
	Unknown  string // why the kind is ClassUnknown

	Declarations []ColumnDeclaration // from the model itself, without nested classes, parents and concerns

	// ConcreteParent is set if a parent class has a table of its own, so that Rails uses that one (single-table inheritance). AbstractParent is set if the direct parent has none.
	ConcreteParent bool
	AbstractParent bool

	// TableUnknown says why the table can't be determined, or is empty. TableDoubts are reasons why the table or its attributes can differ from what the project files show.
	TableUnknown string
	TableDoubts  []string

	// Attributes are the names that the model, its parents or its concerns define as an attribute or a method. They can work without a column.
	Attributes map[string]bool
	Files      []File // every file that was read, the model first
}

// ColumnDeclaration is a belongs_to or one attribute of an enum.
type ColumnDeclaration struct {
	Macro    string // belongs_to or enum
	Name     string // empty if it is computed
	Location source.Location
	Unknown  string // why its columns can't be read from the source, or empty

	Association *Association // set for a belongs_to with a name
	ForeignType string       // type column of a polymorphic belongs_to, or empty if it is computed
}

// NewColumnReader returns a reader that has to be closed after use.
func NewColumnReader(railsRoot string, cfg config.Config) (*ColumnReader, error) {
	c, err := newConstants(railsRoot, cfg)
	if err != nil {
		return nil, err
	}
	return &ColumnReader{constants: c, railsRoot: railsRoot, cfg: cfg, hints: map[*sourceFile]columnHints{}}, nil
}

// Close releases the parser.
func (r *ColumnReader) Close() { r.constants.close() }

// WalkParents is the function WalkParents with the files that r has already read.
func (r *ColumnReader) WalkParents(modelPath string, visit func(Parent) bool) (*Unresolved, error) {
	_, unresolved, err := r.constants.walkParents(modelPath, r.railsRoot, r.cfg.ModelsPath, visit)
	return unresolved, err
}

// Read reads the model file at modelPath.
func (r *ColumnReader) Read(modelPath string) (*ColumnModel, error) {
	f, err := r.constants.inherited(modelPath, r.railsRoot, r.cfg.ModelsPath)
	if err != nil {
		return nil, err
	}
	summary, file := f.result.Model, f.model.file
	m := &ColumnModel{
		Summary:    summary,
		Location:   source.Location{Path: summary.RelPath, StartLine: 1},
		Class:      f.model.name,
		Attributes: map[string]bool{},
		Files:      f.result.Files,
	}
	if len(f.model.definitions) == 0 {
		m.Kind, m.Unknown = ClassUnknown, "the file has no class statement for "+summary.ClassName
		return m, nil
	}
	src, main := file.parsed.Src, f.model.definitions
	m.Location.StartLine = prism.LineAt(src, main[0].node.GetLocation().StartOffset)
	if isModule(main[0]) {
		m.Kind = ClassModule
		return m, nil
	}

	w := newModelWalker(file.parsed, &Summary{RelPath: summary.RelPath})
	nodes := w.gather(file.parsed.Program, summary.ClassName, main, nil)
	indirect := indirectCalls(file.parsed.Program)
	m.Declarations = w.columnDeclarations(nodes, indirect)

	chain, end := f.parents()
	m.classify(chain, end)
	m.AbstractParent = len(chain) > 1 && isAbstract(chain[1])
	m.ConcreteParent = slices.ContainsFunc(chain[1:], func(c constant) bool { return !isAbstract(c) })
	m.TableUnknown = r.tableUnknown(f, chain, nodes, indirect)
	m.addDoubts(f.result, r.railsRoot)
	for _, read := range r.constants.read {
		hints := r.hintsOf(read)
		for name := range hints.attributes {
			m.Attributes[name] = true
		}
		if hints.tableNaming != "" && summary.TableName == "" {
			m.TableDoubts = append(m.TableDoubts, "the project sets "+hints.tableNaming)
		}
	}
	return m, nil
}

// classify sets the kind from the parent classes and the parent at which they end, see follower.parents.
func (m *ColumnModel) classify(chain []constant, end *Unresolved) {
	last := chain[len(chain)-1]
	d := superclassDefinition(last.definitions)
	isConstant := false
	parent := ""
	if d != nil {
		var segments []string
		segments, _, isConstant = constantPath(d.superclass)
		parent = strings.Join(segments, "::")
	}
	switch {
	case parent == "ActiveRecord::Base", end != nil && end.Reason == ReasonNotFound && parent == "ApplicationRecord":
		m.Kind = ClassRecord
	case end != nil && isConstant:
		m.Kind, m.Unknown = ClassUnknown, "its parent class "+end.Name+" could not be followed ("+reasonTexts[end.Reason]+")"
	case len(m.Declarations) == 0:
		m.Kind = ClassPlain
	default:
		m.Kind, m.Unknown = ClassUnknown, "its superclass does not show that it is an Active Record model"
	}
	if isAbstract(chain[0]) {
		m.Kind, m.Unknown = ClassAbstract, ""
	}
}

// isAbstract reports whether an Active Record class says that it has no table. ApplicationRecord never has one.
func isAbstract(c constant) bool {
	if c.name == "ApplicationRecord" {
		return true
	}
	for _, d := range c.definitions {
		for _, node := range classBodyNodes(c.file.parsed.Src, d.name, slices.Concat(d.nesting, []string{d.name}), "", d.body) {
			call, ok := node.(*parser.CallNode)
			if !ok {
				continue
			}
			_, onSelf := call.Receiver.(*parser.SelfNode)
			args := prism.ArgNodes(call)
			if call.Name == "primary_abstract_class" && call.Receiver == nil || onSelf && call.Name == "abstract_class=" && len(args) == 1 && isTrue(args[0]) {
				return true
			}
		}
	}
	return false
}

func (r *ColumnReader) tableUnknown(f *follower, chain []constant, nodes []parser.Node, indirect map[*parser.CallNode]string) string {
	for _, class := range chain {
		if name := r.hintsOf(class.file).database; name != "" && class.name != "ApplicationRecord" {
			return class.name + " uses " + name + ", so its table can be in another database"
		}
	}
	for _, node := range nodes {
		if call, ok := node.(*parser.CallNode); ok && call.Name == "table_name=" && indirect[call] != "" {
			return "table_name is set " + indirect[call]
		}
	}
	summary := f.result.Model
	if summary.TableName != "" {
		return ""
	}
	for _, s := range f.result.Sources {
		if s.Kind == KindConcern && (s.Summary.TableName != "" || s.Summary.TableNameDynamic) {
			return "the concern " + s.Summary.ClassName + " sets table_name"
		}
	}
	if !strings.EqualFold(lastSegment(f.model.name), lastSegment(summary.ClassName)) {
		return "the file defines " + f.model.name + " instead of " + summary.ClassName
	}
	return ""
}

func lastSegment(name string) string { return name[strings.LastIndex(name, ":")+1:] }

func (m *ColumnModel) addDoubts(in *Inherited, railsRoot string) {
	for _, u := range in.Unresolved {
		if u.Kind == KindConcern {
			m.TableDoubts = append(m.TableDoubts, u.ReferencedBy+" includes "+u.Name+", which could not be followed")
		}
	}
	for _, file := range in.Files[1:] {
		if len(file.ParseErrors) > 0 {
			m.TableDoubts = append(m.TableDoubts, source.RelPath(railsRoot, file.Path)+" has a syntax error")
		}
	}
}

// columnHints are declarations in a file that change which table or columns a model needs.
type columnHints struct {
	attributes  map[string]bool
	tableNaming string // a setting such as table_name_prefix
	database    string // connects_to or establish_connection
}

// hintsOf looks at the whole file, also at nested classes. That can only make a check more careful.
func (r *ColumnReader) hintsOf(file *sourceFile) columnHints {
	if hints, ok := r.hints[file]; ok {
		return hints
	}
	hints := columnHints{attributes: map[string]bool{}}
	add := func(nodes []parser.Node) {
		for _, node := range nodes {
			if name, ok := literalName(node); ok {
				hints.attributes[name] = true
			}
		}
	}
	setting := func(name string) {
		switch name = strings.TrimSuffix(name, "="); name {
		case "table_name_prefix", "table_name_suffix", "pluralize_table_names":
			hints.tableNaming = name
		}
	}
	var walk func(node parser.Node)
	walk = func(node parser.Node) {
		if node == nil {
			return
		}
		switch n := node.(type) {
		case *parser.DefNode:
			if n.Receiver == nil {
				hints.attributes[strings.TrimSuffix(n.Name, "=")] = true
			}
			setting(n.Name)
		case *parser.CallNode:
			args := prism.ArgNodes(n)
			switch n.Name {
			case "attribute", "alias_attribute":
				add(args[:min(1, len(args))])
			case "attr_accessor", "attr_reader", "attr_writer":
				add(args)
			case "connects_to", "establish_connection":
				hints.database = n.Name
			case "table_name_prefix=", "table_name_suffix=", "pluralize_table_names=":
				setting(n.Name)
			}
		}
		for _, child := range node.CompactChildNodes() {
			walk(child)
		}
	}
	if file.parsed.Program != nil {
		walk(file.parsed.Program)
	}
	r.hints[file] = hints
	return hints
}

// literalName returns the text of a symbol or a plain string.
func literalName(node parser.Node) (string, bool) {
	node = withoutParentheses(node)
	if name, ok := prism.SymbolValue(node); ok {
		return name, true
	}
	return prism.StringValue(node)
}

// indirectCalls returns the calls that don't simply run in the body of their class, with the reason: a condition, a method, or a block such as that of with_options, which can add options.
func indirectCalls(program *parser.ProgramNode) map[*parser.CallNode]string {
	indirect := map[*parser.CallNode]string{}
	var walk func(node parser.Node, reason string)
	walk = func(node parser.Node, reason string) {
		switch n := node.(type) {
		case nil:
			return
		case *parser.ClassNode, *parser.ModuleNode:
			reason = ""
		case *parser.DefNode:
			reason = "inside a method"
		case *parser.LambdaNode:
			reason = "inside a lambda"
		case *parser.IfNode, *parser.UnlessNode, *parser.CaseNode, *parser.CaseMatchNode, *parser.AndNode, *parser.OrNode,
			*parser.RescueNode, *parser.RescueModifierNode:
			reason = "conditionally"
		case *parser.WhileNode, *parser.UntilNode, *parser.ForNode:
			reason = "in a loop"
		case *parser.CallNode:
			if reason != "" {
				indirect[n] = reason
			}
			if block, ok := n.Block.(*parser.BlockNode); ok && !isEval(n) {
				for _, child := range n.CompactChildNodes() {
					if child != parser.Node(block) {
						walk(child, reason)
					}
				}
				walk(block, "in the block of "+n.Name)
				return
			}
		}
		for _, child := range node.CompactChildNodes() {
			walk(child, reason)
		}
	}
	walk(program, "")
	return indirect
}

// enumOptions are the options of the older form `enum status: [...], _prefix: true`, which are not attributes.
var enumOptions = map[string]bool{"_prefix": true, "_suffix": true, "_scopes": true, "_default": true, "_instance_methods": true}

// columnDeclarations returns the belongs_to and enum declarations of the model in source order. If a name is declared again, only the last one counts, as in Rails.
func (w *modelWalker) columnDeclarations(nodes []parser.Node, indirect map[*parser.CallNode]string) []ColumnDeclaration {
	var found []ColumnDeclaration
	for _, node := range nodes {
		call, ok := node.(*parser.CallNode)
		if !ok || w.callScope[call] != modelScope || call.Name != "belongs_to" && call.Name != "enum" {
			continue
		}
		reason := indirect[call]
		switch call.Receiver.(type) {
		case nil, *parser.SelfNode:
		case *parser.LocalVariableReadNode: // with_options(...) do |assoc|
			if reason == "" {
				reason = "on a variable"
			}
		default:
			continue
		}
		if reason != "" {
			reason = "it is declared " + reason
		}
		declarations := w.enumDeclarations(call)
		if call.Name == "belongs_to" {
			declarations = []ColumnDeclaration{w.belongsToDeclaration(call)}
		}
		for _, d := range declarations {
			d.Macro = call.Name
			d.Location = prism.Locate(w.path, w.src, call.GetLocation())
			if d.Unknown == "" {
				d.Unknown = reason
			}
			found = append(found, d)
		}
	}
	slices.SortStableFunc(found, func(a, b ColumnDeclaration) int { return a.Location.StartLine - b.Location.StartLine })

	var last []ColumnDeclaration
	for i, d := range found {
		if d.Name == "" || !slices.ContainsFunc(found[i+1:], func(later ColumnDeclaration) bool { return later.Macro == d.Macro && later.Name == d.Name }) {
			last = append(last, d)
		}
	}
	return last
}

func (w *modelWalker) belongsToDeclaration(call *parser.CallNode) ColumnDeclaration {
	args := prism.ArgNodes(call)
	if len(args) == 0 {
		return ColumnDeclaration{Unknown: "it has no name"}
	}
	name, ok := literalName(args[0])
	if !ok {
		return ColumnDeclaration{Unknown: "its name is computed"}
	}
	association := w.association(call, name, args[1:])
	d := ColumnDeclaration{Name: name, Association: &association, ForeignType: name + "_type"}
	options, unknown := associationOptions(w.src, args[1:])
	if unknown {
		d.Unknown = "it has options that are not visible in the source"
	} else if _, ok := options["query_constraints"]; ok {
		d.Unknown = "it uses query_constraints"
	}
	if node, ok := options["foreign_type"]; ok {
		d.ForeignType, _ = literalName(node)
	}
	return d
}

func (w *modelWalker) enumDeclarations(call *parser.CallNode) []ColumnDeclaration {
	args := prism.ArgNodes(call)
	if len(args) == 0 {
		return []ColumnDeclaration{{Unknown: "it has no name"}}
	}
	if name, ok := literalName(args[0]); ok {
		return []ColumnDeclaration{{Name: name}}
	}
	computed := ColumnDeclaration{Unknown: "its name is computed"}
	elements, isHash := hashElements(withoutParentheses(args[0]))
	if !isHash {
		return []ColumnDeclaration{computed}
	}
	var found []ColumnDeclaration
	for _, element := range elements {
		if assoc, ok := element.(*parser.AssocNode); ok {
			if name, ok := literalName(assoc.Key); ok {
				if !enumOptions[name] {
					found = append(found, ColumnDeclaration{Name: name})
				}
				continue
			}
		}
		found = append(found, computed)
	}
	return found
}

func hashElements(node parser.Node) ([]parser.Node, bool) {
	switch n := node.(type) {
	case *parser.KeywordHashNode:
		return n.Elements, true
	case *parser.HashNode:
		return n.Elements, true
	}
	return nil, false
}
