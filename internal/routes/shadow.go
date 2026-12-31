package routes

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Reasons why a route is only possibly hidden.
const (
	ReasonCondition         = "condition"          // the earlier route depends on a condition or on the request
	ReasonMount             = "mount"              // the earlier route is a mounted app, which can pass the request on
	ReasonConstraint        = "constraint"         // constraints on parameters differ or cannot be evaluated
	ReasonPartial           = "partial"            // only some forms of a path with optional segments are hidden
	ReasonUnsupportedOption = "unsupported_option" // an option that is not modeled can change one of the routes
)

// ShadowReport is the result of FindShadowed.
type ShadowReport struct {
	Checked  int             `json:"checked"` // routes that match the patterns
	Shadowed []ShadowedRoute `json:"shadowed"`
}

// ShadowedRoute is a route that Rails does not reach for a verb, because an earlier one matches the same requests.
type ShadowedRoute struct {
	Definite bool       `json:"definite"`
	Verb     string     `json:"verb"` // empty for any verb
	Earlier  RouteEntry `json:"earlier"`
	Later    RouteEntry `json:"later"`
	Reasons  []string   `json:"reasons"` // empty if definite
}

// Definite returns the number of routes that are certainly hidden, counting each verb.
func (r ShadowReport) Definite() int {
	n := 0
	for _, s := range r.Shadowed {
		if s.Definite {
			n++
		}
	}
	return n
}

// FindShadowed compares the routes of ParseStaticForShadowing in the order in which Rails registers them, which is not the order of entries. A finding is reported if one of its routes matches a pattern. Without any matching route, it returns ErrNoMatch.
func FindShadowed(entries []RouteEntry, patterns ...string) (ShadowReport, error) {
	report := ShadowReport{Checked: len(entries), Shadowed: []ShadowedRoute{}}
	if len(patterns) > 0 {
		selected, err := FilterEntries(entries, patterns)
		if err != nil {
			return ShadowReport{}, err
		}
		report.Checked = len(selected)
	}

	compiler := shadowCompiler{runes: map[string]rune{}}
	var list []*shadowRoute
	for _, e := range entries {
		if e.match != nil && !e.match.dynamicPath {
			if r, ok := compiler.compile(e); ok {
				list = append(list, r)
			}
		}
	}
	slices.SortFunc(list, func(a, b *shadowRoute) int { return cmp.Compare(a.match.order, b.match.order) })

	for i, later := range list {
		for _, found := range later.findEarlier(list[:i]) {
			if len(patterns) == 0 || found.Earlier.matches(patterns) || found.Later.matches(patterns) {
				report.Shadowed = append(report.Shadowed, found)
			}
		}
	}
	return report, nil
}

// findEarlier returns for each verb of r the first route that certainly hides it, or else the first one that possibly does.
func (r *shadowRoute) findEarlier(earlier []*shadowRoute) []ShadowedRoute {
	var found []ShadowedRoute
	for _, e := range earlier {
		verbs := hiddenVerbs(e.verbs, r.verbs)
		if len(verbs) == 0 {
			continue
		}
		reasons, ok := e.hides(r)
		if !ok {
			continue
		}
		for _, verb := range verbs {
			hit := ShadowedRoute{Definite: len(reasons) == 0, Verb: verb, Earlier: e.RouteEntry, Later: r.RouteEntry, Reasons: reasons}
			i := slices.IndexFunc(found, func(f ShadowedRoute) bool { return f.Verb == verb })
			switch {
			case i < 0:
				found = append(found, hit)
			case hit.Definite && !found[i].Definite:
				found[i] = hit
			}
		}
	}
	// A route for any verb can be hidden for all of them and by another route for one of them. The latter then adds nothing, unless it is the only certain one.
	if i := slices.IndexFunc(found, func(f ShadowedRoute) bool { return f.Verb == "" }); i >= 0 {
		all := found[i].Definite
		found = slices.DeleteFunc(found, func(f ShadowedRoute) bool { return f.Verb != "" && (all || !f.Definite) })
	}
	return found
}

// hiddenVerbs returns the verbs of later that earlier takes. An empty verb means any. Rails prefers a route that names HEAD, even to an earlier one for GET or for any verb.
func hiddenVerbs(earlier, later []string) []string {
	if earlier[0] == "" {
		if later[0] == "" {
			return later
		}
		return slices.DeleteFunc(slices.Clone(later), func(v string) bool { return v == "HEAD" })
	}
	if later[0] == "" {
		return earlier
	}
	var both []string
	for _, v := range later {
		if slices.Contains(earlier, v) {
			both = append(both, v)
		}
	}
	return both
}

// shadowRoute is a route prepared for the comparison.
type shadowRoute struct {
	RouteEntry
	verbs  []string // one empty element for any verb
	prefix string   // literal start of every path that matches
	re     *regexp.Regexp
	params []shadowParam
	checks []matchConstraint // applicable constraints that are not on a parameter, so they check the request
	border int               // group that matches where an unanchored path ends between two characters, 0 if anchored
	forms  [][]string        // for each combination of optional segments, paths that stand for all paths of this form
}

// shadowParam is a parameter in the regular expression of a route.
type shadowParam struct {
	group      int
	constraint rune // sample value of a parameter with the same constraint, 0 without a constraint
	unreadable bool // the constraint cannot be evaluated in Go
	glob       bool
}

// hides reports whether r matches the requests of later. Reasons say why this is uncertain.
func (r *shadowRoute) hides(later *shadowRoute) (reasons []string, ok bool) {
	covered, constraint := 0, false
	for _, form := range later.forms {
		all := true
		for _, sample := range form {
			if !strings.HasPrefix(sample, r.prefix) {
				all = false
				break
			}
			groups := r.re.FindStringSubmatchIndex(sample)
			if groups == nil {
				all = false
				break
			}
			if r.border > 0 && groups[2*r.border] >= 0 && !certainBorder(sample, groups[2*r.border]) {
				all = false
				break
			}
			constraint = constraint || r.constraintsDiffer(sample, groups)
		}
		if all {
			covered++
		}
	}
	if covered == 0 {
		return nil, false
	}

	condition := false
	for _, c := range r.match.conditions {
		i := slices.IndexFunc(later.match.conditions, func(l matchCondition) bool { return l.id == c.id })
		switch {
		case i < 0:
			condition = true
		case later.match.conditions[i].branch != c.branch:
			return nil, false // only one of these branches runs
		}
	}
	for _, c := range r.checks {
		// A later route in the same block can replace the constraint of the block.
		if !slices.ContainsFunc(later.checks, func(l matchConstraint) bool { return l.id == c.id }) {
			condition = true
		}
	}

	reasons = []string{}
	for _, reason := range []struct {
		name    string
		applies bool
	}{
		{ReasonCondition, condition},
		{ReasonMount, r.match.mount},
		{ReasonConstraint, constraint},
		{ReasonPartial, covered < len(later.forms)},
		{ReasonUnsupportedOption, r.match.unsupported || later.match.unsupported},
	} {
		if reason.applies {
			reasons = append(reasons, reason.name)
		}
	}
	return reasons, true
}

// certainBorder reports whether a word ends at position for all paths that sample stands for. Next to a parameter this depends on its value.
func certainBorder(sample string, position int) bool {
	before, _ := utf8.DecodeLastRuneInString(sample[:position])
	after, _ := utf8.DecodeRuneInString(sample[position:])
	return !isSampleRune(before) && !isSampleRune(after)
}

// constraintsDiffer reports whether a match of sample depends on a constraint that only one of the routes has.
func (r *shadowRoute) constraintsDiffer(sample string, groups []int) bool {
	for _, p := range r.params {
		start, end := groups[2*p.group], groups[2*p.group+1]
		if start < 0 {
			continue
		}
		value := sample[start:end]
		if p.constraint == 0 {
			// A glob takes any value. Other parameters may not match one that a constraint of the later route allows.
			if !p.glob && strings.ContainsFunc(value, func(c rune) bool { return isSampleRune(c) && c != plainValue }) {
				return true
			}
			continue
		}
		if value == string(p.constraint) {
			continue
		}
		if p.unreadable || strings.ContainsFunc(value, isSampleRune) {
			return true
		}
	}
	return false
}

// Sample values are characters from a private use area, which do not appear in paths. Each constraint has its own.
const (
	plainValue      = '\U000F0000' // a parameter without a constraint
	firstConstraint = plainValue + 1
	lastSampleRune  = '\U0010FFFD'
)

func isSampleRune(r rune) bool { return r >= plainValue && r <= lastSampleRune }

// globValues returns values that together stand for everything a glob without a constraint can match.
func globValues() []string {
	const v = string(plainValue)
	return []string{v, v + "." + v + "." + v, strings.Repeat(v+"/", 12) + v + "." + v + "." + v}
}

type shadowCompiler struct {
	runes map[string]rune // by the source of the constraint
}

// constraintRune returns the sample character of a constraint. One that cannot be read equals only itself.
func (c *shadowCompiler) constraintRune(constraint matchConstraint) rune {
	key := cmp.Or(constraint.source, strconv.Itoa(constraint.id)) // a source starts with a slash
	r, ok := c.runes[key]
	if !ok {
		r = min(firstConstraint+rune(len(c.runes)), lastSampleRune)
		c.runes[key] = r
	}
	return r
}

// compile prepares a route. It returns false if its path cannot be parsed.
func (c *shadowCompiler) compile(e RouteEntry) (*shadowRoute, bool) {
	r := &shadowRoute{RouteEntry: e, verbs: strings.Split(e.Verb, "|")}
	path := r.path()
	nodes, ok := parseRoutePath(path)
	if !ok {
		return nil, false
	}
	for _, constraint := range e.match.constraints {
		if applied, _ := e.match.constraint(constraint.key, levelRoute); applied.id == constraint.id && !constraint.pathOnly && !routeHasParameter(path, constraint.key) {
			r.checks = append(r.checks, constraint)
		}
	}

	runes := map[string]rune{}
	var pattern strings.Builder
	pattern.WriteString(`\A`)
	groupCount := 0
	var write func([]pathNode)
	write = func(nodes []pathNode) {
		for _, n := range nodes {
			switch n.kind {
			case pathText:
				pattern.WriteString(regexp.QuoteMeta(n.text))
			case pathGroup:
				pattern.WriteString("(?:")
				write(n.children)
				pattern.WriteString(")?")
			default:
				groupCount++
				param := shadowParam{group: groupCount, glob: n.kind == pathGlob}
				value := `[^./?]+`
				if param.glob {
					value = `.+`
				}
				constraint, ok := e.match.constraint(n.text, levelRoute)
				if param.glob && constraint.level == levelScope && e.match.format != formatNone {
					ok = false // Rails gives such a glob a pattern of its own, which replaces the one of a block.
				}
				if ok {
					param.constraint = c.constraintRune(constraint)
					runes[n.text] = param.constraint
					var inner int
					value, inner, ok = goConstraint(constraint.source)
					if !ok {
						param.unreadable, value = true, `[^/]+`
						if param.glob {
							value = `.+`
						}
					}
					groupCount += inner
					value = string(param.constraint) + "|" + value
				}
				r.params = append(r.params, param)
				pattern.WriteString("(" + value + ")")
			}
		}
	}
	write(nodes)
	if e.match.mount || e.match.unanchored {
		if path != "/" {
			pattern.WriteString(`(?:\z|/|(\b))`)
			r.border = groupCount + 1
		}
	} else {
		pattern.WriteString(`\z`)
	}
	var err error
	if r.re, err = regexp.Compile(pattern.String()); err != nil {
		return nil, false
	}
	if nodes[0].kind == pathText {
		r.prefix = nodes[0].text
	}

	if e.match.mount || e.match.unanchored {
		// The route also matches everything below its path.
		rest := []pathNode{{kind: pathText, text: "/"}, {kind: pathGlob}}
		if path == "/" {
			rest = rest[1:]
		}
		nodes = append(nodes, pathNode{kind: pathGroup, children: rest})
	}
	r.forms, ok = pathForms(nodes, runes)
	return r, ok
}

var reOptionalPath = regexp.MustCompile(`^(\(+[^)]+\))(\(+/:[^)]+\))*$`)

// path returns the path as Rails matches it, with the format.
func (r *shadowRoute) path() string {
	path := r.URIPattern
	hasFormat := strings.HasSuffix(path, "(.:format)")
	path = normalizePath(path)
	if reOptionalPath.MatchString(path) {
		// With only optional segments, the first slash is not optional.
		parens := len(path) - len(strings.TrimLeft(path, "("))
		path = "/" + path[:parens] + strings.TrimPrefix(path[parens:], "/")
	}
	switch {
	case hasFormat:
		return path + "(.:format)"
	case r.match.mount || r.match.format == formatNone:
		return path
	case r.match.format == formatRequired:
		return path + ".:format"
	case path == "/" || strings.HasSuffix(path, ".:format"):
		return path
	default:
		return path + "(.:format)"
	}
}

// maxPathForms limits the combinations of optional segments. Routes with more of them are not compared.
const maxPathForms = 256

// pathForms returns the sample paths of each combination of optional segments.
func pathForms(nodes []pathNode, constraints map[string]rune) ([][]string, bool) {
	forms := [][]pathNode{nil}
	var expand func(forms [][]pathNode, nodes []pathNode) [][]pathNode
	expand = func(forms [][]pathNode, nodes []pathNode) [][]pathNode {
		for _, n := range nodes {
			if len(forms) > maxPathForms {
				return forms
			}
			if n.kind == pathGroup {
				forms = slices.Concat(forms, expand(forms, n.children))
				continue
			}
			next := make([][]pathNode, len(forms))
			for i, form := range forms {
				next[i] = slices.Concat(form, []pathNode{n})
			}
			forms = next
		}
		return forms
	}
	if forms = expand(forms, nodes); len(forms) > maxPathForms {
		return nil, false
	}

	var result [][]string
	for _, form := range forms {
		var samples []string
		for variant := range globValues() {
			var path strings.Builder
			for _, n := range form {
				if n.kind == pathText {
					path.WriteString(n.text)
					continue
				}
				// The value of a parameter with a constraint is a single character even for a glob, because only the same constraint certainly accepts it.
				if r, ok := constraints[n.text]; ok {
					path.WriteRune(r)
				} else if n.kind == pathGlob {
					path.WriteString(globValues()[variant])
				} else {
					path.WriteRune(plainValue)
				}
			}
			samples = append(samples, cmp.Or(path.String(), "/"))
			if !slices.ContainsFunc(form, func(n pathNode) bool { return n.kind == pathGlob }) {
				break
			}
		}
		result = append(result, samples)
	}
	return result, true
}

type pathNodeKind int

const (
	pathText pathNodeKind = iota
	pathParam
	pathGlob
	pathGroup // optional
)

type pathNode struct {
	kind     pathNodeKind
	text     string // literal text or the name of the parameter
	children []pathNode
}

// parseRoutePath splits a path by the same rules as routeHasParameter. It returns false if the parentheses do not match or a parameter has no name.
func parseRoutePath(path string) ([]pathNode, bool) {
	stack := [][]pathNode{nil}
	add := func(n pathNode) {
		top := len(stack) - 1
		if last := len(stack[top]) - 1; n.kind == pathText && last >= 0 && stack[top][last].kind == pathText {
			stack[top][last].text += n.text
			return
		}
		stack[top] = append(stack[top], n)
	}
	for position := 0; position < len(path); {
		start := position
		char := path[position]
		position++
		switch {
		case char == '(':
			stack = append(stack, nil)
		case char == ')':
			if len(stack) == 1 {
				return nil, false
			}
			children := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			add(pathNode{kind: pathGroup, children: children})
		case char == ':' && position < len(path) && strings.IndexByte("./()|:*", path[position]) >= 0:
			add(pathNode{text: ":"})
		case char == ':' || char == '*':
			for position < len(path) && isRouteWordByte(path[position]) {
				position++
			}
			if position == start+1 {
				return nil, false
			}
			kind := pathParam
			if char == '*' {
				kind = pathGlob
			}
			add(pathNode{kind: kind, text: path[start+1 : position]})
		default:
			if char != '.' && char != '/' {
				for position < len(path) && strings.IndexByte("./():", path[position]) < 0 {
					position++
				}
			}
			add(pathNode{text: path[start:position]})
		}
	}
	return stack[0], len(stack) == 1 && len(stack[0]) > 0
}

// reRubyOnly finds syntax that Go accepts with another meaning than Ruby: && in classes, inline flags other than `i`, {,n} and \Q or \C.
var reRubyOnly = regexp.MustCompile(`&&|\(\?[^:i<]|\(\?i[^:)]|\{,\d|\\[QC]`)

// goConstraint translates a Ruby regular expression such as `/\d+/i` and returns the number of its groups. It returns false if Go cannot evaluate it.
func goConstraint(source string) (pattern string, groups int, ok bool) {
	end := strings.LastIndexByte(source, '/')
	if end < 1 {
		return "", 0, false
	}
	body, flags := source[1:end], source[end+1:]
	if strings.Contains(flags, "x") || reRubyOnly.MatchString(body) || hasNestedClass(body) {
		return "", 0, false
	}
	prefix := "(?:"
	if strings.Contains(flags, "i") {
		prefix = "(?i:"
	}
	if strings.Contains(flags, "m") {
		prefix += "(?s:"
		body += ")"
	}
	pattern = prefix + body + ")"
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", 0, false
	}
	return pattern, re.NumSubexp(), true
}

// hasNestedClass reports whether a character class contains another one, as in `[a-z[0-9]]`. Go reads the inner bracket as a character.
func hasNestedClass(body string) bool {
	inside := false
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '\\':
			i++
		case '[':
			if inside {
				if !strings.HasPrefix(body[i:], "[:") {
					return true
				}
				if end := strings.Index(body[i:], ":]"); end > 0 {
					i += end + 1
				}
			}
			inside = true
		case ']':
			inside = false
		}
	}
	return false
}
