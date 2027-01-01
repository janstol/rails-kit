package routes

import (
	"maps"
	"slices"

	"github.com/danielgatis/go-ruby-prism/parser"
)

// This file keeps the definitions of route concerns. Conditions are not evaluated, so a name can have a different definition on each path through them.

type routeConcern struct {
	path      string
	src       []byte
	nodes     []parser.Node
	supported bool
}

// concernBinding holds everything a name can stand for at one point in the route files. Exactly one alternative applies in Rails. Bindings never change, so equal pointers mean that the name was not defined again. A nil binding is a name without a definition.
type concernBinding struct {
	alternatives []concernAlternative
}

type concernAlternative struct {
	concern *routeConcern // nil where the name is not defined
	when    conditionPaths
}

func (b *concernBinding) all() []concernAlternative {
	if b == nil {
		return []concernAlternative{{}}
	}
	return b.alternatives
}

// concernSource identifies a `concern` call by its position in a file.
type concernSource struct {
	path   string
	offset int
}

// defineConcern gives name a new definition. A call that runs several times, for example in a file that two branches draw, always gives the same one.
func (p *staticParser) defineConcern(name string, call *parser.CallNode, concern routeConcern) {
	key := concernSource{path: concern.path, offset: call.Location.StartOffset}
	definition, known := p.definitions[key]
	if !known {
		definition = &concern
		p.definitions[key] = definition
	}
	p.concerns[name] = &concernBinding{alternatives: []concernAlternative{{concern: definition}}}
}

// branch is code that runs only under a condition.
type branch struct {
	when conditionPaths
	walk func() StaticResult
}

// walkBranches walks branches of which exactly one runs in Rails and returns the routes of all of them. A helper name or concern in one branch does not affect the others. Afterwards, the helper names of all branches are taken and concerns have the definitions of each branch.
func (p *staticParser) walkBranches(branches ...branch) StaticResult {
	helpersBefore, concernsBefore := p.usedHelpers, p.concerns
	helpers := maps.Clone(helpersBefore)
	concerns := make([]map[string]*concernBinding, len(branches))
	var result StaticResult
	for i, b := range branches {
		p.usedHelpers, p.concerns = maps.Clone(helpersBefore), maps.Clone(concernsBefore)
		result.append(b.walk())
		maps.Copy(helpers, p.usedHelpers)
		concerns[i] = p.concerns
	}
	p.usedHelpers, p.concerns = helpers, maps.Clone(concernsBefore)
	for _, after := range concerns {
		for name, binding := range after {
			if binding != concernsBefore[name] && p.concerns[name] == concernsBefore[name] {
				p.concerns[name] = p.mergeConcern(name, branches, concerns)
			}
		}
	}
	return result
}

// mergeConcern joins the bindings that a name has after each branch. A definition that several branches leave in place stays a single alternative, so its routes are listed once.
func (p *staticParser) mergeConcern(name string, branches []branch, concerns []map[string]*concernBinding) *concernBinding {
	merged := &concernBinding{}
	index := map[*routeConcern]int{}
	overflow := p.nextID()
	for i, b := range branches {
		for _, a := range concerns[i][name].all() {
			position, known := index[a.concern]
			if !known {
				position = len(merged.alternatives)
			}
			marker := matchCondition{id: overflow, branch: position}
			when, possible := b.when.and(a.when, marker)
			if !possible {
				continue
			}
			if known {
				existing := &merged.alternatives[position]
				existing.when = existing.when.or(when, marker)
				continue
			}
			index[a.concern] = position
			merged.alternatives = append(merged.alternatives, concernAlternative{concern: a.concern, when: when})
		}
	}
	if len(merged.alternatives) == 1 {
		merged.alternatives[0].when = nil // all branches have the same definition
		return merged
	}
	// Where the paths were too many, only the marker tells the alternatives apart, so all of them need it.
	if slices.ContainsFunc(merged.alternatives, func(a concernAlternative) bool { return a.when.has(overflow) }) {
		for i := range merged.alternatives {
			a := &merged.alternatives[i]
			marker := matchCondition{id: overflow, branch: i}
			a.when, _ = a.when.and(conditionPaths{{marker}}, marker)
		}
	}
	return merged
}

// expandConcerns returns the routes of the named concerns in the block of frame. Of a name with several definitions, it uses all that are possible under the conditions of the block.
func (p *staticParser) expandConcerns(names []string, routesPath string, lineNumber int, frame routeFrame) StaticResult {
	var result StaticResult
	for _, name := range names {
		var branches []branch
		defined, supported := false, false
		overflow := p.nextID()
		for i, a := range p.concerns[name].all() {
			inner := frame
			var possible bool
			if inner.match.conditions, possible = frame.match.conditions.and(a.when, matchCondition{id: overflow, branch: i}); !possible {
				continue
			}
			walk := func() StaticResult { return StaticResult{} }
			if a.concern != nil {
				defined = true
				if a.concern.supported {
					supported = true
					walk = func() StaticResult {
						return p.walkStatements(a.concern.path, a.concern.src, a.concern.nodes, inner, nil)
					}
				}
			}
			branches = append(branches, branch{when: a.when, walk: walk}) // without the conditions of frame, which do not apply to later uses
		}
		if !defined {
			result.Warnings = append(result.Warnings, staticWarning(routesPath, lineNumber, "route concern was not found: "+name))
			continue
		}
		if !supported {
			continue
		}
		if p.activeConcern[name] {
			result.Warnings = append(result.Warnings, staticWarning(routesPath, lineNumber, "cyclic route concern was skipped: "+name))
			continue
		}

		p.activeConcern[name] = true
		if len(branches) == 1 {
			result.append(branches[0].walk())
		} else {
			result.append(p.walkBranches(branches...))
		}
		delete(p.activeConcern, name)
	}
	return result
}
