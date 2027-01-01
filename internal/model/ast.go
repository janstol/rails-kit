package model

import (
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

	w := newModelWalker(p, s)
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
	recorder  astutil.Recorder
	summary   *Summary
	comments  []parser.Comment
	callScope map[*parser.CallNode]tableScope // recorded by gather for summaries and column checks
}

func newModelWalker(p *astutil.Parsed, s *Summary) modelWalker {
	return modelWalker{src: p.Src, recorder: astutil.NewRecorder(p.Src, s.RelPath), summary: s, comments: p.Comments, callScope: make(map[*parser.CallNode]tableScope)}
}

// add appends entry to list and the lines of node to locations, so that both stay in step.
func (w *modelWalker) add(list *[]string, locations *[]source.Location, entry string, node parser.Node) {
	w.recorder.Add(list, locations, "  "+entry, node)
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

// tableScope distinguishes the model from other receivers and deferred declarations when gathering calls.
type tableScope int

const (
	modelScope tableScope = iota
	modelSingleton
	otherScope
	deferredScope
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
	w.handle(root, w.gather(root, name, main, assigned))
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
	var collect func(node parser.Node, context bodyContext, inClass, inCall bool, nesting []string, base string, scope tableScope)
	collect = func(node parser.Node, context bodyContext, inClass, inCall bool, nesting []string, base string, scope tableScope) {
		if node == nil {
			return
		}
		switch n := node.(type) {
		case *parser.ClassNode:
			if known {
				scope = scopeOf(n)
			} else if inClass || context != classBody || inCall {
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
			if isClassNew(w.src, n) && (len(assigned) > 0 || inClass || context != classBody || inCall || concern) {
				scope = scopeOf(n)
			}
			scope = evalScope(n, names, nesting, base, scope)
			if (scope != modelScope || context != classBody) && n.Name == "table_name=" {
				break
			}
			nodes = append(nodes, n)
			w.callScope[n] = scope
			if context != classBody {
				w.callScope[n] = deferredScope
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
			if context == classBody && scope.tableGetter(n) {
				nodes = append(nodes, n)
			}
			context = deferredBody
			if _, self := n.Receiver.(*parser.SelfNode); self && (n.Name == "included" || n.Name == "inherited") {
				context = hookBody
			}
			base = hookBase(n)
		case *parser.LambdaNode:
			context = deferredBody
		}
		for _, child := range node.CompactChildNodes() {
			enclosing := context
			if call, ok := node.(*parser.CallNode); ok && child == call.Block {
				switch {
				case isClassNew(w.src, call), isEval(call) && (scope == modelScope || context == hookBody):
					enclosing = classBody
				case deferredBlock(w.src, call):
					enclosing = deferredBody
				}
			}
			collect(child, enclosing, inClass, inCall, nesting, base, scope)
		}
	}
	scope := modelScope
	if known {
		scope = scopeOf(root)
	}
	collect(root, classBody, false, false, nil, "", scope)
	return nodes
}

// A hook can declare associations on the receiving class as well as on the model itself.
type bodyContext int

const (
	classBody bodyContext = iota
	deferredBody
	hookBody
)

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

// declarationCalls identifies calls in statement position independently of gather, which also supplies indirect calls to the column checker.
func declarationCalls(src []byte, root parser.Node) map[*parser.CallNode]bool {
	allowed := make(map[*parser.CallNode]bool)
	var walk func(parser.Node, bool, bool)
	walk = func(node parser.Node, classContext, statement bool) {
		if classContext && statement {
			if setter := assignedTableSetter(node); setter != nil {
				allowed[setter] = true
			}
		}
		switch n := node.(type) {
		case nil:
			return
		case *parser.ClassNode, *parser.ModuleNode:
			classContext = true
		case *parser.DefNode, *parser.LambdaNode:
			classContext = false
		case *parser.StatementsNode:
			for _, child := range n.Body {
				walk(child, classContext, true)
			}
			return
		case *parser.ParenthesesNode:
			if body, ok := n.Body.(*parser.StatementsNode); ok && len(body.Body) == 1 {
				walk(body.Body[0], classContext, statement)
				return
			}
		case *parser.AndNode:
			walk(n.Left, classContext, statement)
			walk(n.Right, classContext, statement)
			return
		case *parser.OrNode:
			walk(n.Left, classContext, statement)
			walk(n.Right, classContext, statement)
			return
		case *parser.RescueModifierNode:
			walk(n.Expression, classContext, statement)
			walk(n.RescueExpression, classContext, statement)
			return
		case *parser.CallNode:
			_, self := n.Receiver.(*parser.SelfNode)
			if classContext && statement && (n.Receiver == nil || self) && (n.Block != nil || slices.ContainsFunc(prism.ArgNodes(n), presentArgument)) {
				allowed[n] = true
			}
			for _, child := range n.CompactChildNodes() {
				context := classContext
				if block, ok := child.(*parser.BlockNode); ok && block == n.Block {
					switch {
					case isEval(n), isClassNew(src, n):
						context = true
					case deferredBlock(src, n):
						context = false
					}
				}
				walk(child, context, statement && child == n.Receiver)
			}
			return
		}
		for _, child := range node.CompactChildNodes() {
			walk(child, classContext, false)
		}
	}
	walk(root, true, false)
	return allowed
}

// assignedTableSetter returns the self.table_name= call whose value node assigns, as in `TABLE = self.table_name = "orders"`, or nil. Other macros do not count when assigned.
func assignedTableSetter(node parser.Node) *parser.CallNode {
	for assigned := false; ; {
		switch n := node.(type) {
		case *parser.ConstantWriteNode:
			node, assigned = n.Value, true
		case *parser.ConstantPathWriteNode:
			node, assigned = n.Value, true
		case *parser.LocalVariableWriteNode:
			node, assigned = n.Value, true
		case *parser.InstanceVariableWriteNode:
			node, assigned = n.Value, true
		case *parser.ClassVariableWriteNode:
			node, assigned = n.Value, true
		case *parser.GlobalVariableWriteNode:
			node, assigned = n.Value, true
		case *parser.ConstantOrWriteNode:
			node, assigned = n.Value, true
		case *parser.ConstantPathOrWriteNode:
			node, assigned = n.Value, true
		case *parser.LocalVariableOrWriteNode:
			node, assigned = n.Value, true
		case *parser.InstanceVariableOrWriteNode:
			node, assigned = n.Value, true
		case *parser.ClassVariableOrWriteNode:
			node, assigned = n.Value, true
		case *parser.GlobalVariableOrWriteNode:
			node, assigned = n.Value, true
		case *parser.ParenthesesNode:
			body := prism.BlockStatements(n.Body)
			if len(body) != 1 {
				return nil
			}
			node = body[0]
		case *parser.CallNode:
			_, self := n.Receiver.(*parser.SelfNode)
			if assigned && self && n.Name == "table_name=" && slices.ContainsFunc(prism.ArgNodes(n), presentArgument) {
				return n
			}
			return nil
		default:
			return nil
		}
	}
}

func deferredBlock(src []byte, call *parser.CallNode) bool {
	switch call.Name {
	case "scope", "lambda", "proc", "define_method", "define_singleton_method":
		return true
	case "new":
		return call.Receiver != nil && strings.TrimPrefix(prism.Slice(src, call.Receiver.GetLocation()), "::") == "Proc"
	}
	return associationNames[call.Name] || isCallback(call.Name) || isValidation(call.Name)
}

func presentArgument(arg parser.Node) bool {
	_, missing := arg.(*parser.MissingNode)
	return !missing
}

func isCallback(name string) bool {
	return callbackNames[name] || strings.HasPrefix(name, "around_")
}

func isValidation(name string) bool {
	return name == "validate" || name == "validates" || strings.HasPrefix(name, "validates_")
}

// handle adds the declarations among nodes to the summary, in source order.
func (w *modelWalker) handle(root parser.Node, nodes []parser.Node) {
	allowed := declarationCalls(w.src, root)
	sort.SliceStable(nodes, func(i, j int) bool {
		return nodes[i].GetLocation().StartOffset < nodes[j].GetLocation().StartOffset
	})
	hasGetter := false
	for _, node := range nodes {
		switch n := node.(type) {
		case *parser.DefNode:
			hasGetter = true
		case *parser.CallNode:
			if allowed[n] && w.callScope[n] != deferredScope {
				w.handleCall(n)
			}
		}
	}
	// A custom getter can ignore any assigned value, regardless of declaration order.
	if hasGetter {
		w.summary.TableName = ""
		w.summary.TableNameDynamic = true
	}
}

func (w *modelWalker) handleCall(call *parser.CallNode) {
	args := prism.ArgNodes(call)
	switch {
	case call.Name == "table_name=":
		if _, self := call.Receiver.(*parser.SelfNode); self && len(args) == 1 {
			name, ok := prism.StringValue(args[0])
			w.summary.TableName, w.summary.TableNameDynamic = name, !ok
		}
	case call.Name == "include":
		w.handleInclude(call, args)
	case associationNames[call.Name]:
		w.handleAssociation(call, args)
	case call.Name == "validate":
		w.handleCustomValidation(call, args)
	case isValidation(call.Name):
		w.handleValidation(call, args)
	case call.Name == "scope":
		w.handleScope(call, args)
	case isCallback(call.Name):
		w.handleCallback(call, args)
	case call.Name == "enum":
		w.handleEnum(call, args)
	case call.Name == "delegate":
		w.handleDelegate(call, args)
	}
}

func (w *modelWalker) handleInclude(call *parser.CallNode, args []parser.Node) {
	for _, name := range astutil.IncludedConcerns(w.src, args, skippedConcernPrefixes) {
		w.add(&w.summary.Concerns, &w.summary.Locations.Concerns, name, call)
	}
}

func (w *modelWalker) handleAssociation(call *parser.CallNode, args []parser.Node) {
	if len(args) == 0 {
		return
	}
	assocName, ok := literalName(args[0])
	if !ok {
		return
	}
	entry := w.associationEntry(call.Name, ":"+assocName, args[1:])
	w.add(&w.summary.Assocs, &w.summary.Locations.Assocs, entry, call)
	w.summary.AssocDetails = append(w.summary.AssocDetails, w.association(call, assocName, args[1:]))
}

// associationEntry returns the text for an association with the options that matter most. The args are those after the name.
func (w *modelWalker) associationEntry(macro, name string, args []parser.Node) string {
	options := displayedOptions(args)
	var opts []string
	if value := w.optionValue(options["through"]); value != "" {
		opts = append(opts, "through: "+value)
	}
	if value := w.optionValue(options["class_name"]); value != "" {
		opts = append(opts, "class_name: "+value)
	}
	if isTrue(options["polymorphic"]) {
		opts = append(opts, "polymorphic: true")
	}
	if value := w.optionValue(options["dependent"]); value != "" {
		opts = append(opts, "dependent: "+value)
	}
	if isTrue(options["optional"]) {
		opts = append(opts, "optional: true")
	}
	if value := w.optionValue(options["inverse_of"]); value != "" {
		opts = append(opts, "inverse_of: "+value)
	}
	if value := w.optionValue(options["source"]); value != "" {
		opts = append(opts, "source: "+value)
	}
	return strings.Join(append([]string{macro + " " + name}, opts...), ", ")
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

func (w *modelWalker) optionValue(node parser.Node) string {
	switch node.(type) {
	case nil, *parser.ImplicitNode, *parser.MissingNode:
		return ""
	}
	if value, ok := literalName(node); ok {
		return value
	}
	return w.span(node, node)
}

func isTrue(node parser.Node) bool {
	_, ok := node.(*parser.TrueNode)
	return ok
}

func (w *modelWalker) handleCustomValidation(call *parser.CallNode, args []parser.Node) {
	for _, arg := range args {
		if name, ok := literalName(arg); ok {
			w.add(&w.summary.Valids, &w.summary.Locations.Valids, "validate :"+name+" (custom)", call)
		}
	}
}

func (w *modelWalker) handleValidation(call *parser.CallNode, args []parser.Node) {
	var fields []string
	for _, arg := range args {
		if field, ok := literalName(arg); ok {
			fields = append(fields, field)
		}
	}
	if len(fields) == 0 {
		return
	}
	details := w.validationDetails(call.Name, args)
	entry := "validates :" + strings.Join(fields, ", :")
	if len(details) > 0 {
		entry += ", " + strings.Join(details, ", ")
	}
	w.add(&w.summary.Valids, &w.summary.Locations.Valids, entry, call)
}

func (w *modelWalker) validationDetails(macro string, args []parser.Node) []string {
	options := make(map[string]parser.Node)
	for _, arg := range args {
		for _, assoc := range prism.KeywordAssocs(arg) {
			key, ok := prism.SymbolValue(assoc.Key)
			if !ok {
				continue
			}
			options[key] = assoc.Value
			// Only validator hashes contribute nested options. Explicit call options take precedence.
			switch key {
			case "if", "unless", "on", "except_on", "allow_nil", "allow_blank", "strict", "message":
				continue
			}
			for _, nested := range prism.KeywordAssocs(assoc.Value) {
				switch k, _ := prism.SymbolValue(nested.Key); k {
				case "on", "allow_nil", "allow_blank":
					if options[k] == nil {
						options[k] = nested.Value
					}
				}
			}
		}
	}
	short := strings.TrimPrefix(macro, "validates_")
	var details []string
	for _, key := range []string{"presence", "uniqueness", "length", "format", "numericality", "inclusion", "exclusion", "confirmation", "email_format"} {
		value := options[key]
		if disabledValidator(value) {
			continue
		}
		if value != nil || (key == "uniqueness" || key == "numericality") && short == key+"_of" {
			details = append(details, key)
		}
	}
	for _, key := range []string{"allow_nil", "allow_blank"} {
		if isTrue(options[key]) {
			details = append(details, key)
		}
	}
	if value := w.optionValue(options["on"]); value != "" {
		details = append(details, "on: "+value)
	}
	if macro != "validates" && short != "" && !slices.Contains(details, short) {
		details = append(details, short)
	}
	return details
}

// disabledValidator reports whether value is a literal false or nil, with which Rails skips the validator, or is missing after a syntax error.
func disabledValidator(value parser.Node) bool {
	for {
		switch n := value.(type) {
		case *parser.FalseNode, *parser.NilNode, *parser.MissingNode:
			return true
		case *parser.ParenthesesNode:
			body := prism.BlockStatements(n.Body)
			if len(body) != 1 {
				return false
			}
			value = body[0]
		default:
			return false
		}
	}
}

func (w *modelWalker) handleScope(call *parser.CallNode, args []parser.Node) {
	if len(args) == 0 {
		return
	}
	name, ok := literalName(args[0])
	if !ok {
		return
	}
	entry := name
	if len(args) > 1 {
		switch lambda := args[1].(type) {
		case *parser.LambdaNode:
			if lambda.Parameters != nil {
				params := "..."
				if p, ok := lambda.Parameters.(*parser.BlockParametersNode); ok && p.OpeningLoc != nil && p.ClosingLoc != nil {
					params = w.cleaned(p.OpeningLoc.StartOffset+p.OpeningLoc.Length, p.ClosingLoc.StartOffset)
				}
				entry += "(" + params + ")"
			}
		case *parser.CallNode:
			if block, ok := lambda.Block.(*parser.BlockNode); ok && lambda.Name == "lambda" && block.Parameters != nil {
				entry += "(...)"
			}
		}
	}
	w.add(&w.summary.Scopes, &w.summary.Locations.Scopes, entry, call)
}

func (w *modelWalker) handleCallback(call *parser.CallNode, args []parser.Node) {
	var targets []string
	for _, arg := range args {
		if name, ok := literalName(arg); ok {
			targets = append(targets, ":"+name)
		}
	}
	if block, ok := call.Block.(*parser.BlockArgumentNode); ok {
		if name, ok := prism.SymbolValue(block.Expression); ok {
			targets = append(targets, ":"+name)
		}
	}
	entry := call.Name
	if len(targets) > 0 {
		entry += " " + strings.Join(targets, ", ")
	}
	w.add(&w.summary.Callbacks, &w.summary.Locations.Callbacks, entry, call)
}

func (w *modelWalker) handleEnum(call *parser.CallNode, args []parser.Node) {
	if len(args) == 0 {
		return
	}
	if name, ok := literalName(args[0]); ok {
		w.add(&w.summary.Enums, &w.summary.Locations.Enums, name, call)
		return
	}
	assocs := prism.KeywordAssocs(args[0])
	if len(assocs) > 0 {
		if name, ok := literalName(assocs[0].Key); ok {
			w.add(&w.summary.Enums, &w.summary.Locations.Enums, name, call)
			return
		}
	}
}

func (w *modelWalker) handleDelegate(call *parser.CallNode, args []parser.Node) {
	if block, ok := call.Block.(*parser.BlockArgumentNode); ok {
		args = append(args[:len(args):len(args)], block)
	}
	first := slices.IndexFunc(args, presentArgument)
	if first < 0 {
		return
	}
	last := len(args) - 1
	for !presentArgument(args[last]) {
		last--
	}
	w.add(&w.summary.Delegates, &w.summary.Locations.Delegates, "delegate "+w.span(args[first], args[last]), call)
}

func (w *modelWalker) span(first, last parser.Node) string {
	end := last.GetLocation()
	return w.cleaned(first.GetLocation().StartOffset, end.StartOffset+end.Length)
}

// cleaned removes only Prism comments, preserving hashes in strings and spacing within each line.
func (w *modelWalker) cleaned(start, end int) string {
	if start < 0 || end > len(w.src) || end <= start {
		return ""
	}
	var b strings.Builder
	i := sort.Search(len(w.comments), func(i int) bool { return w.comments[i].Location.StartOffset >= start })
	for _, comment := range w.comments[i:] {
		loc := comment.Location
		if loc.StartOffset >= end {
			break
		}
		if loc.StartOffset < start {
			continue
		}
		b.Write(w.src[start:loc.StartOffset])
		start = min(end, loc.StartOffset+loc.Length)
	}
	b.Write(w.src[start:end])
	var lines []string
	for line := range strings.SplitSeq(b.String(), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, "\\") {
			line = strings.TrimSpace(strings.TrimSuffix(line, "\\"))
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, " ")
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

func isWordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
}
