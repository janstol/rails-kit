package gem

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// Explanation says which direct dependencies bring a gem into the lockfile.
type Explanation struct {
	Name     string   `json:"name"`
	Version  string   `json:"version,omitempty"`
	Variants []string `json:"variants,omitempty"`
	Direct   bool     `json:"direct"`
	// Paths lead from a direct dependency to the gem. Each entry has the constraint set by the previous one, or by the Gemfile for the first.
	Paths [][]Dependency `json:"paths"`
	// OtherPaths is true when paths exist that are not in Paths.
	OtherPaths bool `json:"other_paths"`
}

// Paths count gem names once even when variants impose different constraints. The sorted union supplies a deterministic constraint for each edge.
func (l *Lockfile) addRequirements(g *Gem) {
	for _, d := range g.Dependencies {
		l.requirements[g.Name] = appendNewDependency(l.requirements[g.Name], d)
	}
}

// Why explains why the gem with the given name is in the lockfile, or returns nil if the name is unknown. An exact match wins over one that differs in case.
//
// Listing all paths is not usable, since there can be hundreds of them. Paths has a shortest one from every direct dependency that leads to the gem, and a shortest one through every gem that requires it and isn't covered by those.
func (l *Lockfile) Why(name string) *Explanation {
	target, ok := l.resolveName(name)
	if !ok {
		return nil
	}
	why := &Explanation{Name: target, Version: l.pluginVersions[target], Paths: [][]Dependency{}}
	if g := l.gems[target]; g != nil {
		why.Version = g.Version
		why.Variants = g.VariantVersions()
	}

	requiredBy := make(map[string][]string)
	for from, deps := range l.requirements {
		for _, d := range deps {
			requiredBy[d.Name] = append(requiredBy[d.Name], from)
		}
	}

	distances := distancesTo(target, requiredBy, nil)
	var roots []Dependency
	covered := make(map[string]bool)
	for _, d := range l.direct {
		if d.Name == target {
			why.Direct = true
		}
		if _, ok := distances[d.Name]; !ok {
			continue
		}
		roots = append(roots, d)
		path := l.shortestPath(d, distances)
		why.Paths = append(why.Paths, path)
		if len(path) > 1 {
			covered[path[len(path)-2].Name] = true
		}
	}

	for _, parent := range requiredBy[target] {
		if covered[parent] || parent == target {
			continue
		}
		distances := distancesTo(parent, requiredBy, map[string]bool{target: true})
		var best []Dependency
		for _, root := range roots {
			if _, ok := distances[root.Name]; !ok {
				continue
			}
			if path := l.shortestPath(root, distances); best == nil || comparePaths(path, best) < 0 {
				best = path
			}
		}
		if best != nil {
			i := slices.IndexFunc(l.requirements[parent], func(d Dependency) bool { return d.Name == target })
			why.Paths = append(why.Paths, append(best, l.requirements[parent][i]))
		}
	}

	slices.SortFunc(why.Paths, comparePaths)
	why.OtherPaths = l.hasMorePaths(target, roots, requiredBy, len(why.Paths))
	return why
}

// KnownNames returns the sorted names that Why can explain. This includes names without a locked version, such as bundler.
func (l *Lockfile) KnownNames() []string {
	names := make(map[string]bool)
	for name := range l.gems {
		names[name] = true
	}
	for name := range l.pluginVersions {
		names[name] = true
	}
	for _, d := range l.direct {
		names[d.Name] = true
	}
	for _, deps := range l.requirements {
		for _, d := range deps {
			names[d.Name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func (l *Lockfile) resolveName(name string) (string, bool) {
	known := l.KnownNames()
	if _, ok := slices.BinarySearch(known, name); ok {
		return name, true
	}
	i := slices.IndexFunc(known, func(k string) bool { return strings.EqualFold(k, name) })
	if i < 0 {
		return "", false
	}
	return known[i], true
}

// distancesTo returns the number of steps to target for every gem that leads to it without passing through a blocked one.
func distancesTo(target string, requiredBy map[string][]string, blocked map[string]bool) map[string]int {
	distances := map[string]int{target: 0}
	queue := []string{target}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for _, parent := range requiredBy[name] {
			if _, seen := distances[parent]; seen || blocked[parent] {
				continue
			}
			distances[parent] = distances[name] + 1
			queue = append(queue, parent)
		}
	}
	return distances
}

// shortestPath follows distances, which must contain root, down to the gem they were measured to. Among equally short paths it takes the first by name.
func (l *Lockfile) shortestPath(root Dependency, distances map[string]int) []Dependency {
	path := []Dependency{root}
	for left := distances[root.Name]; left > 0; left-- {
		var next Dependency
		for _, d := range l.requirements[path[len(path)-1].Name] {
			if distance, ok := distances[d.Name]; ok && distance == left-1 && (next.Name == "" || d.Name < next.Name) {
				next = d
			}
		}
		path = append(path, next)
	}
	return path
}

// comparePaths orders paths by length, then by the names from left to right.
func comparePaths(a, b []Dependency) int {
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return slices.CompareFunc(a, b, func(x, y Dependency) int { return strings.Compare(x.Name, y.Name) })
}

// hasMorePaths reports whether more than listed paths lead from roots to target. It stops at the first extra path, and it only takes steps from which target can still be reached, so that neither cycles nor shared dependencies cause exponential work.
func (l *Lockfile) hasMorePaths(target string, roots []Dependency, requiredBy map[string][]string, listed int) bool {
	found := 0
	onPath := make(map[string]bool)
	var visit func(name string)
	visit = func(name string) {
		if name == target {
			found++
			return
		}
		onPath[name] = true
		reachable := distancesTo(target, requiredBy, onPath)
		for _, d := range l.requirements[name] {
			if found > listed {
				break
			}
			if _, ok := reachable[d.Name]; ok {
				visit(d.Name)
			}
		}
		delete(onPath, name)
	}
	for _, root := range roots {
		if found > listed {
			break
		}
		visit(root.Name)
	}
	return found > listed
}
