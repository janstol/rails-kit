package routes

import (
	"regexp"
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"
	"github.com/janstol/rails-kit/internal/prism"
)

// This file collects what decides whether Rails uses a route for a request, besides its verb and path. FindShadowed compares it.

// routeMatch is the matching data of one route.
type routeMatch struct {
	frameMatch
	order       int // position in the order in which Rails registers the routes
	mount       bool
	unanchored  bool // `anchor: false`
	dynamicPath bool // the path contains `#{...}`
}

// frameMatch is the matching data that a block passes on to its routes. Its slices are shared between frames, so they are only extended with slices.Concat.
type frameMatch struct {
	constraints []matchConstraint // see constraint for the one that applies to a key
	conditions  conditionPaths
	format      formatMode
	unsupported bool // an option that is not modeled can change the paths or which routes exist
}

type formatMode int

const (
	formatOptional formatMode = iota
	formatNone                // `format: false`
	formatRequired            // `format: true`
)

type matchConstraint struct {
	id       int // the declaration, shared by all routes it applies to
	key      string
	source   string // regular expression as written, empty if it cannot be read
	level    constraintLevel
	pathOnly bool // key names a path parameter, so it says nothing about routes without this parameter
}

// constraintLevel says where a constraint is given. In Rails a higher level replaces a lower one for the same key, even if the lower one is in an inner block. Within a level the innermost one applies.
type constraintLevel int

const (
	levelFormat constraintLevel = iota // `format:`
	levelScope                         // `constraints:` of a block or any constraint of a resource
	levelOption                        // direct ones such as `id: /a/`, of a scope or route
	levelRoute                         // `constraints:` of a route
)

// matchCondition is something that decides at runtime whether a route exists or accepts a request. Routes in different branches of one condition never exist together.
type matchCondition struct {
	id, branch int
	request    bool // it may be an object that checks the request, which `constraints:` of a route can replace
	inexact    bool // it stands for paths that were left out, so a route with it may not even exist
}

// conditionPaths lists the ways to reach a route through the conditions around it. One of them has to apply, with all of its conditions. An empty list means that the route is always reached. Paths are shared, so they are never changed in place.
type conditionPaths [][]matchCondition

// maxConditionPaths limits the paths of one route. They multiply when a concern keeps its definition on several paths of many conditions.
const maxConditionPaths = 32

// and returns the paths on which both p and q apply, or false if there are none. If there are too many, overflow takes the place of what they do not have in common. Contradictions in that part are then no longer noticed.
func (p conditionPaths) and(q conditionPaths, overflow matchCondition) (conditionPaths, bool) {
	if len(p) == 0 {
		return q, true
	}
	if len(q) == 0 {
		return p, true
	}
	var both conditionPaths
	for _, a := range p {
		for _, b := range q {
			joined := slices.Clone(a)
			possible := true
			for _, c := range b {
				i := slices.IndexFunc(a, func(other matchCondition) bool { return other.id == c.id })
				if i < 0 {
					joined = append(joined, c)
				} else if a[i].branch != c.branch {
					possible = false
					break
				}
			}
			if possible {
				both = both.add(joined)
			}
		}
	}
	return both.limit(overflow), len(both) > 0
}

// or returns the paths on which p or q applies. See and for overflow.
func (p conditionPaths) or(q conditionPaths, overflow matchCondition) conditionPaths {
	if len(p) == 0 || len(q) == 0 {
		return nil
	}
	either := slices.Clone(p)
	for _, path := range q {
		either = either.add(path)
	}
	return either.limit(overflow)
}

// add appends a path unless a shorter one already includes it.
func (p conditionPaths) add(path []matchCondition) conditionPaths {
	for _, other := range p {
		if certain, _ := comparePaths(other, path); certain {
			return p
		}
	}
	return append(p, path)
}

func (p conditionPaths) limit(overflow matchCondition) conditionPaths {
	if len(p) <= maxConditionPaths {
		return p
	}
	var common []matchCondition
	for _, c := range p[0] {
		if !slices.ContainsFunc(p, func(path []matchCondition) bool { return !slices.Contains(path, c) }) {
			common = append(common, c)
		}
	}
	overflow.inexact = true
	return conditionPaths{append(common, overflow)}
}

// has reports whether a path contains the condition with the given ID.
func (p conditionPaths) has(id int) bool {
	return slices.ContainsFunc(p, func(path []matchCondition) bool {
		return slices.ContainsFunc(path, func(c matchCondition) bool { return c.id == id })
	})
}

// withoutRequest removes the conditions that `constraints:` of a route can replace.
func (p conditionPaths) withoutRequest() conditionPaths {
	var rest conditionPaths
	for _, path := range p {
		path = slices.DeleteFunc(slices.Clone(path), func(c matchCondition) bool { return c.request })
		if len(path) == 0 {
			return nil
		}
		rest = rest.add(path)
	}
	return rest
}

// comparePaths reports whether earlier certainly applies when later does, and whether both can apply together.
func comparePaths(earlier, later []matchCondition) (certain, possible bool) {
	certain = true
	for _, c := range earlier {
		i := slices.IndexFunc(later, func(l matchCondition) bool { return l.id == c.id })
		if i < 0 {
			certain = false
		} else if later[i].branch != c.branch {
			return false, false // only one of these branches runs
		}
	}
	return certain, true
}

// compare is comparePaths for all paths. Nothing is certain about a later route with an inexact path.
func (p conditionPaths) compare(later conditionPaths) (certain, possible bool) {
	if len(p) == 0 {
		p = conditionPaths{nil}
	}
	if len(later) == 0 {
		later = conditionPaths{nil}
	}
	certain = true
	for _, l := range later {
		covered := false
		for _, e := range p {
			c, o := comparePaths(e, l)
			possible = possible || o
			if c {
				covered = true
				break
			}
		}
		certain = certain && covered && !slices.ContainsFunc(l, func(c matchCondition) bool { return c.inexact })
	}
	return certain, possible
}

// nextID returns a new number that is higher than all before it.
func (p *staticParser) nextID() int {
	p.lastID++
	return p.lastID
}

func (f routeFrame) withCondition(id, branch int) routeFrame {
	f.match.addCondition(matchCondition{id: id, branch: branch})
	return f
}

func (m *frameMatch) addCondition(c matchCondition) {
	m.conditions, _ = m.conditions.and(conditionPaths{{c}}, c) // c is new, so it contradicts nothing
}

func (m *frameMatch) addConstraint(c matchConstraint) {
	m.constraints = slices.Concat(m.constraints, []matchConstraint{c})
}

// newRouteMatch returns the data of the route that is registered next, or nil when it is not recorded.
func (p *staticParser) newRouteMatch(m frameMatch) *routeMatch {
	if !p.recordMatch {
		return nil
	}
	return &routeMatch{frameMatch: m, order: p.nextID()}
}

func (p *staticParser) verbRouteMatch(src []byte, call *parser.CallNode, declaration verbDeclaration, frame routeFrame) *routeMatch {
	m := p.newRouteMatch(frame.match)
	if m == nil {
		return nil
	}
	m.dynamicPath = declaration.dynamicPath
	for _, a := range declaration.options {
		if key, _ := prism.SymbolValue(a.Key); key == "anchor" {
			switch a.Value.(type) {
			case *parser.FalseNode:
				m.unanchored = true
			case *parser.TrueNode, *parser.NilNode:
			default:
				m.unsupported = true
			}
		} else if key == "path" {
			m.unsupported = true // the path of a route with a symbol, such as `get :info, path: "about"`
		}
	}
	p.addRouteOptions(src, declaration.options, &m.frameMatch)
	for i, arg := range prism.ArgNodes(call) {
		if hasOptionSplat(arg) || i > 0 && !isHash(arg) {
			m.unsupported = true
		}
	}
	return m
}

func isHash(n parser.Node) bool {
	switch n.(type) {
	case *parser.HashNode, *parser.KeywordHashNode:
		return true
	}
	return false
}

// unknownBlockFrame returns the frame for the block of a call that the parser does not model, such as `constraints` or `authenticate`.
func (p *staticParser) unknownBlockFrame(src []byte, call *parser.CallNode, frame routeFrame) routeFrame {
	switch call.Name {
	case "defaults":
		return frame
	case "shallow", "new", "with_options":
		frame.match.unsupported = true
		return frame
	case "constraints":
		if args := prism.ArgNodes(call); len(args) == 1 {
			inherited := len(frame.match.constraints)
			p.addMatchConstraints(src, args[0], levelScope, &frame.match)
			return frame.withNestedConstraints(inherited)
		}
	}
	frame.match.addCondition(matchCondition{id: p.nextID(), request: true})
	return frame
}

// scopeMatchFrame adds the options of a `scope` or `namespace` call to frame.
func (p *staticParser) scopeMatchFrame(src []byte, args []parser.Node, frame routeFrame) routeFrame {
	inherited := len(frame.match.constraints)
	for _, arg := range args {
		assocs := prism.KeywordAssocs(arg)
		for _, a := range assocs {
			switch key, _ := prism.SymbolValue(a.Key); key {
			case "only", "except", "path_names", "shallow", "shallow_path":
				frame.match.unsupported = true
			}
		}
		p.addMatchOptions(src, assocs, levelOption, levelScope, &frame.match)
	}
	return frame.withNestedConstraints(inherited)
}

// withNestedConstraints applies the constraints after the first inherited ones to nested routes too. Directly in a `resources :users` block, Rails uses the constraint of `:id` for `:user_id`.
func (f routeFrame) withNestedConstraints(inherited int) routeFrame {
	if f.routeMode != "resource" {
		return f
	}
	for _, c := range f.match.constraints[inherited:] {
		if c.key == f.resourceParam && c.level == levelScope {
			c.key, c.pathOnly = f.resourceSingular+"_"+f.resourceParam, true
			f.match.addConstraint(c)
		}
	}
	return f
}

// resourceMatchFrames returns the data for the own routes of a resource and for those in its block. dynamic says that its options could not be read.
func (p *staticParser) resourceMatchFrames(src []byte, call *parser.CallNode, assocs []*parser.AssocNode, frame routeFrame, dynamic bool, param, nestedParam string) (own, block frameMatch) {
	own = frame.match
	shallow := false
	for _, a := range assocs {
		key, ok := prism.SymbolValue(a.Key)
		_, off := a.Value.(*parser.FalseNode)
		switch {
		case !ok || key == "path_names" || key == "shallow_path":
			dynamic = true
		case key == "shallow":
			shallow = !off
		}
	}
	if dynamic || slices.ContainsFunc(prism.ArgNodes(call), hasOptionSplat) {
		own.unsupported = true
	}
	inherited := len(own.constraints)
	p.addMatchOptions(src, assocs, levelScope, levelScope, &own)
	for i := inherited; i < len(own.constraints); i++ {
		if own.constraints[i].key == param {
			own.constraints[i].pathOnly = true
		}
	}

	block = own
	if shallow {
		block.unsupported = true
		// The paths of the outermost resource do not change.
		own.unsupported = own.unsupported || frame.collectionPath != ""
	}
	if c, ok := own.constraint(param, levelScope); ok && call.Name == "resources" {
		// Rails applies the constraint of `:id` to `:user_id` in nested routes too.
		c.key, c.pathOnly = nestedParam, true
		block.addConstraint(c)
	}
	return own, block
}

// constraint returns the constraint that applies to key, without those above level highest.
func (m *frameMatch) constraint(key string, highest constraintLevel) (found matchConstraint, ok bool) {
	for _, c := range m.constraints {
		if c.key == key && c.level <= highest && (!ok || c.level >= found.level) {
			found, ok = c, true
		}
	}
	return found, ok
}

// addRouteOptions adds the options of a single route.
func (p *staticParser) addRouteOptions(src []byte, assocs []*parser.AssocNode, m *frameMatch) {
	if value := assocValue(assocs, "constraints"); value != nil && !isNil(value) && !isHash(value) {
		// An object replaces those of the blocks around the route.
		m.conditions = m.conditions.withoutRequest()
	}
	p.addMatchOptions(src, assocs, levelOption, levelRoute, m)
}

// addMatchOptions adds constraints and the format from the options of a route, scope or resource. Rails uses regular expressions under any other name as constraints too, and all other values as defaults. The levels are for these direct constraints and for those in `constraints:`.
func (p *staticParser) addMatchOptions(src []byte, assocs []*parser.AssocNode, direct, nested constraintLevel, m *frameMatch) {
	var constraints parser.Node
	for _, a := range assocs {
		key, ok := prism.SymbolValue(a.Key)
		if !ok {
			continue
		}
		switch key {
		case "constraints":
			constraints = a.Value
		case "format":
			p.addFormat(src, a.Value, m)
		case "to", "controller", "action", "as", "on", "via", "path", "defaults", "anchor", "internal",
			"module", "only", "except", "param", "concerns", "path_names", "shallow", "shallow_path", "shallow_prefix":
		default:
			if mayBeRegexp(a.Value) {
				m.addConstraint(p.newConstraint(src, key, a.Value, direct))
			}
		}
	}
	if constraints != nil && !isNil(constraints) {
		p.addMatchConstraints(src, constraints, nested, m)
	}
}

func (p *staticParser) addFormat(src []byte, value parser.Node, m *frameMatch) {
	switch value.(type) {
	case *parser.NilNode:
	case *parser.FalseNode:
		m.format = formatNone
	case *parser.TrueNode:
		m.format = formatRequired
		m.addConstraint(matchConstraint{id: p.nextID(), key: "format", source: "/.+/", pathOnly: true})
	default:
		m.format = formatOptional
		c := p.newConstraint(src, "format", value, levelFormat)
		c.pathOnly = true
		m.addConstraint(c)
	}
}

// addMatchConstraints adds the value of `constraints`, which is a hash or an object that checks the request.
func (p *staticParser) addMatchConstraints(src []byte, value parser.Node, level constraintLevel, m *frameMatch) {
	// `constraints ({ id: /a/ })` with a space has the hash in parentheses.
	if parens, ok := value.(*parser.ParenthesesNode); ok {
		if body, ok := parens.Body.(*parser.StatementsNode); ok && len(body.Body) == 1 {
			value = body.Body[0]
		}
	}
	if !isHash(value) {
		m.addCondition(matchCondition{id: p.nextID(), request: true})
		return
	}
	for _, a := range prism.KeywordAssocs(value) {
		if key, ok := prism.SymbolValue(a.Key); ok {
			m.addConstraint(p.newConstraint(src, key, a.Value, level))
		} else {
			m.unsupported = true
		}
	}
	if hasOptionSplat(value) {
		m.unsupported = true // unlike a condition, this can differ between the routes of a block
	}
}

func (p *staticParser) newConstraint(src []byte, key string, value parser.Node, level constraintLevel) matchConstraint {
	c := matchConstraint{id: p.nextID(), key: key, level: level}
	if text, ok := prism.StringValue(value); ok {
		c.source = "/" + strings.ReplaceAll(regexp.QuoteMeta(text), "/", `\/`) + "/"
	} else {
		c.source, _ = constraintRegexp(src, value)
	}
	// Any other name can be a method of the request, such as `subdomain`.
	c.pathOnly = key == "id" || strings.HasSuffix(key, "_id") && key != "request_id"
	return c
}
