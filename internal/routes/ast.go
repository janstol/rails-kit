package routes

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"
	"github.com/janstol/rails-kit/internal/prism"
)

// This file is the Prism AST driver for `routes --static`. It replaces the
// hand-rolled regex line scanner that previously lived in static.go. The
// semantic resolution core (resolveVerbDeclaration, expandResources,
// resolveMountDeclaration, applyResourceScopePath, etc.) is unchanged; this
// driver only builds the existing intermediate structs (verbDeclaration,
// scopeDeclaration, mountDeclaration, resourceOptions, pathConstraint,
// redirectDeclaration) from AST nodes and feeds them to those resolvers.
//
// Block recursion replaces the scanner's depth/stack discipline: each
// block-opening handler (namespace, resources, scope, ...) recurses into the
// block body with a derived routeFrame. `do...end` and `{...}` blocks are both
// *parser.BlockNode; the inline `{...}` form of namespace/member/collection
// gets a support check (single recognized route call, no nested block)
// matching the old parseInlineRouteBlock path, while `do` blocks walk every
// statement.

// routeDSLNames is the set of call names treated as a supported single
// statement inside an inline (`{...}`) namespace/member/collection block.
var routeDSLNames = map[string]bool{
	"get": true, "post": true, "put": true, "patch": true, "delete": true, "match": true,
	"resources": true, "resource": true, "root": true, "mount": true, "concerns": true, "draw": true,
}

// parseFileAST parses a single routes file via the Prism AST and walks it with
// the inherited frame. It is the AST counterpart to the old parseFile. The
// canonical path is registered in p.active for the draw cycle guard.
func (p *staticParser) parseFileAST(routesPath string, initialFrame routeFrame) (StaticResult, error) {
	canonicalPath, err := filepath.Abs(routesPath)
	if err != nil {
		return StaticResult{}, fmt.Errorf("resolving route file: %w", err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(canonicalPath); resolveErr == nil {
		canonicalPath = resolved
	}
	p.active[canonicalPath] = true
	defer delete(p.active, canonicalPath)

	result, src, err := p.prismParser.Parse(p.ctx, routesPath)
	if err != nil {
		return StaticResult{}, err
	}
	for _, d := range prism.Diagnostics(src, result.Errors) {
		p.syntaxErrors = append(p.syntaxErrors, staticWarning(routesPath, d.Line, d.Message))
	}
	if result.Value == nil || result.Value.Statements == nil {
		return StaticResult{}, nil
	}
	return p.walkStatements(routesPath, src, result.Value.Statements.Body, initialFrame, result.Errors), nil
}

// walkStatements dispatches a list of AST statements under one frame, accumulating entries and warnings. errs are the file's parse errors, carried along for the unterminated-verb detection.
func (p *staticParser) walkStatements(routesPath string, src []byte, nodes []parser.Node, frame routeFrame, errs []parser.ParseError) StaticResult {
	var result StaticResult
	for _, node := range nodes {
		result.append(p.walkOne(routesPath, src, node, frame, errs))
	}
	return result
}

// walkOne dispatches a single node. Constructs it does not know are ignored.
func (p *staticParser) walkOne(routesPath string, src []byte, node parser.Node, frame routeFrame, errs []parser.ParseError) StaticResult {
	switch n := node.(type) {
	case *parser.CallNode:
		return p.handleCall(routesPath, src, n, frame, errs)
	case *parser.IfNode:
		return p.handleConditional(routesPath, src, n, frame, errs)
	case *parser.UnlessNode:
		return p.handleConditional(routesPath, src, unlessAsIf(n), frame, errs)
	case *parser.CaseNode:
		return p.handleCase(routesPath, src, n.Conditions, n.ElseClause, frame, errs)
	case *parser.CaseMatchNode:
		return p.handleCase(routesPath, src, n.Conditions, n.ElseClause, frame, errs)
	}
	return StaticResult{}
}

func (s *StaticResult) append(other StaticResult) {
	s.Entries = append(s.Entries, other.Entries...)
	s.Warnings = append(s.Warnings, other.Warnings...)
}

// unlessAsIf adapts an UnlessNode to the IfNode shape used by handleConditional.
func unlessAsIf(n *parser.UnlessNode) *parser.IfNode {
	ifNode := &parser.IfNode{
		Location:     n.Location,
		IfKeywordLoc: &n.KeywordLoc,
		Predicate:    n.Predicate,
		Statements:   n.Statements,
	}
	if n.ElseClause != nil { // a nil *ElseNode would make the interface non-nil
		ifNode.Subsequent = n.ElseClause
	}
	return ifNode
}

// walkBranches walks the branches of one conditional and returns the routes of all of them. Only one branch runs in Rails, so a helper name in one branch does not take it from the others, but routes after the conditional cannot use it.
func (p *staticParser) walkBranches(branches ...func() StaticResult) StaticResult {
	before := p.usedHelpers
	after := maps.Clone(before)
	var result StaticResult
	for _, walk := range branches {
		p.usedHelpers = maps.Clone(before)
		result.append(walk())
		maps.Copy(after, p.usedHelpers)
	}
	p.usedHelpers = after
	return result
}

// handleConditional lists the routes of an `if`, `unless` or ternary with all its `elsif` and `else` branches, because conditions are not evaluated.
func (p *staticParser) handleConditional(routesPath string, src []byte, n *parser.IfNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	condition := p.nextID()
	elseFrame := frame.withCondition(condition, 1)
	frame = frame.withCondition(condition, 0)
	return p.walkBranches(
		func() StaticResult { return p.walkFirstBranch(routesPath, src, n, frame, errs) },
		func() StaticResult {
			frame := elseFrame
			if elseNode, ok := n.Subsequent.(*parser.ElseNode); ok {
				return p.walkStatements(routesPath, src, prism.BlockStatements(elseNode.Statements), frame, errs)
			}
			return p.walkOne(routesPath, src, n.Subsequent, frame, errs) // the IfNode of an `elsif`, or nil
		},
	)
}

// handleCase lists the routes of all branches of a `case` with `when` or `in`.
func (p *staticParser) handleCase(routesPath string, src []byte, conditions []parser.Node, elseClause *parser.ElseNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	var branches []func() StaticResult
	condition := p.nextID()
	add := func(body *parser.StatementsNode) {
		frame := frame.withCondition(condition, len(branches))
		branches = append(branches, func() StaticResult {
			return p.walkStatements(routesPath, src, prism.BlockStatements(body), frame, errs)
		})
	}
	for _, condition := range conditions {
		switch n := condition.(type) {
		case *parser.WhenNode:
			add(n.Statements)
		case *parser.InNode:
			add(n.Statements)
		}
	}
	if elseClause != nil {
		add(elseClause.Statements)
	}
	return p.walkBranches(branches...)
}

// walkFirstBranch processes a postfix `if`/`unless` modifier (which Prism
// represents as an IfNode wrapping the modified call) and the first branch of a block if/unless.
//
// A postfix modifier has the keyword on the same line as its single
// statement. For a mount modifier with a same-line predicate, the mount is
// processed and a "conditional mount" warning is appended. When the `if`/`
// `unless` had no condition on its line, Prism recovers by absorbing the next
// statement as the predicate (its line is later than the keyword's); that is
// the "malformed postfix condition" case: the mount itself is skipped and the
// absorbed statement is walked normally. Any other call under a modifier is
// processed with the condition ignored, matching the old line scanner, which
// only ever surfaced postfix conditions for mount.
func (p *staticParser) walkFirstBranch(routesPath string, src []byte, n *parser.IfNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	stmts := prism.BlockStatements(n.Statements)
	if len(stmts) != 1 {
		// block if/unless: walk the body, ignoring the condition
		return p.walkStatements(routesPath, src, stmts, frame, errs)
	}
	stmt := stmts[0]
	stmtLine := prism.LineAt(src, stmt.GetLocation().StartOffset)
	keywordLine := stmtLine
	if n.IfKeywordLoc != nil {
		keywordLine = prism.LineAt(src, n.IfKeywordLoc.StartOffset)
	}
	postfix := keywordLine == stmtLine
	predLine := prism.LineAt(src, n.Predicate.GetLocation().StartOffset)
	malformed := postfix && predLine > keywordLine

	if call, ok := stmt.(*parser.CallNode); ok && call.Name == "mount" {
		if malformed {
			result := StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, keywordLine, "mount has a malformed postfix condition: "+firstLine(src, n.Location))}}
			// The absorbed predicate is the next statement; walk it normally.
			result.append(p.walkOne(routesPath, src, n.Predicate, frame, errs))
			return result
		}
		if postfix {
			res := p.handleMount(routesPath, src, call, frame)
			res.Warnings = append(res.Warnings, staticWarning(routesPath, keywordLine, "conditional mount is included without evaluating its condition"))
			return res
		}
	}

	// Non-mount modifier (or a block if with a single statement): walk the
	// statement, ignoring the condition. If the modifier was malformed, also
	// walk the absorbed predicate so the next line is not lost.
	result := p.walkOne(routesPath, src, stmt, frame, errs)
	if malformed {
		result.append(p.walkOne(routesPath, src, n.Predicate, frame, errs))
	}
	return result
}

// handleCall dispatches a single route-DSL call node.
func (p *staticParser) handleCall(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	switch call.Name {
	case "namespace":
		return p.handleNamespace(routesPath, src, call, frame, errs)
	case "member", "collection":
		return p.handleMemberCollection(routesPath, src, call, frame, errs)
	case "resources", "resource":
		return p.handleResources(routesPath, src, call, frame, errs)
	case "scope":
		return p.handleScope(routesPath, src, call, frame, errs)
	case "controller":
		return p.handleController(routesPath, src, call, frame, errs)
	case "root":
		return p.handleRoot(routesPath, src, call, frame)
	case "mount":
		return p.handleMount(routesPath, src, call, frame)
	case "draw":
		return p.handleDraw(routesPath, src, call, frame, errs)
	case "concern":
		return p.handleConcern(routesPath, src, call, frame)
	case "concerns":
		return p.handleConcerns(routesPath, src, call, frame)
	case "get", "post", "put", "patch", "delete", "match":
		return p.handleVerb(routesPath, src, call, frame, errs)
	default:
		if isUnsupportedDSL(call.Name) {
			line := prism.LineAt(src, call.Location.StartOffset)
			warning := staticWarning(routesPath, line, "unsupported route DSL: "+firstLine(src, call.Location))
			// The old scanner emitted the warning and, for a `do` block, still
			// walked the inner lines at the current frame (depth++ with no frame
			// push). Reproduce that so routes nested in e.g. `devise_scope` are
			// not lost.
			if bn, ok := call.Block.(*parser.BlockNode); ok && blockKind(src, call.Block) == "do" {
				frame = p.unknownBlockFrame(src, call, frame)
				inner := p.walkStatements(routesPath, src, prism.BlockStatements(bn.Body), frame, errs)
				inner.Warnings = append([]StaticWarning{warning}, inner.Warnings...)
				return inner
			}
			return StaticResult{Warnings: []StaticWarning{warning}}
		}
		// Unrecognized call: walk any block at the current frame so nested
		// routes are not lost, matching the old scanner's fall-through.
		if call.Block != nil {
			if bn, ok := call.Block.(*parser.BlockNode); ok {
				frame = p.unknownBlockFrame(src, call, frame)
				return p.walkStatements(routesPath, src, prism.BlockStatements(bn.Body), frame, errs)
			}
		}
		return StaticResult{}
	}
}

func isUnsupportedDSL(name string) bool {
	if name == "constraints" || name == "constraint" || name == "direct" || name == "resolve" {
		return true
	}
	return strings.HasPrefix(name, "devise_")
}

// blockKind reports the block's opening form: "brace" for `{...}`, "do" for
// `do...end`, "" for no block.
func blockKind(src []byte, block parser.Node) string {
	bn, ok := block.(*parser.BlockNode)
	if !ok {
		return ""
	}
	if prism.Slice(src, bn.OpeningLoc) == "{" {
		return "brace"
	}
	return "do"
}

// braceMalformed reports whether a brace block failed to close (the closing
// `}` is absent), which Prism signals with a zero-length ClosingLoc.
func braceMalformed(src []byte, block parser.Node) bool {
	bn, ok := block.(*parser.BlockNode)
	if !ok {
		return false
	}
	return blockKind(src, block) == "brace" && bn.ClosingLoc.Length == 0
}

// firstLine returns the trimmed first source line covered by loc.
func firstLine(src []byte, loc parser.Location) string {
	s := prism.Slice(src, loc)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// scalar returns the normalized scalar value of a node, matching the old
// normalizeOptionScalar applied to the node's source slice.
func scalar(src []byte, n parser.Node) string {
	if n == nil {
		return ""
	}
	return normalizeOptionScalar(prism.Slice(src, n.GetLocation()))
}

// optionScalar is scalar for an option where `nil` means that it is not given.
func optionScalar(src []byte, n parser.Node) string {
	if isNil(n) {
		return ""
	}
	return scalar(src, n)
}

func isNil(n parser.Node) bool {
	_, ok := n.(*parser.NilNode)
	return ok
}

// stringOrSymbol returns the unescaped value of a plain StringNode or
// SymbolNode and true; false for anything else (interpolated strings, calls,
// variables, nil).
func stringOrSymbol(n parser.Node) (string, bool) {
	if v, ok := prism.StringValue(n); ok {
		return v, true
	}
	if v, ok := prism.SymbolValue(n); ok {
		return v, true
	}
	return "", false
}

// routePathValue extracts the verb route path from a node, returning the
// path string and whether it was a symbol. Plain strings and symbols use their
// unescaped values; interpolated strings keep their source text (minus the
// surrounding quotes) so `#{...}` segments round-trip, matching the old
// normalizeOptionScalar behavior.
func routePathValue(src []byte, n parser.Node) (string, bool, bool) {
	if v, ok := prism.StringValue(n); ok {
		return v, false, true
	}
	if v, ok := prism.SymbolValue(n); ok {
		return v, true, true
	}
	if _, ok := n.(*parser.InterpolatedStringNode); ok {
		return normalizeOptionScalar(prism.Slice(src, n.GetLocation())), false, true
	}
	return "", false, false
}

// assocValue finds the value node for a keyword in a list of assocs.
func assocValue(assocs []*parser.AssocNode, key string) parser.Node {
	for _, a := range assocs {
		if k, ok := prism.SymbolValue(a.Key); ok && k == key {
			return a.Value
		}
	}
	return nil
}

// handleNamespace handles `namespace :name do ... end` and the inline `namespace(:name) { ... }` form, both with options.
func (p *staticParser) handleNamespace(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	line := prism.LineAt(src, call.Location.StartOffset)
	block, ok := call.Block.(*parser.BlockNode)
	if !ok {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "namespace requires a literal block: "+firstLine(src, call.Location))}}
	}
	if braceMalformed(src, block) {
		return p.malformedInlineBlock(routesPath, src, call, "namespace", frame, errs)
	}
	name, declaration, ok := parseNamespaceDeclarationAST(src, call)
	if !ok {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, declaration.err)}}
	}
	body := prism.BlockStatements(block.Body)
	if blockKind(src, block) == "brace" && !supportedInlineBody(body) {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic inline namespace block is not modeled")}}
	}
	var result StaticResult
	if declaration.unsupportedOptions {
		result.Warnings = append(result.Warnings, staticWarning(routesPath, line, "namespace options are only partially modeled"))
	}
	if declaration.emptyModule {
		result.Warnings = append(result.Warnings, staticWarning(routesPath, line, "namespace without a module depends on the Rails version, its name is used as in Rails 8.1: "+firstLine(src, call.Location)))
	}
	frame = p.scopeMatchFrame(src, prism.ArgNodes(call), namespaceRouteFrame(frame, name, declaration))
	result.append(p.walkStatements(routesPath, src, body, frame, errs))
	return result
}

// parseNamespaceDeclarationAST returns the name and options of a namespace. Like parseScopeDeclarationAST, it returns ok=false with decl.err set if they are dynamic.
func parseNamespaceDeclarationAST(src []byte, call *parser.CallNode) (string, scopeDecl, bool) {
	var d scopeDecl
	args := prism.ArgNodes(call)
	var name string
	ok := false
	if len(args) > 0 {
		name, ok = stringOrSymbol(args[0])
	}
	if !ok {
		d.err = "dynamic namespace path is not modeled: " + firstLine(src, call.Location)
		return "", d, false
	}
	if len(args) == 1 {
		return name, d, true
	}
	if len(args) > 2 || prism.KeywordAssocs(args[1]) == nil {
		d.err = "dynamic namespace options are not modeled: " + firstLine(src, call.Location)
		return "", d, false
	}
	ok = parseScopeOptionsAST(src, call, args[1], &d)
	return name, d, ok
}

// supportedInlineBody reports whether an inline block body is exactly one
// recognized route-DSL call with no nested block.
func supportedInlineBody(body []parser.Node) bool {
	if len(body) != 1 {
		return false
	}
	call, ok := body[0].(*parser.CallNode)
	if !ok {
		return false
	}
	return routeDSLNames[call.Name] && call.Block == nil
}

// malformedInlineBlock handles an unterminated inline `{...}` block. The old
// scanner emitted "malformed inline <kind> block" for the line and then
// processed the following lines at the current frame. Prism absorbs the
// following lines into the unterminated block body, so we walk only the body
// statements on lines after the block's opening line (the first statement is
// on the malformed line itself and is skipped).
func (p *staticParser) malformedInlineBlock(routesPath string, src []byte, call *parser.CallNode, kind string, frame routeFrame, errs []parser.ParseError) StaticResult {
	opening := prism.LineAt(src, call.Location.StartOffset)
	var result StaticResult
	result.Warnings = append(result.Warnings, staticWarning(routesPath, opening, "malformed inline "+kind+" block"))
	bn := call.Block.(*parser.BlockNode)
	for _, stmt := range prism.BlockStatements(bn.Body) {
		if _, missing := stmt.(*parser.MissingNode); missing {
			continue
		}
		if prism.LineAt(src, stmt.GetLocation().StartOffset) <= opening {
			continue
		}
		result.append(p.walkOne(routesPath, src, stmt, frame, errs))
	}
	return result
}

// walkBlock walks a block body under frame.
func (p *staticParser) walkBlock(routesPath string, src []byte, block parser.Node, frame routeFrame, errs []parser.ParseError) StaticResult {
	bn, ok := block.(*parser.BlockNode)
	if !ok {
		return StaticResult{}
	}
	return p.walkStatements(routesPath, src, prism.BlockStatements(bn.Body), frame, errs)
}

// handleMemberCollection handles `member do`/`collection do` and the inline
// `member { ... }`/`collection { ... }` brace forms.
func (p *staticParser) handleMemberCollection(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	kind := call.Name
	line := prism.LineAt(src, call.Location.StartOffset)
	args := prism.ArgNodes(call)

	if call.Block == nil {
		return StaticResult{}
	}
	if blockKind(src, call.Block) == "brace" {
		if braceMalformed(src, call.Block) {
			return p.malformedInlineBlock(routesPath, src, call, kind, frame, errs)
		}
		if len(args) > 0 {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic inline "+kind+" block is not modeled")}}
		}
		if !frameHasScope(frame, kind) {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, kind+" block outside a resource was skipped")}}
		}
		body := prism.BlockStatements(call.Block.(*parser.BlockNode).Body)
		if !supportedInlineBody(body) {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic inline "+kind+" block is not modeled")}}
		}
		return p.walkStatements(routesPath, src, body, memberCollectionFrame(frame, kind), errs)
	}
	// do block
	if len(args) > 0 {
		return p.walkBlock(routesPath, src, call.Block, frame, errs)
	}
	if !frameHasScope(frame, kind) {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, kind+" block outside a resource was skipped")}}
	}
	return p.walkBlock(routesPath, src, call.Block, memberCollectionFrame(frame, kind), errs)
}

func frameHasScope(frame routeFrame, kind string) bool {
	if kind == "member" {
		return frame.memberPath != ""
	}
	return frame.collectionPath != ""
}

func memberCollectionFrame(frame routeFrame, kind string) routeFrame {
	if kind == "member" {
		frame.pathPrefix = frame.memberPath
	} else {
		frame.pathPrefix = frame.collectionPath
	}
	frame.routeMode = kind
	return frame
}

// handleResources handles `resources`/`resource` declarations and their
// nested block.
func (p *staticParser) handleResources(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	names := prism.ArgNodes(call)
	line := prism.LineAt(src, call.Location.StartOffset)
	var result StaticResult
	var assocs []*parser.AssocNode
	if len(names) > 1 {
		options := names[len(names)-1]
		if assocs = prism.KeywordAssocs(options); assocs != nil {
			names = names[:len(names)-1]
		}
		if hasOptionSplat(options) || slices.ContainsFunc(assocs, hasDynamicKey) {
			result.Warnings = append(result.Warnings, staticWarning(routesPath, line, "dynamic "+call.Name+" options are not modeled: "+firstLine(src, call.Location)))
		}
	}
	if _, literal := call.Block.(*parser.BlockNode); call.Block != nil && !literal {
		result.Warnings = append(result.Warnings, staticWarning(routesPath, line, call.Name+" block is not modeled: "+firstLine(src, call.Location)))
	}

	// Like Rails, declare each name separately with the same options and block.
	for _, node := range names {
		name, ok := stringOrSymbol(node)
		if !ok {
			result.Warnings = append(result.Warnings, staticWarning(routesPath, line, "dynamic resource name was skipped: "+firstLine(src, node.GetLocation())))
			continue
		}
		declared := p.declareResource(routesPath, src, call, name, assocs, frame, errs)
		// The shared options and block are read once per name, so drop warnings they already produced.
		declared.Warnings = slices.DeleteFunc(declared.Warnings, func(w StaticWarning) bool {
			return slices.Contains(result.Warnings, w)
		})
		result.append(declared)
	}
	return result
}

// declareResource expands one name of a `resources`/`resource` declaration.
func (p *staticParser) declareResource(routesPath string, src []byte, call *parser.CallNode, name string, assocs []*parser.AssocNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	singularResource := call.Name == "resource"
	line := prism.LineAt(src, call.Location.StartOffset)
	cf := frame

	options, messages := parseResourceOptionsAST(src, call, assocs)
	var result StaticResult
	for _, message := range messages {
		result.Warnings = append(result.Warnings, staticWarning(routesPath, line, message))
	}
	if v := assocValue(assocs, "module"); v != nil {
		if module, literal := scopeScalar(src, v); literal {
			// Rails wraps the resource in `scope module:`, so nested routes are affected too.
			if module = strings.Trim(module, "/"); module != "" {
				cf.controllerPrefix += module + "/"
			}
		} else {
			result.Warnings = append(result.Warnings, staticWarning(routesPath, line, "dynamic resource module is not modeled: "+firstLine(src, call.Location)))
		}
	}

	pathSegment := name
	if options.hasPath {
		pathSegment = options.path
	}
	collectionPath := joinRoutePath(cf.pathPrefix, pathSegment)
	helperBase := name
	if options.helper != "" {
		helperBase = options.helper
	}
	// Rails gives a singular resource the plural controller but uses its name as written for helpers.
	resourceController := name
	singularName := helperBase
	collectionName := helperBase
	if singularResource {
		resourceController = p.pluralizer.Pluralize(name)
	} else {
		singularName = p.pluralizer.SingularizeLikeRails(helperBase)
		if singularName == helperBase {
			collectionName += "_index"
		}
	}
	if options.controller != "" {
		resourceController = options.controller
	}

	collectionHelper := cf.helperPrefix + collectionName
	memberHelper := cf.helperPrefix + singularName
	param := options.param
	if param == "" {
		param = "id"
	}

	memberPath := collectionPath
	nestedPath := collectionPath
	if !singularResource {
		memberPath = joinRoutePath(collectionPath, ":"+param)
		nestedPath = joinRoutePath(collectionPath, ":"+singularName+"_"+param)
	}
	ownMatch, blockMatch := p.resourceMatchFrames(src, call, assocs, cf, options.dynamic, param, singularName+"_"+param)
	blockFrame := cf
	blockFrame.match = blockMatch
	blockFrame.pathPrefix = nestedPath
	blockFrame.helperPrefix = memberHelper + "_"
	blockFrame.collectionPath = collectionPath
	blockFrame.memberPath = memberPath
	blockFrame.resourcePath = nestedPath
	blockFrame.resourceName = collectionName
	blockFrame.resourceSingular = singularName
	blockFrame.resourceParam = param
	blockFrame.collectionHelper = collectionHelper
	blockFrame.memberHelper = memberHelper
	blockFrame.routeMode = "resource"
	if singularResource {
		blockFrame.routeMode = "member" // there is no id, so Rails treats routes in the block as member routes
	}
	blockFrame.controller = resourceController

	// Rails runs the block first, then the concerns and then the resource's own routes. The first route with a helper name gets it, so walk them in that order and only list the own routes first.
	var nested, concerns StaticResult
	// Prism puts the rest of the file into a block without its closing brace, so leave that out. The syntax error is reported anyway.
	if !braceMalformed(src, call.Block) {
		nested = p.walkBlock(routesPath, src, call.Block, blockFrame, errs)
	}
	if len(options.concerns) > 0 {
		concerns = p.expandConcerns(options.concerns, routesPath, line, blockFrame)
	}

	entries := p.expandResources(
		qualifyController(cf.controllerPrefix, resourceController),
		collectionPath,
		collectionHelper,
		memberHelper,
		param,
		options.actions,
		singularResource,
	)
	location := p.locate(routesPath, src, call)
	for i := range entries {
		entries[i].Location = location
		entries[i].match = p.newRouteMatch(ownMatch)
	}
	result.Entries = append(result.Entries, entries...)
	result.append(concerns)
	result.append(nested)
	return result
}

// hasDynamicKey reports whether the key of an option is not a plain symbol.
func hasDynamicKey(a *parser.AssocNode) bool {
	_, ok := prism.SymbolValue(a.Key)
	return !ok
}

// parseResourceOptionsAST returns the options of a `resources` or `resource` call and messages about those that are not modeled. An option with a dynamic value counts as not given.
func parseResourceOptionsAST(src []byte, call *parser.CallNode, assocs []*parser.AssocNode) (resourceOptions, []string) {
	options := resourceOptions{actions: allResourceActions(call.Name == "resource")}
	var messages, unsupported, except []string
	for _, a := range assocs {
		key, ok := prism.SymbolValue(a.Key)
		if !ok {
			continue // handleResources warns about it
		}
		literal := true
		switch key {
		case "only":
			var only []string
			if only, literal = symbolList(a.Value); only != nil {
				options.actions = actionSet(only)
			}
		case "except":
			except, literal = symbolList(a.Value)
		case "concerns":
			options.concerns, literal = symbolList(a.Value)
		case "path":
			// A path overrides the segment even when it is empty (`path: ''` collapses the resource name out of the URL).
			options.path, literal = stringOrSymbol(a.Value)
			options.hasPath = literal
		case "controller":
			options.controller, literal = stringOrSymbol(a.Value)
		case "as":
			options.helper, literal = stringOrSymbol(a.Value)
		case "param":
			options.param, literal = stringOrSymbol(a.Value)
		case "module":
			// handled by declareResource
		default:
			unsupported = append(unsupported, key)
		}
		if !literal && !isNil(a.Value) {
			options.dynamic = options.dynamic || key == "only" || key == "except" || key == "path" || key == "param"
			messages = append(messages, "dynamic "+call.Name+" "+key+" is not modeled: "+firstLine(src, call.Location))
		}
	}
	for _, action := range except {
		delete(options.actions, action)
	}
	if len(unsupported) > 0 {
		messages = append(messages, call.Name+" options are only partially modeled: "+strings.Join(unsupported, ", "))
	}
	return options, messages
}

// symbolList extracts a list of names from an option value node: an ArrayNode
// of symbols/strings, or a single symbol/string. It returns false if the value
// or one of the elements is dynamic. A nil list means that none was found.
func symbolList(n parser.Node) ([]string, bool) {
	if arr, ok := n.(*parser.ArrayNode); ok {
		out := make([]string, 0, len(arr.Elements))
		literal := true
		for _, e := range arr.Elements {
			if v, ok := stringOrSymbol(e); ok {
				out = append(out, v)
			} else {
				literal = false
			}
		}
		// Without its closing bracket, the list contains the code after it. The syntax error is reported anyway.
		unclosed := arr.ClosingLoc != nil && arr.ClosingLoc.Length == 0
		return out, literal || unclosed
	}
	if v, ok := stringOrSymbol(n); ok {
		return []string{v}, true
	}
	return nil, false
}

func actionSet(actions []string) map[string]bool {
	set := make(map[string]bool, len(actions))
	for _, a := range actions {
		set[a] = true
	}
	return set
}

// handleScope handles `scope` blocks. Only `do...end` is modeled; a brace or
// missing block yields "scope requires a single-line block declaration".
func (p *staticParser) handleScope(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	line := prism.LineAt(src, call.Location.StartOffset)
	if blockKind(src, call.Block) != "do" {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "scope requires a single-line block declaration: "+firstLine(src, call.Location))}}
	}
	args := prism.ArgNodes(call)
	declaration, ok := parseScopeDeclarationAST(src, call, args, line)
	if !ok {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, declaration.err)}}
	}
	cf := frame
	f := cf
	if declaration.hasPath {
		if cf.collectionPath != "" {
			applyResourceScopePath(&f, declaration.path)
		} else {
			f.pathPrefix = joinRoutePath(cf.pathPrefix, declaration.path)
		}
	}
	if declaration.hasModule {
		f.controllerPrefix = cf.controllerPrefix + strings.Trim(declaration.module, "/") + "/"
	}
	if declaration.hasHelper {
		if cf.collectionPath != "" {
			applyResourceScopeHelper(&f, declaration.helper)
		} else {
			f.helperPrefix = cf.helperPrefix + declaration.helper + "_"
		}
	}
	if declaration.hasController {
		f.controller = declaration.controller
	}
	f = p.scopeMatchFrame(src, args, f)
	var result StaticResult
	if declaration.unsupportedOptions {
		result.Warnings = append(result.Warnings, staticWarning(routesPath, line, "scope options are only partially modeled"))
	}
	result.append(p.walkBlock(routesPath, src, call.Block, f, errs))
	return result
}

type scopeDecl struct {
	path, module, helper, controller                                 string
	hasPath, hasModule, hasHelper, hasController, unsupportedOptions bool
	emptyModule                                                      bool // `module:` of a namespace is nil or false
	err                                                              string
}

// parseScopeDeclarationAST builds a scope declaration from the call args.
// Returns ok=false with decl.err set on the dynamic/conflict errors that the
// old parser surfaced (and which caused the block to be skipped).
func parseScopeDeclarationAST(src []byte, call *parser.CallNode, args []parser.Node, line int) (scopeDecl, bool) {
	var d scopeDecl
	var options parser.Node
	if len(args) >= 1 {
		if prism.KeywordAssocs(args[0]) != nil {
			options = args[0]
		} else {
			v, literal := scopeScalar(src, args[0])
			if !literal {
				d.err = "dynamic scope path is not modeled: " + firstLine(src, call.Location)
				return d, false
			}
			d.path, d.hasPath = v, true
			if len(args) >= 2 {
				options = args[1]
			}
		}
	}
	ok := parseScopeOptionsAST(src, call, options, &d)
	return d, ok
}

// parseScopeOptionsAST adds the options of a `scope` or `namespace` call to d. It returns false with d.err set if they are dynamic or in conflict with a positional path.
func parseScopeOptionsAST(src []byte, call *parser.CallNode, options parser.Node, d *scopeDecl) bool {
	if hasOptionSplat(options) {
		d.err = "dynamic " + call.Name + " options are not modeled: " + firstLine(src, call.Location)
		return false
	}
	for _, a := range prism.KeywordAssocs(options) {
		key, _ := prism.SymbolValue(a.Key)
		var value *string
		var present *bool
		switch key {
		case "path":
			if d.hasPath {
				d.err = call.Name + " has conflicting positional and path options: " + firstLine(src, call.Location)
				return false
			}
			value, present = &d.path, &d.hasPath
		case "module":
			value, present = &d.module, &d.hasModule
		case "as":
			value, present = &d.helper, &d.hasHelper
		case "controller":
			value, present = &d.controller, &d.hasController
		default:
			d.unsupportedOptions = true
			continue
		}
		if call.Name == "namespace" {
			_, isFalse := a.Value.(*parser.FalseNode)
			if key == "module" && (isFalse || isNil(a.Value)) {
				d.emptyModule = true
				continue
			}
			if isNil(a.Value) {
				*present = true
				continue
			}
		}
		v, literal := scopeScalar(src, a.Value)
		if !literal {
			d.err = "dynamic " + call.Name + " " + key + " is not modeled: " + firstLine(src, call.Location)
			return false
		}
		*value, *present = v, true
	}
	return true
}

// hasOptionSplat reports whether an options hash contains `**options`.
func hasOptionSplat(n parser.Node) bool {
	var elements []parser.Node
	switch h := n.(type) {
	case *parser.KeywordHashNode:
		elements = h.Elements
	case *parser.HashNode:
		elements = h.Elements
	}
	return slices.ContainsFunc(elements, func(e parser.Node) bool {
		_, ok := e.(*parser.AssocSplatNode)
		return ok
	})
}

// scopeScalar accepts a plain string or symbol scope value; interpolated
// strings and anything else are not literal.
func scopeScalar(src []byte, n parser.Node) (string, bool) {
	if v, ok := prism.StringValue(n); ok {
		return v, true
	}
	if v, ok := prism.SymbolValue(n); ok {
		return v, true
	}
	return "", false
}

// handleController handles `controller :name do ... end`.
func (p *staticParser) handleController(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	line := prism.LineAt(src, call.Location.StartOffset)
	if blockKind(src, call.Block) != "do" {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "controller requires a single-line block declaration: "+firstLine(src, call.Location))}}
	}
	args := prism.ArgNodes(call)
	if len(args) != 1 {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic controller block is not modeled: "+firstLine(src, call.Location))}}
	}
	controller, literal := scopeScalar(src, args[0])
	if !literal || controller == "" {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic controller block is not modeled: "+firstLine(src, call.Location))}}
	}
	cf := frame
	f := cf
	f.controller = controller
	return p.walkBlock(routesPath, src, call.Block, f, errs)
}

// handleRoot handles `root "c#a"` and `root to: ...`. Rails treats it as a GET route for "/" with the name `root`, so only the differences from verb routes are handled here.
func (p *staticParser) handleRoot(routesPath string, src []byte, call *parser.CallNode, frame routeFrame) StaticResult {
	args := prism.ArgNodes(call)
	if len(args) == 0 {
		return StaticResult{}
	}
	line := prism.LineAt(src, call.Location.StartOffset)
	declaration := verbDeclaration{verb: "GET", routePath: "/", helper: "root", hasHelper: true}
	var targetNode parser.Node
	assocs := prism.KeywordAssocs(args[0])
	if assocs == nil {
		targetNode = args[0]
		if len(args) > 1 {
			assocs = prism.KeywordAssocs(args[1])
		}
	}
	if toNode := parseVerbOptionsAST(src, assocs, &declaration); targetNode == nil {
		targetNode = toNode
	}
	if viaNode := assocValue(assocs, "via"); viaNode != nil {
		verb, err := parseViaAST(call.Name, viaNode)
		if err != nil {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, err.Error())}}
		}
		declaration.verb = verb
	}
	if frame.routeMode == "resource" && declaration.on == "" {
		declaration.on = "root"
	}
	result := p.addVerbRoute(routesPath, src, call, declaration, targetNode, frame)
	for i := range result.Entries {
		result.Entries[i].URIPattern = rootRoutePath(result.Entries[i].URIPattern)
	}
	return result
}

// handleMount handles `mount Target => "/path"`, `mount Target, at: "/path",
// as: :name`, postfix `if`/`unless` modifiers (delegated by
// handleConditional), and the dynamic/malformed cases.
func (p *staticParser) handleMount(routesPath string, src []byte, call *parser.CallNode, frame routeFrame) StaticResult {
	line := prism.LineAt(src, call.Location.StartOffset)
	args := prism.ArgNodes(call)

	var targetNode, pathNode, asNode parser.Node
	if len(args) > 0 {
		if assocs := prism.KeywordAssocs(args[0]); len(assocs) >= 1 {
			// Hash-rocket form: Target => "/path" [, as: :name]
			targetNode = assocs[0].Key
			pathNode = assocs[0].Value
			if len(assocs) > 1 {
				asNode = assocValue(assocs[1:], "as")
			}
		} else {
			targetNode = args[0]
			if len(args) >= 2 {
				assocs := prism.KeywordAssocs(args[1])
				pathNode = assocValue(assocs, "at")
				asNode = assocValue(assocs, "as")
				if len(assocs) > 0 {
					for _, a := range assocs {
						if k, _ := prism.SymbolValue(a.Key); k != "at" && k != "as" {
							return p.mountError(routesPath, line, "mount options are only partially modeled", call)
						}
					}
				}
			}
		}
	}

	target, receiverTarget, dynamic := classifyMountTarget(src, targetNode)
	if dynamic {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic mount target is not modeled: "+firstLine(src, call.Location))}}
	}
	// Mount does not span continuation lines: only an `at` value on the same
	// line as the call counts. A path on a later line (e.g. `mount X,\n  at:
	// "/y"`) is treated as absent, matching the old line scanner.
	path, pathOK := mountPath(src, pathNode, line, call)
	if !pathOK {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "mount route requires a static at option: "+firstLine(src, call.Location))}}
	}

	declaration := mountDeclaration{
		target:         target,
		path:           path,
		receiverTarget: receiverTarget,
	}
	if asNode != nil {
		declaration.hasHelper = true
		if _, ok := asNode.(*parser.NilNode); ok {
			// nil => no helper
		} else if v, ok := prism.SymbolValue(asNode); ok {
			declaration.helper = v
		} else if v, ok := prism.StringValue(asNode); ok {
			declaration.helper = v
		} else {
			return p.mountError(routesPath, line, "mount options are only partially modeled", call)
		}
	}
	entry := resolveMountDeclaration(declaration, frame)
	p.reserveHelper(entry.Prefix)
	entry.Location = p.locate(routesPath, src, call)
	if entry.match = p.newRouteMatch(frame.match); entry.match != nil {
		entry.match.mount = true
		for _, arg := range args {
			p.addRouteOptions(src, prism.KeywordAssocs(arg), &entry.match.frameMatch)
		}
	}
	return StaticResult{Entries: []RouteEntry{entry}}
}

func (p *staticParser) mountError(routesPath string, line int, msg string, call *parser.CallNode) StaticResult {
	// An unsupported-options mount still emits its entry first, then the
	// warning, matching the old ordering. Re-resolve is avoided by returning
	// only the warning here; the entry path is not modeled for these cases.
	return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, msg)}}
}

// mountPath extracts a static mount path on the same line as the call.
func mountPath(src []byte, n parser.Node, callLine int, call *parser.CallNode) (string, bool) {
	if n == nil {
		return "", false
	}
	if prism.LineAt(src, n.GetLocation().StartOffset) != callLine {
		return "", false
	}
	if v, ok := prism.StringValue(n); ok {
		return v, true
	}
	return "", false
}

// classifyMountTarget classifies a mount target node into a constant or
// receiver target (modeled) versus dynamic.
func classifyMountTarget(src []byte, n parser.Node) (target string, receiverTarget bool, dynamic bool) {
	switch v := n.(type) {
	case *parser.ConstantReadNode:
		return v.Name, false, false
	case *parser.ConstantPathNode:
		return prism.Slice(src, v.Location), false, false
	case *parser.CallNode:
		if v.Receiver != nil && len(prism.ArgNodes(v)) == 0 {
			return prism.Slice(src, v.Location), true, false
		}
		return "", false, true
	default:
		return "", false, true
	}
}

// handleDraw handles `draw :name`/`draw "name"` invocations and the outer
// `Rails.application.routes.draw do ... end` wrapper.
func (p *staticParser) handleDraw(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	args := prism.ArgNodes(call)
	line := prism.LineAt(src, call.Location.StartOffset)
	if len(args) >= 1 {
		name, ok := stringOrSymbol(args[0])
		if !ok {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic draw target is not modeled: "+firstLine(src, call.Location))}}
		}
		if !reDrawName.MatchString(name) {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "unsafe or unsupported draw target: "+firstLine(src, call.Location))}}
		}
		for _, segment := range strings.Split(name, "/") {
			if segment == "" || segment == "." || segment == ".." {
				return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "unsafe or unsupported draw target: "+firstLine(src, call.Location))}}
			}
		}
		drawPath, err := p.resolveDrawPath(name)
		if err != nil {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, err.Error())}}
		}
		canonicalDrawPath := drawPath
		if resolved, evalErr := filepath.EvalSymlinks(drawPath); evalErr == nil {
			canonicalDrawPath = resolved
		}
		if p.active[canonicalDrawPath] {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "cyclic draw was skipped: "+name)}}
		}
		drawn, drawErr := p.parseFileAST(drawPath, frame)
		if drawErr != nil {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "drawn route file could not be read: "+drawErr.Error())}}
		}
		return drawn
	}
	if call.Block != nil {
		return p.walkBlock(routesPath, src, call.Block, frame, errs)
	}
	return StaticResult{}
}

// handleConcern handles `concern :name do ... end` definitions.
func (p *staticParser) handleConcern(routesPath string, src []byte, call *parser.CallNode, frame routeFrame) StaticResult {
	args := prism.ArgNodes(call)
	line := prism.LineAt(src, call.Location.StartOffset)

	if len(args) == 0 {
		return StaticResult{}
	}
	name, ok := prism.SymbolValue(args[0])
	if !ok {
		// reConcernAny path: dynamic concern definition; consume the block.
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic route concern definition is not modeled: "+firstLine(src, call.Location))}}
	}
	if blockKind(src, call.Block) != "do" {
		// No block (or a brace block, which the old scanner did not treat as a
		// concern body): callable/dynamic concern.
		p.concerns[name] = routeConcern{path: routesPath, supported: false}
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "callable or dynamic route concern is not modeled: "+name)}}
	}
	bn := call.Block.(*parser.BlockNode)
	if bn.ClosingLoc.Length == 0 {
		p.concerns[name] = routeConcern{path: routesPath, supported: false}
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "unterminated route concern: "+name)}}
	}
	if len(args) > 1 || bn.Parameters != nil {
		p.concerns[name] = routeConcern{path: routesPath, supported: false}
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "parameterized route concern is not modeled: "+name)}}
	}
	p.concerns[name] = routeConcern{
		path:      routesPath,
		src:       src,
		nodes:     prism.BlockStatements(bn.Body),
		supported: true,
	}
	return StaticResult{}
}

// handleConcerns handles `concerns :name, :other` and `concerns [:name, :other]`
// invocations, optionally with a trailing options hash.
func (p *staticParser) handleConcerns(routesPath string, src []byte, call *parser.CallNode, frame routeFrame) StaticResult {
	args := prism.ArgNodes(call)
	line := prism.LineAt(src, call.Location.StartOffset)
	var names []string
	hasOptions := false
	for _, a := range args {
		if assocs := prism.KeywordAssocs(a); assocs != nil {
			hasOptions = true
			continue
		}
		if v, ok := prism.SymbolValue(a); ok {
			names = append(names, v)
			continue
		}
		if arr, ok := a.(*parser.ArrayNode); ok {
			for _, e := range arr.Elements {
				if v, ok := prism.SymbolValue(e); ok {
					names = append(names, v)
				} else {
					return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic route concern name is not modeled: "+firstLine(src, call.Location))}}
				}
			}
			continue
		}
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "dynamic route concern name is not modeled: "+firstLine(src, call.Location))}}
	}
	if len(names) == 0 {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "route concern invocation has no names")}}
	}
	var result StaticResult
	if hasOptions {
		result.Warnings = append(result.Warnings, staticWarning(routesPath, line, "route concern invocation options are not modeled"))
	}
	result.append(p.expandConcerns(names, routesPath, line, frame))
	return result
}

// handleVerb handles get/post/put/patch/delete/match route declarations.
func (p *staticParser) handleVerb(routesPath string, src []byte, call *parser.CallNode, frame routeFrame, errs []parser.ParseError) StaticResult {
	line := prism.LineAt(src, call.Location.StartOffset)
	if _, ok := unterminatedVerb(src, call, errs); ok {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "unterminated multiline route declaration")}}
	}

	args := prism.ArgNodes(call)
	if len(args) == 0 {
		return StaticResult{}
	}
	declaration := verbDeclaration{verb: strings.ToUpper(call.Name)}

	var pathNode, targetNode parser.Node
	var optionAssocs []*parser.AssocNode

	if assocs := prism.KeywordAssocs(args[0]); assocs != nil {
		// Hash-rocket form: "path" => "c#a", :as => "name", ...
		if len(assocs) == 0 {
			return StaticResult{}
		}
		pathNode = assocs[0].Key
		targetNode = assocs[0].Value
		optionAssocs = assocs[1:]
	} else {
		pathNode = args[0]
		if len(args) >= 2 {
			optionAssocs = prism.KeywordAssocs(args[1])
		}
	}

	routePath, symbolic, ok := routePathValue(src, pathNode)
	if !ok {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, "unsupported verb route syntax: "+firstLine(src, call.Location))}}
	}
	declaration.routePath = routePath
	declaration.symbolic = symbolic
	_, declaration.dynamicPath = pathNode.(*parser.InterpolatedStringNode)

	toNode := parseVerbOptionsAST(src, optionAssocs, &declaration)

	if call.Name == "match" {
		viaNode := assocValue(optionAssocs, "via")
		verb, err := parseViaAST(call.Name, viaNode)
		if err != nil {
			return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, err.Error())}}
		}
		declaration.verb = verb
	}

	// As the value of the path, a symbol names the action and a string without "#" the controller.
	if v, ok := stringOrSymbol(targetNode); ok && !strings.Contains(v, "#") {
		if _, isSymbol := prism.SymbolValue(targetNode); isSymbol {
			if declaration.action == "" {
				declaration.action = v
			}
		} else if declaration.controller == "" {
			declaration.controller = v
		}
		targetNode = nil
	}
	if targetNode == nil {
		targetNode = toNode
	}
	return p.addVerbRoute(routesPath, src, call, declaration, targetNode, frame)
}

// parseVerbOptionsAST adds the options of a verb route to declaration and returns the value of `to:`, or nil if there is none.
func parseVerbOptionsAST(src []byte, assocs []*parser.AssocNode, declaration *verbDeclaration) parser.Node {
	var toNode parser.Node
	declaration.options = assocs
	for _, a := range assocs {
		key, _ := prism.SymbolValue(a.Key)
		switch key {
		case "to":
			toNode = a.Value
		case "controller":
			declaration.controller = optionScalar(src, a.Value)
		case "action":
			declaration.action = optionScalar(src, a.Value)
		case "as":
			declaration.hasHelper = true
			if v, ok := stringOrSymbol(a.Value); ok {
				declaration.helper = normalizeHelper(v)
			} else {
				declaration.helper = optionScalar(src, a.Value)
				declaration.dynamicHelper = !isNil(a.Value)
			}
		case "on":
			declaration.on = scalar(src, a.Value)
		case "constraints":
			declaration.constraints, declaration.constraintGap = parsePathConstraintsAST(src, a.Value)
		case "via":
			// handled for match and root; ignored for other verbs
		case "path", "defaults", "anchor", "internal":
			// Rails never uses these as constraints, even if the path has such a parameter.
		default:
			if isConstraintKey(key) && mayBeRegexp(a.Value) {
				value, _ := constraintRegexp(src, a.Value)
				declaration.directConstraints = append(declaration.directConstraints, pathConstraint{key: key, value: value})
			}
		}
	}
	return toNode
}

// addVerbRoute resolves a declaration with an optional target and returns its route.
func (p *staticParser) addVerbRoute(routesPath string, src []byte, call *parser.CallNode, declaration verbDeclaration, targetNode parser.Node, frame routeFrame) StaticResult {
	line := prism.LineAt(src, call.Location.StartOffset)
	if targetNode != nil && applyTarget(src, targetNode, &declaration) {
		// applyTarget already set declaration.dynamic.
		message := "dynamic route target is not modeled: " + firstLine(src, call.Location)
		if declaration.dynamicRedirect {
			message = "dynamic redirect target is not modeled: " + firstLine(src, call.Location)
		}
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, message)}}
	}

	entry, constraintWarning, resolveErr := resolveVerbDeclaration(declaration, frame)
	if resolveErr != nil {
		return StaticResult{Warnings: []StaticWarning{staticWarning(routesPath, line, resolveErr.Error())}}
	}
	entry.Location = p.locate(routesPath, src, call)
	entry.match = p.verbRouteMatch(src, call, declaration, frame)
	if !declaration.hasHelper {
		entry.Prefix = p.claimHelper(entry.Prefix)
	} else if !declaration.dynamicHelper {
		p.reserveHelper(entry.Prefix)
	}
	var result StaticResult
	result.Entries = append(result.Entries, entry)
	if constraintWarning != "" {
		result.Warnings = append(result.Warnings, staticWarning(routesPath, line, constraintWarning))
	}
	return result
}

// unterminatedVerb detects the `get "/path",` form whose continuation never
// arrives (a parse error sits at the call's end offset).
func unterminatedVerb(src []byte, call *parser.CallNode, errs []parser.ParseError) (int, bool) {
	end := call.Location.StartOffset + call.Location.Length
	for _, e := range errs {
		if e.Type == "expect_argument" && e.Location.StartOffset == end {
			return e.Location.StartOffset, true
		}
	}
	return 0, false
}

// applyTarget sets the declaration target or redirect from a target node. It
// returns true when the target is dynamic (and the caller should warn).
func applyTarget(src []byte, n parser.Node, declaration *verbDeclaration) bool {
	switch v := n.(type) {
	case *parser.StringNode:
		declaration.target = v.Unescaped.Value
	case *parser.SymbolNode:
		declaration.target = v.Unescaped.Value
	case *parser.InterpolatedStringNode:
		declaration.target = normalizeOptionScalar(prism.Slice(src, v.Location))
	case *parser.CallNode:
		if v.Name == "redirect" {
			rd, ok := parseRedirectAST(src, v)
			if !ok {
				declaration.dynamic = true
				declaration.dynamicRedirect = true
				return true
			}
			declaration.redirect = &rd
		} else {
			declaration.dynamic = true
			return true
		}
	default:
		// Lambda, local variable, etc.
		declaration.dynamic = true
		return true
	}
	return false
}

// parseRedirectAST validates a redirect(...) call into a redirectDeclaration.
// Returns false for any dynamic/malformed redirect.
func parseRedirectAST(src []byte, call *parser.CallNode) (redirectDeclaration, bool) {
	if call.Block != nil {
		return redirectDeclaration{}, false
	}
	args := prism.ArgNodes(call)
	if len(args) == 0 {
		return redirectDeclaration{}, false
	}
	dest, ok := prism.StringValue(args[0])
	if !ok {
		return redirectDeclaration{}, false
	}
	redirect := redirectDeclaration{destination: dest, status: 301}
	if len(args) >= 2 {
		assocs := prism.KeywordAssocs(args[1])
		if len(assocs) == 0 {
			return redirectDeclaration{}, false
		}
		for _, a := range assocs {
			key, _ := prism.SymbolValue(a.Key)
			if key != "status" {
				return redirectDeclaration{}, false
			}
			iv, ok := a.Value.(*parser.IntegerNode)
			if !ok || iv.Value < 100 || iv.Value > 999 {
				return redirectDeclaration{}, false
			}
			redirect.status = int(iv.Value)
		}
	}
	return redirect, true
}

// parseViaAST validates a `via:` option node into a verb string (joined
// with "|"), or returns an error matching the old parseMatchVia messages. The
// via value may be a symbol, string, bareword call, or an array of those; a
// nil node is absent (requires a static via), an empty array is an empty via.
func parseViaAST(routeKind string, n parser.Node) (string, error) {
	methods := viaMethodNames(n)
	if methods == nil {
		return "", fmt.Errorf("%s route requires a static via option", routeKind)
	}
	if len(methods) == 0 {
		return "", fmt.Errorf("%s route has an empty via option", routeKind)
	}
	if len(methods) == 1 && methods[0] == "all" {
		return "", nil
	}
	valid := map[string]bool{"get": true, "head": true, "post": true, "patch": true, "put": true, "delete": true, "options": true}
	var verbs []string
	for _, method := range methods {
		method = strings.ToLower(method)
		if !valid[method] {
			return "", fmt.Errorf("%s route has unsupported via method: %s", routeKind, method)
		}
		verbs = append(verbs, strings.ToUpper(method))
	}
	return strings.Join(verbs, "|"), nil
}

// viaMethodNames extracts via method names from a via option node: a single
// symbol/string/bareword, or an array of them. It returns nil for an absent or
// non-static via (so the caller emits the "requires a static via" warning), and
// a non-nil empty slice for an empty array (so the caller emits "empty via").
func viaMethodNames(n parser.Node) []string {
	if n == nil {
		return nil
	}
	if arr, ok := n.(*parser.ArrayNode); ok {
		out := make([]string, 0, len(arr.Elements))
		for _, e := range arr.Elements {
			name, ok := viaScalarName(e)
			if !ok {
				return nil
			}
			out = append(out, name)
		}
		return out
	}
	name, ok := viaScalarName(n)
	if !ok {
		return nil
	}
	return []string{name}
}

// viaScalarName returns the method name carried by a single via item: a
// symbol, a plain string, or a bareword call (e.g. `methods`).
func viaScalarName(n parser.Node) (string, bool) {
	if v, ok := prism.SymbolValue(n); ok {
		return v, true
	}
	if v, ok := prism.StringValue(n); ok {
		return v, true
	}
	if c, ok := n.(*parser.CallNode); ok && c.Receiver == nil && len(prism.ArgNodes(c)) == 0 {
		return c.Name, true
	}
	return "", false
}

// parsePathConstraintsAST extracts static path constraints from a constraints
// option value. Constraints with an unreadable value have none, and gap reports
// everything else that is not modeled.
func parsePathConstraintsAST(src []byte, n parser.Node) (constraints []pathConstraint, gap bool) {
	hash, ok := n.(*parser.HashNode)
	if !ok {
		// constraints: <CallNode|Lambda|...> -> not a hash; gap, not modeled.
		return nil, true
	}
	if hash.ClosingLoc.Length == 0 {
		// Unterminated constraint hash.
		return nil, true
	}
	for _, e := range hash.Elements {
		assoc, ok := e.(*parser.AssocNode)
		if !ok {
			gap = true
			continue
		}
		key, ok := prism.SymbolValue(assoc.Key)
		if !ok || !isConstraintKey(key) {
			gap = true
			continue
		}
		value, _ := constraintRegexp(src, assoc.Value)
		constraints = append(constraints, pathConstraint{key: key, value: value})
	}
	if len(constraints) == 0 {
		gap = true
	}
	return constraints, gap
}

// mayBeRegexp reports whether the value of a route option can be a regular expression. Rails uses all other values as defaults.
func mayBeRegexp(n parser.Node) bool {
	switch n.(type) {
	case *parser.StringNode, *parser.InterpolatedStringNode, *parser.SymbolNode, *parser.InterpolatedSymbolNode,
		*parser.IntegerNode, *parser.FloatNode, *parser.TrueNode, *parser.FalseNode, *parser.NilNode,
		*parser.ArrayNode, *parser.HashNode, *parser.RangeNode, *parser.LambdaNode:
		return false
	}
	return true
}

// constraintRegexp returns the source slice of a static regular expression
// constraint and true; interpolated regexps, strings, and anything else are
// not static.
func constraintRegexp(src []byte, n parser.Node) (string, bool) {
	if _, ok := n.(*parser.RegularExpressionNode); ok {
		value := prism.Slice(src, n.GetLocation())
		if isStaticConstraintRegexp(value) {
			return value, true
		}
		return "", false
	}
	return "", false
}
