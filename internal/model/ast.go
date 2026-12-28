package model

import (
	"bytes"
	"slices"
	"sort"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"
	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

var associationNames = map[string]bool{
	"has_many": true, "has_one": true, "belongs_to": true, "has_and_belongs_to_many": true,
}

var callbackNames = map[string]bool{
	"before_validation": true, "after_validation": true,
	"before_create": true, "after_create_commit": true, "after_create": true,
	"before_update": true, "after_update_commit": true, "after_update": true,
	"before_save": true, "after_save_commit": true, "after_save": true,
	"before_destroy": true, "after_destroy_commit": true, "after_destroy": true,
	"after_initialize": true, "before_commit": true, "after_commit": true,
	"after_rollback": true, "after_touch": true, "after_find": true,
}

var skippedConcernPrefixes = []string{
	"ActiveModel", "ActiveRecord", "ActiveSupport", "Devise", "Comparable", "Enumerable",
}

// Parse reads a model file, parses it with Prism, and returns its structural summary.
// Prism is error-tolerant: recoverable syntax errors are attached to the summary while
// whatever structure Prism could recover is still returned.
func Parse(modelPath, railsRoot, modelsPath string) (*Summary, error) {
	p, err := astutil.ParseFile(modelPath)
	if err != nil {
		return nil, err
	}
	return summarize(p, modelPath, railsRoot, modelsPath), nil
}

func summarize(p *astutil.Parsed, modelPath, railsRoot, modelsPath string) *Summary {
	s := &Summary{}
	s.RelPath, s.ClassName = astutil.SummaryPath(modelPath, railsRoot, modelsPath)
	s.ParseErrors = p.Diagnostics
	if p.Program == nil {
		return s
	}

	w := newModelWalker(p.Src, s)
	main := mainDefinitions(p.Src, p.Program, s.ClassName)
	w.walk(p.Program, s.ClassName, main, assignedClasses(p.Src, assignedConstants(p.Src, p.Program), s.ClassName))
	s.ParentClass = parentClass(p.Src, main)
	for _, definition := range main {
		w.collectMethods(definition.body)
	}
	return s
}

// definition is one class or module statement.
type definition struct {
	name       string      // full name, including the enclosing class and module statements
	nesting    []string    // full names of the enclosing statements, outermost first; `class Admin::Order` is one statement
	node       parser.Node // *parser.ClassNode or *parser.ModuleNode
	superclass parser.Node // nil for a module or a class without one
	body       parser.Node
}

// mainDefinitions returns the statements that define the class or module the file is about, in source order. There are several if it is opened more than once. It is the one called className, which comes from the path, so case is ignored to allow for acronyms such as API. If there is none, it is the one found by astutil.TopLevelClassOrModule, unless the class is assigned as in `Order = Class.new(Base) do`. That has no statement, so the result is empty.
func mainDefinitions(src []byte, program *parser.ProgramNode, className string) []definition {
	all := definitions(src, program)
	name := ""
	for _, d := range all {
		if strings.EqualFold(d.name, className) {
			name = d.name
			break
		}
	}
	if name == "" && len(assignedClasses(src, assignedConstants(src, program), className)) == 0 {
		class, module := astutil.TopLevelClassOrModule(program)
		for _, d := range all {
			if class != nil && d.node == parser.Node(class) || module != nil && d.node == parser.Node(module) {
				name = d.name
				break
			}
		}
	}
	var main []definition
	for _, d := range all {
		if name != "" && d.name == name {
			main = append(main, d)
		}
	}
	return main
}

// assignedClasses returns the Class.new calls assigned to the constant called name. As in mainDefinitions, case is ignored.
func assignedClasses(src []byte, assigned map[string][]parser.Node, name string) []parser.Node {
	var classes []parser.Node
	for constant, values := range assigned {
		if !strings.EqualFold(constant, name) {
			continue
		}
		for _, value := range values {
			if class := newClass(src, value); class != nil {
				classes = append(classes, class)
			}
		}
	}
	return classes
}

// newClass returns the Class.new call that node starts with, as in `Class.new(Base).tap do`, or nil.
func newClass(src []byte, node parser.Node) parser.Node {
	for {
		call, ok := node.(*parser.CallNode)
		if !ok {
			return nil
		}
		if isClassNew(src, call) {
			return call
		}
		node = call.Receiver
	}
}

// definitions returns every class and module statement in the file.
func definitions(src []byte, program *parser.ProgramNode) []definition {
	var all []definition
	var collect func(node parser.Node, nesting []string)
	collect = func(node parser.Node, nesting []string) {
		if node == nil {
			return
		}
		d := definition{node: node, nesting: nesting}
		var constant parser.Node
		switch n := node.(type) {
		case *parser.ClassNode:
			constant, d.superclass, d.body = n.ConstantPath, n.Superclass, n.Body
		case *parser.ModuleNode:
			constant, d.body = n.ConstantPath, n.Body
		}
		if constant != nil {
			d.name = nestedName(nesting, prism.Slice(src, constant.GetLocation()))
			nesting = append(nesting[:len(nesting):len(nesting)], d.name)
			all = append(all, d)
		}
		for _, child := range node.CompactChildNodes() {
			collect(child, nesting)
		}
	}
	collect(program, nil)
	return all
}

// nestedName returns the full name of a constant that is defined as name inside the statements in nesting.
func nestedName(nesting []string, name string) string {
	name, topLevel := strings.CutPrefix(name, "::")
	if len(nesting) > 0 && nesting[len(nesting)-1] != "" && !topLevel { // the name is empty after a syntax error
		name = nesting[len(nesting)-1] + "::" + name
	}
	return name
}

// superclassDefinition returns the first of the definitions that has a superclass, which is the one that counts in Ruby, or nil.
func superclassDefinition(definitions []definition) *definition {
	for i := range definitions {
		if definitions[i].superclass != nil {
			return &definitions[i]
		}
	}
	return nil
}

// parentClass returns the superclass as written. It is empty if the superclass is not a constant, such as Struct.new(:a).
func parentClass(src []byte, main []definition) string {
	if d := superclassDefinition(main); d != nil {
		if parent := prism.Slice(src, d.superclass.GetLocation()); legacyConstantPath(parent) {
			return parent
		}
	}
	return ""
}

type modelWalker struct {
	src       []byte
	path      string // path in locations
	summary   *Summary
	seenLines map[int]bool
	nested    map[*parser.CallNode]bool // calls that gather found outside the main definitions
}

func newModelWalker(src []byte, s *Summary) modelWalker {
	return modelWalker{src: src, path: s.RelPath, summary: s, seenLines: make(map[int]bool), nested: make(map[*parser.CallNode]bool)}
}

// add appends entry to list and the lines of node to locations, so that both stay in step.
func (w *modelWalker) add(list *[]string, locations *[]source.Location, entry string, node parser.Node) {
	*list = append(*list, "  "+entry)
	*locations = append(*locations, prism.Locate(w.path, w.src, node.GetLocation()))
}

// collectMethods adds the public instance methods and all class methods declared in the body of a class or module.
func (w *modelWalker) collectMethods(body parser.Node) {
	astutil.WalkClassBody(prism.BlockStatements(body), astutil.ClassBody{
		Def: func(def *parser.DefNode, visibility string, singleton bool) {
			if singleton || def.Receiver == nil && visibility == "public" {
				w.add(&w.summary.Methods, &w.summary.Locations.Methods, astutil.Signature(w.src, def), def)
			}
		},
	})
}

// tableScope tracks what self refers to for table declarations, independently of macro collection.
type tableScope int

const (
	modelScope tableScope = iota
	modelSingleton
	otherScope
)

func (scope tableScope) singleton(n *parser.SingletonClassNode) tableScope {
	if _, self := n.Expression.(*parser.SelfNode); self && scope == modelScope {
		return modelSingleton
	}
	return otherScope
}

func (scope tableScope) tableGetter(def *parser.DefNode) bool {
	_, self := def.Receiver.(*parser.SelfNode)
	return def.Name == "table_name" && (scope == modelScope && self || scope == modelSingleton && def.Receiver == nil)
}

// walk adds the declarations below root to the summary, see gather.
func (w *modelWalker) walk(root parser.Node, name string, main []definition, assigned []parser.Node) {
	w.handle(w.gather(root, name, main, assigned))
}

// gather returns the nodes below root that can be declarations, also those in nested classes. Only the table name has to come from the model itself, because there is just one. The model is what the main definitions and the assigned Class.new calls contain. Without either, it is any class that is not inside another one. The name is the expected one of the model.
func (w *modelWalker) gather(root parser.Node, name string, main []definition, assigned []parser.Node) []parser.Node {
	known := len(main)+len(assigned) > 0
	scopeOf := func(node parser.Node) tableScope {
		if slices.ContainsFunc(main, func(d definition) bool { return d.node == node }) || slices.Contains(assigned, node) {
			return modelScope
		}
		return otherScope
	}
	// If no assigned constant has the name of the model, Class.new is the model itself only at the top level or directly in a plain module, as in `module Admin; Order = Class.new(Base) do`. Deeper down or in a concern it is another class.
	concern := slices.ContainsFunc(main, func(d definition) bool { return extendsConcern(w.src, d.body) })
	names := []string{name}
	if len(main) > 0 {
		names = append(names, main[0].name) // differs if no definition has the expected name
	}
	var nodes []parser.Node
	var collect func(node parser.Node, inMethod, inClass, inCall bool, nesting []string, base string, scope tableScope)
	collect = func(node parser.Node, inMethod, inClass, inCall bool, nesting []string, base string, scope tableScope) {
		if node == nil {
			return
		}
		switch n := node.(type) {
		case *parser.ClassNode:
			nodes = append(nodes, n)
			if known {
				scope = scopeOf(n)
			} else if inClass || inMethod || inCall {
				scope = otherScope
			}
			inClass = true
			nesting = append(nesting[:len(nesting):len(nesting)], nestedName(nesting, prism.Slice(w.src, n.ConstantPath.GetLocation())))
		case *parser.ModuleNode:
			if known {
				inClass, scope = false, scopeOf(n)
			}
			nesting = append(nesting[:len(nesting):len(nesting)], nestedName(nesting, prism.Slice(w.src, n.ConstantPath.GetLocation())))
		case *parser.SingletonClassNode:
			scope = scope.singleton(n)
		case *parser.CallNode:
			if isClassNew(w.src, n) && (len(assigned) > 0 || inClass || inMethod || inCall || concern) {
				scope = scopeOf(n)
			}
			scope = evalScope(n, names, nesting, base, scope)
			if (scope != modelScope || inMethod) && n.Name == "table_name=" {
				break
			}
			// Calls without parentheses inside methods are still collected, as the old regex parser did.
			if !inMethod || !parenthesized(n) {
				nodes = append(nodes, n)
				w.nested[n] = scope != modelScope
			}
			// Older concerns declare macros in base.class_eval inside def self.included, which is class context again.
			if n.Name == "class_eval" {
				inMethod = false
			}
			if includedBase, ok := includedBlockBase(n); ok {
				base = includedBase
			}
			// `Order = Class.new(Base).tap do |klass|` passes the model to the block.
			if n.Name == "tap" && slices.Contains(assigned, newClass(w.src, n)) {
				base, scope = blockParameter(n), modelScope
			}
			inCall = true
		case *parser.DefNode:
			if !inMethod && scope.tableGetter(n) {
				nodes = append(nodes, n)
			}
			inMethod = true
			base = hookBase(n)
		}
		for _, child := range node.CompactChildNodes() {
			collect(child, inMethod, inClass, inCall, nesting, base, scope)
		}
	}
	scope := modelScope
	if known {
		scope = scopeOf(root)
	}
	collect(root, false, false, false, nil, "", scope)
	return nodes
}

// isClassNew reports whether call is Class.new, whose block is the body of another class.
func isClassNew(src []byte, call *parser.CallNode) bool {
	return call.Name == "new" && call.Receiver != nil && strings.TrimPrefix(prism.Slice(src, call.Receiver.GetLocation()), "::") == "Class"
}

// isEval reports whether call runs its block with its receiver as self, as class_eval does, also in the form `send(:class_eval)`.
func isEval(call *parser.CallNode) bool {
	name := call.Name
	if args := prism.ArgNodes(call); len(args) > 0 && (name == "send" || name == "public_send" || name == "__send__") {
		name, _ = prism.SymbolValue(args[0])
	}
	switch name {
	case "class_eval", "class_exec", "module_eval", "module_exec", "instance_eval", "instance_exec":
		return true
	}
	return false
}

// evalScope returns the scope inside the block of call, which differs from the surrounding scope if the block runs in another class, as in `Other.class_eval do`. The model has one of the names, nesting has the full names of the enclosing statements, and base is the variable that holds the model in an included hook. A receiver that can't be resolved counts as another class.
func evalScope(call *parser.CallNode, names []string, nesting []string, base string, scope tableScope) tableScope {
	if !isEval(call) {
		return scope
	}
	switch receiver := call.Receiver.(type) {
	case nil, *parser.SelfNode:
		return scope
	case *parser.LocalVariableReadNode:
		if base != "" && receiver.Name == base {
			return scope
		}
		return otherScope
	}
	segments, topLevel, ok := constantPath(call.Receiver)
	if !ok {
		return otherScope
	}
	written := strings.Join(segments, "::")
	isModel := func(constant string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(constant, name) })
	}
	if isModel(written) || !topLevel && slices.ContainsFunc(nesting, func(namespace string) bool { return isModel(namespace + "::" + written) }) {
		return modelScope
	}
	return otherScope
}

// hookBase returns the parameter of `def self.included(base)`, which holds the model, or "" for any other method.
func hookBase(def *parser.DefNode) string {
	if _, onSelf := def.Receiver.(*parser.SelfNode); !onSelf || def.Name != "included" || def.Parameters == nil {
		return ""
	}
	return firstParameter(def.Parameters)
}

// includedBlockBase returns the parameter of the block in `included do |base|`, which holds the model. It is not ok for any other call.
func includedBlockBase(call *parser.CallNode) (string, bool) {
	if _, hasBlock := call.Block.(*parser.BlockNode); call.Receiver != nil || call.Name != "included" || !hasBlock {
		return "", false
	}
	return blockParameter(call), true
}

// blockParameter returns the first parameter of the block of call, or "".
func blockParameter(call *parser.CallNode) string {
	if block, ok := call.Block.(*parser.BlockNode); ok {
		if parameters, ok := block.Parameters.(*parser.BlockParametersNode); ok && parameters.Parameters != nil {
			return firstParameter(parameters.Parameters)
		}
	}
	return ""
}

func firstParameter(parameters *parser.ParametersNode) string {
	if len(parameters.Requireds) > 0 {
		if first, ok := parameters.Requireds[0].(*parser.RequiredParameterNode); ok {
			return first.Name
		}
	}
	return ""
}

// handle adds the declarations among nodes to the summary, in source order.
func (w *modelWalker) handle(nodes []parser.Node) {
	sort.SliceStable(nodes, func(i, j int) bool {
		return nodes[i].GetLocation().StartOffset < nodes[j].GetLocation().StartOffset
	})
	hasGetter := false
	for _, node := range nodes {
		line := prism.LineAt(w.src, node.GetLocation().StartOffset)
		handled := false
		switch n := node.(type) {
		case *parser.ClassNode:
			handled = true // a declaration on the same line is not listed
		case *parser.DefNode:
			// Only table_name getters are collected for this pass.
			hasGetter = true
		case *parser.CallNode:
			if n.Name == "table_name=" {
				handled = w.handleTableName(n)
			} else if !w.seenLines[line] {
				handled = w.handleCall(n)
			}
		}
		if handled {
			w.seenLines[line] = true
		}
	}
	// A custom getter can ignore any assigned value, regardless of declaration order.
	if hasGetter {
		w.summary.TableName = ""
		w.summary.TableNameDynamic = true
	}
}

func (w *modelWalker) handleCall(call *parser.CallNode) bool {
	if call.Receiver != nil {
		return false
	}
	if parenthesized(call) {
		if len(argumentNodes(call)) == 0 || !w.startsLine(call) {
			return false
		}
	} else if !w.legacyBareCall(call) {
		return false
	}
	args := prism.ArgNodes(call)
	switch {
	case call.Name == "include":
		return w.handleInclude(call, args)
	case associationNames[call.Name]:
		return w.handleAssociation(call, args)
	case call.Name == "validate":
		return w.handleCustomValidation(call, args)
	case call.Name == "validates" || strings.HasPrefix(call.Name, "validates_"):
		return w.handleValidation(call, args)
	case call.Name == "scope":
		return w.handleScope(call, args)
	case callbackNames[call.Name] || strings.HasPrefix(call.Name, "around_"):
		return w.handleCallback(call)
	case call.Name == "enum":
		return w.handleEnum(call, args)
	case call.Name == "delegate":
		return w.handleDelegate(call)
	}
	return false
}

// parenthesized reports whether call is a receiverless call with its arguments in parentheses, such as has_many(:entries).
func parenthesized(call *parser.CallNode) bool {
	return call.Receiver == nil && call.OpeningLoc != nil
}

// argumentNodes returns the call's arguments, including a block argument such as &:touch, which Prism keeps apart from the others.
func argumentNodes(call *parser.CallNode) []parser.Node {
	args := prism.ArgNodes(call)
	if block, ok := call.Block.(*parser.BlockArgumentNode); ok {
		args = append(args[:len(args):len(args)], block)
	}
	return args
}

func (w *modelWalker) startsLine(call *parser.CallNode) bool {
	start := call.Location.StartOffset
	lineStart := bytes.LastIndexByte(w.src[:start], '\n') + 1
	return len(bytes.TrimSpace(w.src[lineStart:start])) == 0
}

// declaration returns the source text that handlers read options from. A parenthesized call is rewritten to its form without parentheses on one line, so both forms are summarized the same way. For other calls it is the legacy declaration at offset.
func (w *modelWalker) declaration(call *parser.CallNode, offset int) string {
	if !parenthesized(call) {
		source, _ := legacyDeclaration(w.src, offset)
		return source
	}
	args := argumentNodes(call) // handleCall has checked that there is at least one
	start := args[0].GetLocation().StartOffset
	last := args[len(args)-1].GetLocation()
	end := last.StartOffset + last.Length
	return call.Name + " " + flattenCallRest(string(w.src[start:end]))
}

func (w *modelWalker) legacyBareCall(call *parser.CallNode) bool {
	source, _ := legacyDeclaration(w.src, call.Location.StartOffset)
	source = strings.TrimLeft(source, " \t")
	if !strings.HasPrefix(source, call.Name) || len(source) == len(call.Name) {
		return false
	}
	next := source[len(call.Name)]
	return next == ' ' || next == '\t'
}

func (w *modelWalker) handleTableName(call *parser.CallNode) bool {
	if _, ok := call.Receiver.(*parser.SelfNode); !ok {
		return false
	}
	w.summary.TableName = ""
	w.summary.TableNameDynamic = true // until it turns out to be a plain string
	declaration, end := declarationLine(w.src, call.Location.StartOffset)
	if !strings.HasPrefix(declaration, "self.table_name") {
		return false
	}
	args := prism.ArgNodes(call)
	if len(args) != 1 {
		return false
	}
	if args[0].GetLocation().StartOffset >= end {
		return false
	}
	name, ok := prism.StringValue(args[0])
	if !ok {
		return false
	}
	w.summary.TableName = name
	w.summary.TableNameDynamic = false
	return true
}

func (w *modelWalker) handleInclude(call *parser.CallNode, args []parser.Node) bool {
	if len(args) == 0 {
		return false
	}
	for _, name := range astutil.IncludedConcerns(w.src, args, skippedConcernPrefixes) {
		w.add(&w.summary.Concerns, &w.summary.Locations.Concerns, name, call)
	}
	return true
}

func (w *modelWalker) handleAssociation(call *parser.CallNode, args []parser.Node) bool {
	if len(args) == 0 {
		return false
	}
	assocName, ok := prism.SymbolValue(args[0])
	if !ok {
		return false
	}
	options := displayedOptions(args[1:])
	var opts []string
	if value := w.optionWord(options["through"]); value != "" {
		opts = append(opts, "through: "+value)
	}
	if value, ok := prism.StringValue(options["class_name"]); ok && value != "" {
		opts = append(opts, "class_name: "+value)
	}
	if isTrue(options["polymorphic"]) {
		opts = append(opts, "polymorphic: true")
	}
	if value, ok := prism.SymbolValue(options["dependent"]); ok && legacyWord(value) != "" {
		opts = append(opts, "dependent: "+legacyWord(value))
	}
	if isTrue(options["optional"]) {
		opts = append(opts, "optional: true")
	}
	if value := w.optionWord(options["inverse_of"]); value != "" {
		opts = append(opts, "inverse_of: "+value)
	}
	if value := w.optionWord(options["source"]); value != "" {
		opts = append(opts, "source: "+value)
	}
	entry := call.Name + " :" + legacyWord(assocName)
	if len(opts) > 0 {
		entry += ", " + strings.Join(opts, ", ")
	}
	w.add(&w.summary.Assocs, &w.summary.Locations.Assocs, entry, call)
	w.summary.AssocDetails = append(w.summary.AssocDetails, w.association(call, assocName, args[1:]))
	return true
}

// displayedOptions returns the options that an entry in Summary.Assocs is made from, by name. It doesn't look inside parentheses as associationOptions does, so that existing entries stay the same.
func displayedOptions(args []parser.Node) map[string]parser.Node {
	for i := len(args) - 1; i >= 0; i-- {
		if assocs := prism.KeywordAssocs(args[i]); assocs != nil {
			return astutil.AssocsBySymbolKey(assocs)
		}
	}
	return nil
}

// optionWord returns the leading word of a symbol or string option, or of the source of any other value, such as false.
func (w *modelWalker) optionWord(node parser.Node) string {
	if node == nil {
		return ""
	}
	if _, ok := node.(*parser.ImplicitNode); ok { // `through:` without a value
		return ""
	}
	if value, ok := prism.SymbolValue(node); ok {
		return legacyWord(value)
	}
	if value, ok := prism.StringValue(node); ok {
		return legacyWord(value)
	}
	return legacyWord(prism.Slice(w.src, node.GetLocation()))
}

func isTrue(node parser.Node) bool {
	_, ok := node.(*parser.TrueNode)
	return ok
}

func (w *modelWalker) handleCustomValidation(call *parser.CallNode, args []parser.Node) bool {
	if len(args) == 0 {
		return false
	}
	name, ok := prism.SymbolValue(args[0])
	if !ok {
		return false
	}
	w.add(&w.summary.Valids, &w.summary.Locations.Valids, "validate :"+legacyWord(name)+" (custom)", call)
	return true
}

func (w *modelWalker) handleValidation(call *parser.CallNode, args []parser.Node) bool {
	if len(args) == 0 {
		return false
	}
	first, ok := prism.SymbolValue(args[0])
	if !ok {
		return false
	}
	first = legacyWord(first)
	source := w.declaration(call, args[0].GetLocation().StartOffset)
	fields := legacyValidationFields(source, first)
	details := validationDetails(source)
	if call.Name != "validates" {
		short := strings.TrimPrefix(call.Name, "validates_")
		if short != "" && !contains(details, short) {
			details = append(details, short)
		}
	}
	entry := "validates :" + strings.Join(fields, ", :")
	if len(details) > 0 {
		entry += ", " + strings.Join(details, ", ")
	}
	w.add(&w.summary.Valids, &w.summary.Locations.Valids, entry, call)
	return true
}

func validationDetails(source string) []string {
	var details []string
	checks := []struct {
		name   string
		needle string
	}{
		{"presence", "presence:"}, {"uniqueness", "uniqueness"}, {"length", "length:"},
		{"format", "format:"}, {"numericality", "numericality"}, {"inclusion", "inclusion:"},
		{"exclusion", "exclusion:"}, {"confirmation", "confirmation:"}, {"email_format", "email_format:"},
	}
	for _, check := range checks {
		if strings.Contains(source, check.needle) &&
			(check.name != "presence" && check.name != "confirmation" || sourceOptionTrue(source, check.name)) {
			details = append(details, check.name)
		}
	}
	if sourceOptionTrue(source, "allow_nil") {
		details = append(details, "allow_nil")
	}
	if sourceOptionTrue(source, "allow_blank") {
		details = append(details, "allow_blank")
	}
	if value := sourceSymbolOption(source, "on"); value != "" {
		details = append(details, "on: "+value)
	}
	return details
}

func (w *modelWalker) handleScope(call *parser.CallNode, args []parser.Node) bool {
	if len(args) == 0 {
		return false
	}
	name, ok := prism.SymbolValue(args[0])
	if !ok {
		return false
	}
	entry := name
	if len(args) > 1 {
		source := w.declaration(call, call.Location.StartOffset)
		if params, hasParams := scopeParams(source, args[1]); hasParams {
			entry += "(" + params + ")"
		}
	}
	// A block can belong to lambda() itself rather than the scope call.
	if len(args) > 1 {
		if lambda, ok := args[1].(*parser.CallNode); ok && lambda.Name == "lambda" && lambda.Block != nil && blockHasParams(lambda.Block) {
			entry = name + "(...)"
		}
	}
	w.add(&w.summary.Scopes, &w.summary.Locations.Scopes, entry, call)
	return true
}

func scopeParams(declaration string, node parser.Node) (string, bool) {
	lambda, ok := node.(*parser.LambdaNode)
	if !ok || lambda.Parameters == nil {
		return "", false
	}
	if arrow := strings.Index(declaration, "->"); arrow >= 0 {
		rest := strings.TrimLeft(declaration[arrow+2:], " \t")
		if strings.HasPrefix(rest, "(") {
			if end := strings.IndexByte(rest[1:], ')'); end >= 0 {
				return strings.TrimSpace(rest[1 : 1+end]), true
			}
		}
	}
	return "...", true
}

func blockHasParams(node parser.Node) bool {
	block, ok := node.(*parser.BlockNode)
	return ok && block.Parameters != nil
}

func (w *modelWalker) handleCallback(call *parser.CallNode) bool {
	entry := call.Name
	source := w.declaration(call, call.Location.StartOffset)
	if target := legacyCallbackTarget(source, call.Name); target != "" {
		entry += " :" + target
	}
	w.add(&w.summary.Callbacks, &w.summary.Locations.Callbacks, entry, call)
	return true
}

func (w *modelWalker) handleEnum(call *parser.CallNode, args []parser.Node) bool {
	if len(args) == 0 {
		return false
	}
	if name, ok := prism.SymbolValue(args[0]); ok {
		w.add(&w.summary.Enums, &w.summary.Locations.Enums, legacyWord(name), call)
		return true
	}
	assocs := prism.KeywordAssocs(args[0])
	if len(assocs) > 0 {
		if name, ok := prism.SymbolValue(assocs[0].Key); ok {
			w.add(&w.summary.Enums, &w.summary.Locations.Enums, legacyWord(name), call)
			return true
		}
	}
	return false
}

func (w *modelWalker) handleDelegate(call *parser.CallNode) bool {
	source := w.declaration(call, call.Location.StartOffset)
	source = strings.TrimSpace(source)
	if !strings.HasPrefix(source, call.Name) {
		return false
	}
	rest := flattenCallRest(strings.TrimSpace(source[len(call.Name):]))
	if rest == "" {
		return false
	}
	w.add(&w.summary.Delegates, &w.summary.Locations.Delegates, "delegate "+rest, call)
	return true
}

func flattenCallRest(source string) string {
	lines := strings.Split(source, "\n")
	if len(lines) == 1 {
		return source
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(lines[0]))
	for _, line := range lines[1:] {
		b.WriteByte(' ')
		b.WriteString(strings.TrimSpace(line))
	}
	return b.String()
}

func legacyConstantPath(source string) bool {
	for _, segment := range strings.Split(strings.TrimPrefix(source, "::"), "::") {
		if segment == "" || segment[0] < 'A' || segment[0] > 'Z' {
			return false
		}
		for _, r := range segment[1:] {
			if !isWordRune(r) {
				return false
			}
		}
	}
	return true
}

func legacyWord(value string) string {
	for index, r := range value {
		if !isWordRune(r) {
			return value[:index]
		}
	}
	return value
}

func isWordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
}

// declarationLine strips the line ending from the text but keeps the LF or EOF offset in the original Prism source.
func declarationLine(src []byte, start int) (string, int) {
	end := start
	for end < len(src) && src[end] != '\n' {
		end++
	}
	return strings.TrimSuffix(string(src[start:end]), "\r"), end
}

func legacyDeclaration(src []byte, offset int) (string, int) {
	start := offset
	for start > 0 && src[start-1] != '\n' {
		start--
	}
	line, end := declarationLine(src, start)
	indent := leadingIndent(line)
	joined := line
	for continuationLine(joined) && end < len(src) {
		next, nextEnd := declarationLine(src, end+1)
		if leadingIndent(next) <= indent {
			break
		}
		joined += " " + strings.TrimSpace(next)
		end = nextEnd
	}
	return joined, end
}

func continuationLine(line string) bool {
	if hash := strings.LastIndexByte(line, '#'); hash >= 0 && !strings.ContainsAny(line[hash:], "\"'") {
		line = line[:hash]
	}
	return strings.HasSuffix(strings.TrimRight(line, " \t"), ",")
}

func leadingIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func sourceOptionTrue(source, key string) bool {
	rest := sourceAfterKey(source, key)
	return strings.HasPrefix(strings.TrimLeft(rest, " \t"), "true")
}

func sourceSymbolOption(source, key string) string {
	needle := key + ":"
	for search := source; ; {
		index := strings.Index(search, needle)
		if index < 0 {
			return ""
		}
		rest := strings.TrimLeft(search[index+len(needle):], " \t")
		if strings.HasPrefix(rest, ":") {
			return legacyWord(rest[1:])
		}
		search = search[index+len(needle):]
	}
}

func sourceAfterKey(source, key string) string {
	needle := key + ":"
	index := strings.Index(source, needle)
	if index < 0 {
		return ""
	}
	return source[index+len(needle):]
}

func legacyValidationFields(source, first string) []string {
	fields := []string{first}
	marker := ":" + first
	index := strings.Index(source, marker)
	if index < 0 {
		return fields
	}
	section := source[index+len(marker):]
	if option := legacyFieldOptionStart(section); option >= 0 {
		section = section[:option]
	}
	for index := 0; index < len(section); index++ {
		if section[index] != ':' || index+1 >= len(section) || !isLowerFieldStart(section[index+1]) {
			continue
		}
		field := legacyWord(section[index+1:])
		if field != "" {
			fields = append(fields, field)
			index += len(field)
		}
	}
	return fields
}

func legacyFieldOptionStart(source string) int {
	for index := range len(source) {
		if source[index] != ' ' && source[index] != '\t' {
			continue
		}
		wordStart := index + 1
		if wordStart >= len(source) || !isLowerFieldStart(source[wordStart]) {
			continue
		}
		wordEnd := wordStart
		for wordEnd < len(source) && isWordRune(rune(source[wordEnd])) {
			wordEnd++
		}
		if wordEnd < len(source) && source[wordEnd] == ':' {
			return index
		}
	}
	return -1
}

func isLowerFieldStart(value byte) bool {
	return value >= 'a' && value <= 'z' || value == '_'
}

func legacyCallbackTarget(source, callback string) string {
	index := strings.Index(source, callback)
	if index < 0 {
		return ""
	}
	rest := source[index+len(callback):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = strings.TrimLeft(rest[colon+1:], " \t")
	target := legacyWord(rest)
	if target == "" {
		return ""
	}
	tail := strings.TrimSpace(rest[len(target):])
	if tail == "" || strings.HasPrefix(tail, ",") {
		return target
	}
	return ""
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
