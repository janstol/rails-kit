package routes

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

// Regular expressions retained by the AST driver: reDrawName validates draw
// targets, reAcronymWord/reWordCase drive underscoreMountTarget's camelCase
// splitting.
var (
	reDrawName    = regexp.MustCompile(`^[A-Za-z0-9_/-]+$`)
	reAcronymWord = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
	reWordCase    = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

// routeFrame holds URL, controller, helper, and resource context for a block.
type routeFrame struct {
	depth            int
	pathPrefix       string
	controllerPrefix string
	helperPrefix     string

	collectionPath   string // set inside a resource, also in the namespaces nested in it
	memberPath       string
	resourcePath     string
	resourceName     string // name in collection helpers, such as "posts" or "news_index"
	resourceSingular string
	resourceParam    string
	collectionHelper string
	memberHelper     string
	routeMode        string
	controller       string // default controller without its module, which each route adds from controllerPrefix

	match frameMatch // what decides whether routes in the block match a request, besides their paths
}

// StaticWarning describes route syntax that the approximate parser skipped or
// only partially modeled.
type StaticWarning struct {
	Path    string
	Line    int
	Message string
}

// StaticResult contains parsed routes and non-fatal approximation warnings.
type StaticResult struct {
	Entries  []RouteEntry
	Warnings []StaticWarning
	// SyntaxErrors lists the Ruby syntax errors of all route files in the order the files were read. Only ParseStaticDetailed sets it.
	SyntaxErrors []StaticWarning
}

type resourceOptions struct {
	path       string
	hasPath    bool
	controller string
	helper     string
	param      string
	concerns   []string
	actions    map[string]bool
	dynamic    bool // options that decide which routes and paths there are could not be read
}

type verbDeclaration struct {
	verb          string
	routePath     string
	symbolic      bool
	target        string
	redirect      *redirectDeclaration
	controller    string
	action        string
	helper        string // from `as:`, empty for `as: nil`
	hasHelper     bool
	dynamicHelper bool // helper is the source text of a value that is not a literal
	dynamicPath   bool
	on            string
	// directConstraints are options such as `id: /\d+/`. Only the final path tells which of them are parameters.
	directConstraints []pathConstraint
	constraints       []pathConstraint
	constraintGap     bool
	dynamic           bool
	dynamicRedirect   bool
	options           []*parser.AssocNode
}

type pathConstraint struct {
	key   string
	value string // empty if the value cannot be read
}

type redirectDeclaration struct {
	destination string
	status      int
}

type mountDeclaration struct {
	target         string
	path           string
	helper         string
	hasHelper      bool
	receiverTarget bool
}

type staticParser struct {
	pluralizer    *pluralize.Pluralizer
	drawRoot      string
	active        map[string]bool
	concerns      map[string]routeConcern
	activeConcern map[string]bool
	usedHelpers   map[string]bool // helper names of the routes so far, in all files
	prismParser   *prism.Parser
	ctx           context.Context
	syntaxErrors  []StaticWarning
	locationRoot  string // absolute root for paths in locations, empty when they are not recorded
	recordMatch   bool   // set RouteEntry.match
	lastID        int    // last number given out by nextID
}
type routeConcern struct {
	path      string
	src       []byte
	nodes     []parser.Node
	supported bool
}

// ParseStatic parses config/routes.rb and returns route entries.
func ParseStatic(routesPath string, p *pluralize.Pluralizer) ([]RouteEntry, error) {
	result, err := ParseStaticDetailed(routesPath, p)
	if err != nil {
		return nil, err
	}
	return result.Entries, nil
}

// ParseStaticDetailed parses config/routes.rb and returns routes plus approximation warnings.
func ParseStaticDetailed(routesPath string, p *pluralize.Pluralizer) (StaticResult, error) {
	return parseStatic(routesPath, "", false, p)
}

// ParseStaticWithLocations is ParseStaticDetailed that also sets the location of every route, with paths relative to railsRoot.
func ParseStaticWithLocations(routesPath, railsRoot string, p *pluralize.Pluralizer) (StaticResult, error) {
	return parseStaticAt(routesPath, railsRoot, false, p)
}

// ParseStaticForShadowing is ParseStaticWithLocations that also records what FindShadowed needs.
func ParseStaticForShadowing(routesPath, railsRoot string, p *pluralize.Pluralizer) (StaticResult, error) {
	return parseStaticAt(routesPath, railsRoot, true, p)
}

func parseStaticAt(routesPath, railsRoot string, recordMatch bool, p *pluralize.Pluralizer) (StaticResult, error) {
	root, err := filepath.Abs(railsRoot)
	if err != nil {
		return StaticResult{}, fmt.Errorf("resolving Rails root: %w", err)
	}
	return parseStatic(routesPath, root, recordMatch, p)
}

func parseStatic(routesPath, locationRoot string, recordMatch bool, p *pluralize.Pluralizer) (StaticResult, error) {
	drawRoot, err := filepath.Abs(filepath.Join(filepath.Dir(routesPath), "routes"))
	if err != nil {
		return StaticResult{}, fmt.Errorf("resolving routes directory: %w", err)
	}
	ctx := context.Background()
	prismParser, err := prism.NewParser(ctx)
	if err != nil {
		return StaticResult{}, fmt.Errorf("creating prism parser: %w", err)
	}
	defer prismParser.Close(ctx) //nolint:errcheck // one-shot parser teardown, nothing left to do with a close error
	sp := staticParser{
		pluralizer:    p,
		drawRoot:      drawRoot,
		active:        make(map[string]bool),
		concerns:      make(map[string]routeConcern),
		activeConcern: make(map[string]bool),
		usedHelpers:   make(map[string]bool),
		prismParser:   prismParser,
		ctx:           ctx,
		locationRoot:  locationRoot,
		recordMatch:   recordMatch,
	}
	result, err := sp.parseFileAST(routesPath, routeFrame{depth: -1})
	result.SyntaxErrors = sp.syntaxErrors
	return result, err
}

// locate returns the location of a call that declares routes, or nil when locations are not recorded. A block is left out, because the routes in it have their own locations.
func (p *staticParser) locate(routesPath string, src []byte, call *parser.CallNode) *source.Location {
	if p.locationRoot == "" {
		return nil
	}
	// config/routes.rb can have a relative path while drawn files always have an absolute one.
	if abs, err := filepath.Abs(routesPath); err == nil {
		routesPath = abs
	}
	loc := call.Location
	if block, ok := call.Block.(*parser.BlockNode); ok {
		loc.Length = block.OpeningLoc.StartOffset - loc.StartOffset
	}
	location := prism.Locate(source.RelPath(p.locationRoot, routesPath), src, loc)
	return &location
}

func namespaceRouteFrame(frame routeFrame, name string, declaration scopeDecl) routeFrame {
	path, module, helper := name, name, name
	if declaration.hasPath {
		path = declaration.path
	}
	if declaration.hasModule {
		module = declaration.module
	}
	if declaration.hasHelper {
		helper = declaration.helper
	}
	frame.pathPrefix = joinRoutePath(frame.pathPrefix, path)
	if module = strings.Trim(module, "/"); module != "" {
		frame.controllerPrefix += module + "/"
	}
	// Inside another prefix, Rails keeps the separator of an empty name: "admin__ping".
	if helper != "" || frame.helperPrefix != "" {
		frame.helperPrefix += helper + "_"
	}
	if declaration.hasController {
		frame.controller = declaration.controller
	}
	frame.routeMode = ""
	return frame
}

func (p *staticParser) expandConcerns(names []string, routesPath string, lineNumber int, frame routeFrame) StaticResult {
	var result StaticResult
	for _, name := range names {
		concern, ok := p.concerns[name]
		if !ok {
			result.Warnings = append(result.Warnings, staticWarning(routesPath, lineNumber, "route concern was not found: "+name))
			continue
		}
		if !concern.supported {
			continue
		}
		if p.activeConcern[name] {
			result.Warnings = append(result.Warnings, staticWarning(routesPath, lineNumber, "cyclic route concern was skipped: "+name))
			continue
		}

		p.activeConcern[name] = true
		expanded := p.walkStatements(concern.path, concern.src, concern.nodes, frame, nil)
		delete(p.activeConcern, name)
		result.Entries = append(result.Entries, expanded.Entries...)
		result.Warnings = append(result.Warnings, expanded.Warnings...)
	}
	return result
}
func (p *staticParser) resolveDrawPath(name string) (string, error) {
	candidate := filepath.Clean(filepath.Join(p.drawRoot, filepath.FromSlash(name)+".rb"))
	if !pathWithin(p.drawRoot, candidate) {
		return "", fmt.Errorf("draw target escapes config/routes: %s", name)
	}

	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return candidate, nil
	}
	resolvedRoot := p.drawRoot
	if root, rootErr := filepath.EvalSymlinks(p.drawRoot); rootErr == nil {
		resolvedRoot = root
	}
	if !pathWithin(resolvedRoot, resolved) {
		return "", fmt.Errorf("draw target escapes config/routes through a symlink: %s", name)
	}
	return candidate, nil
}

func pathWithin(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func allResourceActions(singular bool) map[string]bool {
	actions := []string{"index", "new", "create", "show", "edit", "update", "destroy"}
	if singular {
		actions = actions[1:]
	}
	result := make(map[string]bool, len(actions))
	for _, action := range actions {
		result[action] = true
	}
	return result
}
func normalizeOptionScalar(raw string) string {
	return strings.Trim(strings.TrimSpace(raw), ":\"' ")
}

func applyResourceScopePath(frame *routeFrame, scopePath string) {
	collectionPath := frame.collectionPath
	separator := strings.LastIndex(strings.TrimSuffix(collectionPath, "/"), "/")
	parentPath := ""
	resourceSegment := strings.Trim(collectionPath, "/")
	if separator >= 0 {
		parentPath = collectionPath[:separator]
		resourceSegment = collectionPath[separator+1:]
	}
	scopedCollection := joinRoutePath(joinRoutePath(parentPath, scopePath), resourceSegment)
	replacePrefix := func(path string) string {
		if path == collectionPath {
			return scopedCollection
		}
		if strings.HasPrefix(path, collectionPath+"/") {
			return scopedCollection + strings.TrimPrefix(path, collectionPath)
		}
		return path
	}
	frame.pathPrefix = replacePrefix(frame.pathPrefix)
	frame.collectionPath = scopedCollection
	frame.memberPath = replacePrefix(frame.memberPath)
	frame.resourcePath = replacePrefix(frame.resourcePath)
}

func applyResourceScopeHelper(frame *routeFrame, helper string) {
	parentPrefix := strings.TrimSuffix(frame.memberHelper, frame.resourceSingular)
	scopedBase := parentPrefix + helper + "_" + frame.resourceSingular
	frame.memberHelper = scopedBase
	frame.collectionHelper = parentPrefix + helper + "_" + frame.resourceName
	frame.helperPrefix = scopedBase + "_"
}
func resolveMountDeclaration(declaration mountDeclaration, frame routeFrame) RouteEntry {
	helper := declaration.helper
	if !declaration.hasHelper && !declaration.receiverTarget {
		helper = underscoreMountTarget(declaration.target)
	}
	if helper != "" {
		helper = frame.helperPrefix + helper
	}
	return RouteEntry{
		Prefix:           helper,
		Verb:             "",
		URIPattern:       joinRoutePath(frame.pathPrefix, declaration.path),
		ControllerAction: declaration.target,
	}
}
func underscoreMountTarget(target string) string {
	target = strings.ReplaceAll(target, "::", "/")
	target = reAcronymWord.ReplaceAllString(target, "${1}_${2}")
	target = reWordCase.ReplaceAllString(target, "${1}_${2}")
	target = strings.ReplaceAll(target, "-", "_")
	return strings.ReplaceAll(strings.ToLower(target), "/", "_")
}

// isConstraintKey reports whether key can be the name of a path parameter, which may start with a digit.
func isConstraintKey(key string) bool {
	for position := range len(key) {
		if !isRouteWordByte(key[position]) {
			return false
		}
	}
	return key != ""
}

func isStaticConstraintRegexp(value string) bool {
	if len(value) < 2 || value[0] != '/' || strings.Contains(value, "#{") {
		return false
	}
	escaped := false
	for position := 1; position < len(value); position++ {
		char := value[position]
		if escaped {
			escaped = false
			continue
		}
		if char == '\\' {
			escaped = true
			continue
		}
		if char != '/' {
			continue
		}
		for _, flag := range value[position+1:] {
			if flag != 'i' && flag != 'm' && flag != 'x' {
				return false
			}
		}
		return true
	}
	return false
}
func isRouteWordByte(value byte) bool {
	return value == '_' || value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z' || value >= '0' && value <= '9'
}

func resolveVerbDeclaration(declaration verbDeclaration, frame routeFrame) (RouteEntry, string, error) {
	mode := declaration.on
	if mode == "" {
		mode = frame.routeMode
	}
	basePath := frame.pathPrefix
	switch mode {
	case "member":
		if frame.memberPath == "" {
			return RouteEntry{}, "", fmt.Errorf("member route outside a resource was skipped")
		}
		basePath = frame.memberPath
	case "collection":
		if frame.collectionPath == "" {
			return RouteEntry{}, "", fmt.Errorf("collection route outside a resource was skipped")
		}
		basePath = frame.collectionPath
	case "root": // `root` directly in a `resources` block
		basePath = frame.collectionPath
	case "", "resource":
	default:
		return RouteEntry{}, "", fmt.Errorf("unsupported route location: %s", mode)
	}
	segment := declaration.routePath
	if declaration.symbolic && isCanonicalAction(segment, mode) {
		segment = ""
	}
	routePath := joinRoutePath(basePath, segment)
	helper := verbRouteHelper(declaration, mode, frame)
	constraintSuffix, constraintWarning := resolvePathConstraints(declaration, routePath)

	if declaration.redirect != nil {
		return RouteEntry{
			Prefix:           helper,
			Verb:             declaration.verb,
			URIPattern:       routePath,
			ControllerAction: fmt.Sprintf("redirect(%d, %s)%s", declaration.redirect.status, declaration.redirect.destination, constraintSuffix),
		}, constraintWarning, nil
	}

	controller, action := resolveVerbTarget(declaration, frame)
	if controller == "" || action == "" {
		return RouteEntry{}, "", fmt.Errorf("could not infer controller/action for route: %s %s", declaration.verb, declaration.routePath)
	}

	return RouteEntry{
		Prefix:           helper,
		Verb:             declaration.verb,
		URIPattern:       routePath,
		ControllerAction: controller + "#" + action + constraintSuffix,
	}, constraintWarning, nil
}

// resolvePathConstraints returns the text of the constraints on parameters of routePath and a warning if some are missing in it.
func resolvePathConstraints(declaration verbDeclaration, routePath string) (string, string) {
	gap := declaration.constraintGap
	var merged []pathConstraint
	for _, constraint := range declaration.directConstraints {
		if routeHasParameter(routePath, constraint.key) {
			merged = append(merged, constraint)
		} else if constraint.key == "format" {
			gap = true // Rails adds this parameter to the path itself.
		}
	}
	for _, constraint := range declaration.constraints {
		if !routeHasParameter(routePath, constraint.key) {
			gap = true
			continue
		}
		// As in Rails, `constraints:` replaces a direct constraint in its position.
		if i := slices.IndexFunc(merged, func(c pathConstraint) bool { return c.key == constraint.key }); i >= 0 {
			merged[i] = constraint
		} else {
			merged = append(merged, constraint)
		}
	}
	var modeled []string
	for _, constraint := range merged {
		if constraint.value == "" {
			gap = true
			continue
		}
		key := constraint.key
		if key[0] >= '0' && key[0] <= '9' {
			key = `"` + key + `"` // as Ruby prints such a symbol
		}
		modeled = append(modeled, key+": "+constraint.value)
	}

	suffix := ""
	if len(modeled) > 0 {
		suffix = " {" + strings.Join(modeled, ", ") + "}"
	}
	switch {
	case !gap:
		return suffix, ""
	case len(modeled) > 0:
		return suffix, "route constraints are only partially modeled"
	default:
		return "", "route constraints are not modeled"
	}
}

// routeHasParameter reports whether routePath has the parameter `:key` or `*key`. It splits the path like Scanner in Action Dispatch: a colon always ends literal text, but an asterisk inside of it, as in `file*rest`, belongs to the text.
func routeHasParameter(routePath, key string) bool {
	const tokens = "./()|:*"
	for position := 0; position < len(routePath); {
		char := routePath[position]
		position++
		switch {
		case char == ':' && position < len(routePath) && strings.IndexByte(tokens, routePath[position]) >= 0:
			// A colon before another token, such as the first one in `::id`, is text.
		case char == ':' || char == '*':
			start := position
			for position < len(routePath) && isRouteWordByte(routePath[position]) {
				position++
			}
			if routePath[start:position] == key {
				return true
			}
		case strings.IndexByte("./()", char) < 0:
			// Rails escapes characters such as `|` and `\` before it splits the path, so they are text too.
			for position < len(routePath) && strings.IndexByte("./():", routePath[position]) < 0 {
				position++
			}
		}
	}
	return false
}

func resolveVerbTarget(declaration verbDeclaration, frame routeFrame) (string, string) {
	target := declaration.target
	if target == "" && declaration.action == "" && !declaration.symbolic {
		target = shorthandTarget(declaration.routePath)
	}
	if controller, action, ok := strings.Cut(target, "#"); ok {
		return qualifyController(frame.controllerPrefix, controller), action
	}
	action := target
	if action == "" {
		action = declaration.action
	}
	if action == "" {
		action = routeActionFromPath(declaration.routePath)
	}
	controller := declaration.controller
	if controller == "" {
		controller = frame.controller
	}
	if controller != "" {
		return qualifyController(frame.controllerPrefix, controller), action
	}
	if module := strings.TrimSuffix(frame.controllerPrefix, "/"); module != "" {
		return module, action
	}
	if target == "" && !declaration.symbolic {
		parts := strings.Split(strings.Trim(declaration.routePath, "/"), "/")
		if len(parts) > 1 {
			return qualifyController(frame.controllerPrefix, strings.Join(parts[:len(parts)-1], "/")), action
		}
	}
	return "", action
}

// shorthandTarget returns the target that Rails reads from a path such as "users/profile", or an empty string if the path does not name one.
func shorthandTarget(routePath string) string {
	path := strings.Trim(strings.TrimSuffix(routePath, "(.:format)"), "/")
	slash := strings.LastIndex(path, "/")
	if slash < 0 || !isHelperPath(path) {
		return ""
	}
	return strings.ReplaceAll(path[:slash]+"#"+path[slash+1:], "-", "_")
}

func routeActionFromPath(routePath string) string {
	parts := strings.Split(strings.Trim(routePath, "/"), "/")
	if len(parts) == 0 {
		return ""
	}
	action := parts[len(parts)-1]
	if strings.HasPrefix(action, ":") && len(parts) > 1 {
		action = parts[len(parts)-2]
	}
	if len(parts) == 1 && isHelperPath(action) {
		action = strings.ReplaceAll(action, "-", "_")
	}
	return strings.TrimPrefix(action, ":")
}

// reserveHelper records a helper name that a route declares explicitly.
func (p *staticParser) reserveHelper(name string) {
	if name != "" {
		p.usedHelpers[name] = true
	}
}

// claimHelper reserves a helper name that Rails derives itself and returns it. Like Rails, it returns an empty string if the name is not valid or an earlier route has it.
func (p *staticParser) claimHelper(name string) string {
	if name == "" || name[0] >= '0' && name[0] <= '9' || p.usedHelpers[name] {
		return ""
	}
	p.usedHelpers[name] = true
	return name
}

// verbRouteHelper returns the helper of a verb route. Without `as:`, Rails names the route after its path, never after its target.
func verbRouteHelper(declaration verbDeclaration, mode string, frame routeFrame) string {
	if declaration.hasHelper {
		if declaration.helper == "" {
			return ""
		}
		return verbHelper(declaration.helper, mode, frame)
	}
	if declaration.dynamicPath {
		return ""
	}
	name := ""
	if isHelperPath(declaration.routePath) {
		if !isCanonicalAction(declaration.routePath, mode) {
			name = normalizeHelper(declaration.routePath)
		}
	} else if frame.collectionPath != "" {
		return "" // outside resources, such a route gets the name of its scope
	}
	return verbHelper(name, mode, frame)
}

// isCanonicalAction reports whether a member or collection route is for an action that Rails adds neither to the helper nor, if it is a symbol, to the path.
func isCanonicalAction(action, mode string) bool {
	if mode != "member" && mode != "collection" {
		return false
	}
	switch action {
	case "index", "create", "new", "show", "update", "destroy":
		return true
	}
	return false
}

// isHelperPath reports whether Rails can name a route after path. Parameters, globs, optional segments and dots prevent it.
func isHelperPath(path string) bool {
	for i := range len(path) {
		if !isRouteWordByte(path[i]) && path[i] != '-' && path[i] != '/' {
			return false
		}
	}
	return path != ""
}

// normalizeHelper turns a path or an `as:` value into a helper name, for example "/foo-bar/baz" into "foo_bar_baz".
func normalizeHelper(value string) string {
	segments := strings.FieldsFunc(value, func(r rune) bool { return r == '/' })
	return strings.ReplaceAll(strings.Join(segments, "_"), "-", "_")
}

// verbHelper adds the scope and resource names to the name of a verb route, which can be empty. Like Rails, it puts the name before the resource for member and collection routes and after it for routes nested in a resource.
func verbHelper(name, mode string, frame routeFrame) string {
	switch mode {
	case "member":
		if frame.memberHelper != "" {
			return joinHelper(name, frame.memberHelper)
		}
	case "collection":
		if frame.collectionHelper != "" {
			return joinHelper(name, frame.collectionHelper)
		}
	case "root":
		return joinHelper(frame.collectionHelper, name)
	case "resource":
		if frame.memberHelper != "" {
			return joinHelper(frame.memberHelper, name)
		}
	}
	return joinHelper(strings.TrimSuffix(frame.helperPrefix, "_"), name)
}

func joinHelper(first, second string) string {
	if first == "" || second == "" {
		return first + second
	}
	return first + "_" + second
}

func (p *staticParser) expandResources(controller, collectionPath, collectionHelper, memberHelper, param string, actions map[string]bool, singular bool) []RouteEntry {
	type routeDef struct {
		verb, path, action, helper string
	}
	var defs []routeDef
	if singular {
		defs = []routeDef{
			{"GET", joinRoutePath(collectionPath, "new"), "new", "new_" + memberHelper},
			{"GET", joinRoutePath(collectionPath, "edit"), "edit", "edit_" + memberHelper},
			{"GET", collectionPath, "show", memberHelper},
			{"POST", collectionPath, "create", memberHelper},
			{"PATCH", collectionPath, "update", memberHelper},
			{"PUT", collectionPath, "update", memberHelper},
			{"DELETE", collectionPath, "destroy", memberHelper},
		}
	} else {
		memberPath := joinRoutePath(collectionPath, ":"+param)
		defs = []routeDef{
			{"GET", collectionPath, "index", collectionHelper},
			{"POST", collectionPath, "create", collectionHelper},
			{"GET", joinRoutePath(collectionPath, "new"), "new", "new_" + memberHelper},
			{"GET", joinRoutePath(memberPath, "edit"), "edit", "edit_" + memberHelper},
			{"GET", memberPath, "show", memberHelper},
			{"PATCH", memberPath, "update", memberHelper},
			{"PUT", memberPath, "update", memberHelper},
			{"DELETE", memberPath, "destroy", memberHelper},
		}
	}
	var entries []RouteEntry
	for _, definition := range defs {
		if actions[definition.action] {
			entries = append(entries, RouteEntry{
				Prefix:           p.claimHelper(definition.helper),
				Verb:             definition.verb,
				URIPattern:       definition.path,
				ControllerAction: controller + "#" + definition.action,
			})
		}
	}
	return entries
}

func qualifyController(prefix, controller string) string {
	if strings.HasPrefix(controller, "/") {
		return strings.TrimPrefix(controller, "/")
	}
	return prefix + strings.Trim(controller, "/")
}

func joinRoutePath(base, segment string) string {
	base = strings.TrimSuffix(base, "/")
	segment = strings.Trim(segment, "/")
	switch {
	case base == "" && segment == "":
		return "/"
	case base == "":
		return "/" + segment
	case segment == "":
		return base
	default:
		return base + "/" + segment
	}
}

func rootRoutePath(prefix string) string {
	if prefix == "" {
		return "/"
	}
	return strings.TrimSuffix(prefix, "/") + "/"
}

func staticWarning(path string, line int, message string) StaticWarning {
	return StaticWarning{Path: path, Line: line, Message: message}
}
