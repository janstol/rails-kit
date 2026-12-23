package routes

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// frameworkTargets are the targets of routes that Rails and its standard gems add to an app on their own.
var frameworkTargets = []struct{ prefix, name string }{
	{"active_storage/", "Active Storage"},
	{"action_mailbox/", "Action Mailbox"},
	{"rails/conductor/", "Action Mailbox"},
	{"turbo/native/", "Turbo"},
	{"#<Sprockets::", "Sprockets"},
}

var (
	reOptionalSegment = regexp.MustCompile(`/(\(+)/?`)
	reObjectTarget    = regexp.MustCompile(`^#<[A-Z]\w*(?:::[A-Z]\w*)*`)
)

// Comparison lists the differences between the static routes and those of Rails. Every route has one verb and a normalized path and target.
type Comparison struct {
	Matching          int                `json:"matching"`
	OnlyInRails       []RouteEntry       `json:"only_in_rails"`
	OnlyInStatic      []RouteEntry       `json:"only_in_static"`
	TargetDifferences []TargetDifference `json:"target_differences"`
	HelperDifferences []HelperDifference `json:"helper_differences"`
	// FrameworkRoutes exist only in Rails because Rails adds them itself. They are not a difference.
	FrameworkRoutes []RouteEntry `json:"framework_routes"`
}

// TargetDifference is a route that both sides have with different targets.
type TargetDifference struct {
	Verb       string `json:"verb"`
	URIPattern string `json:"uri_pattern"`
	Static     string `json:"static"`
	Rails      string `json:"rails"`
}

// HelperDifference is a path that both sides have with different helper names.
type HelperDifference struct {
	URIPattern string   `json:"uri_pattern"`
	Static     []string `json:"static"`
	Rails      []string `json:"rails"`
}

// Empty reports whether no differences were found.
func (c Comparison) Empty() bool {
	return len(c.OnlyInRails) == 0 && len(c.OnlyInStatic) == 0 && len(c.TargetDifferences) == 0 && len(c.HelperDifferences) == 0
}

// FrameworkNames returns the parts of Rails that FrameworkRoutes come from.
func (c Comparison) FrameworkNames() []string {
	var names []string
	for _, f := range frameworkTargets {
		if !slices.Contains(names, f.name) && slices.ContainsFunc(c.FrameworkRoutes, func(e RouteEntry) bool { return strings.HasPrefix(e.ControllerAction, f.prefix) }) {
			names = append(names, f.name)
		}
	}
	return names
}

// comparedRoute is one verb of a route, in normal form.
type comparedRoute struct {
	RouteEntry
	helpers  []string
	selected bool // matches the patterns
	paired   bool // the other side has the same verb and path
}

type routeKey struct{ verb, path, target string }

func (r *comparedRoute) key() routeKey {
	return routeKey{r.Verb, r.URIPattern, r.ControllerAction}
}

// endpoint is the key without the target.
func (r *comparedRoute) endpoint() routeKey {
	return routeKey{verb: r.Verb, path: r.URIPattern}
}

// Compare finds the differences between static routes and the app's routes from Rails.
// With patterns, only routes that match one of them on either side are reported. All routes are compared first, so that a route with another target is not taken for a missing one.
// Returns ErrNoMatch if no route on either side matches.
func Compare(static, rails []RouteEntry, patterns ...string) (Comparison, error) {
	staticRoutes, railsRoutes := normalizeRoutes(static, patterns), normalizeRoutes(rails, patterns)
	isSelected := func(r *comparedRoute) bool { return r.selected }
	if len(patterns) > 0 && !slices.ContainsFunc(staticRoutes, isSelected) && !slices.ContainsFunc(railsRoutes, isSelected) {
		return Comparison{}, fmt.Errorf("%w: %s", ErrNoMatch, strings.Join(patterns, ", "))
	}

	// The lists are never nil, so that they are [] in JSON.
	result := Comparison{
		OnlyInRails: []RouteEntry{}, OnlyInStatic: []RouteEntry{}, FrameworkRoutes: []RouteEntry{},
		TargetDifferences: []TargetDifference{}, HelperDifferences: []HelperDifference{},
	}

	pair := func(s, r *comparedRoute) {
		s.paired, r.paired = true, true
		switch {
		case !s.selected && !r.selected:
		case s.ControllerAction == r.ControllerAction || strings.HasPrefix(r.ControllerAction, "#<"):
			// Static parsing cannot know how Rails prints an object, so only its route has to exist.
			result.Matching++
		default:
			result.TargetDifferences = append(result.TargetDifferences, TargetDifference{Verb: s.Verb, URIPattern: s.URIPattern, Static: s.ControllerAction, Rails: r.ControllerAction})
		}
	}

	// Equal routes first, then the remaining ones with the same verb and path, in table order.
	for _, key := range []func(*comparedRoute) routeKey{(*comparedRoute).key, (*comparedRoute).endpoint} {
		waiting := make(map[routeKey][]*comparedRoute)
		for _, r := range railsRoutes {
			if !r.paired {
				waiting[key(r)] = append(waiting[key(r)], r)
			}
		}
		for _, s := range staticRoutes {
			if candidates := waiting[key(s)]; !s.paired && len(candidates) > 0 {
				pair(s, candidates[0])
				waiting[key(s)] = candidates[1:]
			}
		}
	}

	for _, s := range staticRoutes {
		if !s.paired && s.selected {
			result.OnlyInStatic = append(result.OnlyInStatic, s.RouteEntry)
		}
	}
	for _, r := range railsRoutes {
		switch {
		case r.paired || !r.selected:
		case isFrameworkRoute(r.RouteEntry):
			result.FrameworkRoutes = append(result.FrameworkRoutes, r.RouteEntry)
		default:
			result.OnlyInRails = append(result.OnlyInRails, r.RouteEntry)
		}
	}
	result.HelperDifferences = append(result.HelperDifferences, compareHelpers(staticRoutes, railsRoutes)...)

	for _, list := range [][]RouteEntry{result.OnlyInRails, result.OnlyInStatic, result.FrameworkRoutes} {
		slices.SortStableFunc(list, func(a, b RouteEntry) int {
			return cmp.Or(cmp.Compare(a.URIPattern, b.URIPattern), cmp.Compare(a.Verb, b.Verb), cmp.Compare(a.ControllerAction, b.ControllerAction))
		})
	}
	slices.SortStableFunc(result.TargetDifferences, func(a, b TargetDifference) int {
		return cmp.Or(cmp.Compare(a.URIPattern, b.URIPattern), cmp.Compare(a.Verb, b.Verb), cmp.Compare(a.Static, b.Static))
	})
	return result, nil
}

func isFrameworkRoute(e RouteEntry) bool {
	for _, f := range frameworkTargets {
		if strings.HasPrefix(e.ControllerAction, f.prefix) {
			return true
		}
	}
	return false
}

// pathHelpers collects the helper names of one path on one side.
type pathHelpers struct {
	all    map[string]bool
	paired map[string]bool // only from routes that the other side has too
}

// compareHelpers compares the names per path, sorted by path, because the row that shows the name can differ.
// A name that is only on a route missing on the other side is no difference of its own, since that route is reported already.
func compareHelpers(static, rails []*comparedRoute) []HelperDifference {
	selected := make(map[string]bool)
	collect := func(list []*comparedRoute) map[string]pathHelpers {
		paths := make(map[string]pathHelpers)
		for _, r := range list {
			if r.selected {
				selected[r.URIPattern] = true
			}
			names, ok := paths[r.URIPattern]
			if !ok {
				names = pathHelpers{all: make(map[string]bool), paired: make(map[string]bool)}
				paths[r.URIPattern] = names
			}
			for _, helper := range r.helpers {
				names.all[helper] = true
				if r.paired {
					names.paired[helper] = true
				}
			}
		}
		return paths
	}
	staticPaths, railsPaths := collect(static), collect(rails)

	hasOther := func(names, other map[string]bool) bool {
		for name := range names {
			if !other[name] {
				return true
			}
		}
		return false
	}
	// A list without names must be [] in JSON.
	sorted := func(names map[string]bool) []string {
		return append([]string{}, slices.Sorted(maps.Keys(names))...)
	}

	var differences []HelperDifference
	for _, path := range slices.Sorted(maps.Keys(selected)) {
		s, r := staticPaths[path], railsPaths[path]
		if hasOther(s.paired, r.all) || hasOther(r.paired, s.all) {
			differences = append(differences, HelperDifference{URIPattern: path, Static: sorted(s.all), Rails: sorted(r.all)})
		}
	}
	return differences
}

// normalizeRoutes splits combined verbs and brings paths and targets into a form that is equal on both sides. Identical routes are merged.
func normalizeRoutes(entries []RouteEntry, patterns []string) []*comparedRoute {
	var list []*comparedRoute
	seen := make(map[routeKey]*comparedRoute)
	for _, e := range entries {
		normal := RouteEntry{Prefix: e.Prefix, Verb: e.Verb, URIPattern: normalizePath(e.URIPattern), ControllerAction: normalizeTarget(e.ControllerAction)}
		selected := len(patterns) == 0 || e.matches(patterns) || normal.matches(patterns)
		for _, verb := range strings.Split(e.Verb, "|") {
			route := &comparedRoute{RouteEntry: normal}
			route.Verb = verb
			if first, ok := seen[route.key()]; ok {
				route = first
			} else {
				seen[route.key()] = route
				list = append(list, route)
			}
			route.selected = route.selected || selected
			if e.Prefix != "" {
				route.helpers = append(route.helpers, e.Prefix)
			}
		}
	}
	return list
}

func normalizePath(path string) string {
	path = strings.TrimSuffix(path, "(.:format)")
	// Rails moves the slash into an optional segment: /(:locale)/books becomes (/:locale)/books.
	path = reOptionalSegment.ReplaceAllString(path, "$1/")
	if trimmed := strings.TrimRight(path, "/"); trimmed != "" {
		return trimmed
	}
	return "/"
}

// normalizeTarget removes constraints and defaults, whose text depends on the Ruby version. A multi-line constraint has no closing brace on this line.
// Objects are reduced to their class, because Rails prints their address and state.
func normalizeTarget(target string) string {
	if class := reObjectTarget.FindString(target); class != "" {
		return class + ">"
	}
	target, _, _ = strings.Cut(target, " {")
	return target
}
