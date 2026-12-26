package gem

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// SourceType identifies where a gem comes from.
type SourceType string

const (
	SourceRubygems SourceType = "rubygems"
	SourceGit      SourceType = "git"
	SourcePath     SourceType = "path"
)

// Dependency is a gem dependency with its version constraint.
type Dependency struct {
	Name       string `json:"name"`
	Constraint string `json:"constraint,omitempty"`
}

// Gem holds parsed information about a single gem.
type Gem struct {
	Name string `json:"name"`
	Variant
	Variants []Variant `json:"variants,omitempty"`
}

// Variant is one locked spec, including any platform suffix in Version.
type Variant struct {
	Version      string       `json:"version"`
	Source       SourceType   `json:"source"`
	SourceURL    string       `json:"source_url"`
	Revision     string       `json:"revision,omitempty"`
	Branch       string       `json:"branch,omitempty"`
	Tag          string       `json:"tag,omitempty"`
	Ref          string       `json:"ref,omitempty"`
	Dependencies []Dependency `json:"dependencies,omitempty"`
}

// VariantVersions returns the raw versions for list and explanation output.
func (g *Gem) VariantVersions() []string {
	var versions []string
	for _, v := range g.Variants {
		versions = append(versions, v.Version)
	}
	return versions
}

// Lockfile holds all parsed data from a Gemfile.lock.
type Lockfile struct {
	gems           map[string]*Gem
	rubyVersion    string
	bundlerVersion string
	platforms      []string

	// The fields below are read only by Why. Paths use one edge per gem name and include plugins.
	direct         []Dependency
	requirements   map[string][]Dependency
	pluginVersions map[string]string
}

// RubyVersion returns the Ruby version recorded in Gemfile.lock.
func (l *Lockfile) RubyVersion() string { return l.rubyVersion }

// BundlerVersion returns the Bundler version recorded in Gemfile.lock.
func (l *Lockfile) BundlerVersion() string { return l.bundlerVersion }

// Platforms returns the platforms recorded in Gemfile.lock.
func (l *Lockfile) Platforms() []string {
	return append([]string(nil), l.platforms...)
}

// List returns all gems sorted alphabetically by name.
func (l *Lockfile) List() []Gem {
	gems := make([]Gem, 0, len(l.gems))
	for _, g := range l.gems {
		gems = append(gems, *g)
	}
	sort.Slice(gems, func(i, j int) bool {
		return gems[i].Name < gems[j].Name
	})
	return gems
}

// Find returns the gem with the given name (case-insensitive), or nil if not found.
func (l *Lockfile) Find(name string) *Gem {
	lower := strings.ToLower(name)
	for k, g := range l.gems {
		if strings.ToLower(k) == lower {
			return g
		}
	}
	return nil
}

var (
	reGemEntry = regexp.MustCompile(`^    (\S+) \(([^)]+)\)$`)
	reGemDep   = regexp.MustCompile(`^      (\S+)(?: \(([^)]+)\))?$`)
	reRemote   = regexp.MustCompile(`^  remote: (.+)$`)
	reRevision = regexp.MustCompile(`^  revision: (.+)$`)
	reBranch   = regexp.MustCompile(`^  branch: (.+)$`)
	reTag      = regexp.MustCompile(`^  tag: (.+)$`)
	reRef      = regexp.MustCompile(`^  ref: (.+)$`)
	reDirect   = regexp.MustCompile(`^  (\S+?)(?: \(([^)]+)\))?!?$`)
)

type sectionType int

const (
	sectionNone sectionType = iota
	sectionGEM
	sectionGIT
	sectionPATH
	sectionPlugin
	sectionOther
)

// sectionContext holds metadata accumulated for the current GEM/GIT/PATH block.
type sectionContext struct {
	kind      sectionType
	remote    string
	revision  string
	branch    string
	tag       string
	ref       string
	inSpecs   bool
	sourceURL string // normalized: for GEM this is the remote, for GIT/PATH also the remote
}

func (c *sectionContext) reset(kind sectionType) {
	c.kind = kind
	c.remote = ""
	c.revision = ""
	c.branch = ""
	c.tag = ""
	c.ref = ""
	c.inSpecs = false
	c.sourceURL = ""
}

func (c *sectionContext) sourceType() SourceType {
	switch c.kind {
	case sectionGEM:
		return SourceRubygems
	case sectionGIT:
		return SourceGit
	case sectionPATH:
		return SourcePath
	default:
		return SourceRubygems
	}
}

// Parse reads a Gemfile.lock file and returns the parsed Lockfile. Like Bundler, it fails on merge conflict markers, because gems could be missing or have the version of the other branch.
func Parse(path string) (*Lockfile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("opening Gemfile.lock: %w", err)
	}
	if hasConflictMarkers(data) {
		return nil, fmt.Errorf("%s contains merge conflict markers", filepath.Base(path))
	}

	lf := &Lockfile{
		gems:           make(map[string]*Gem),
		requirements:   make(map[string][]Dependency),
		pluginVersions: make(map[string]string),
	}
	parseMetadata(data, lf)
	ctx := &sectionContext{}
	specs := make(map[string][]Variant)
	plugins := make(map[string][]Variant)
	var currentGem *Variant

	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()

		// Blank line: reset section context (sections are separated by blank lines)
		if strings.TrimSpace(line) == "" {
			ctx.reset(sectionNone)
			currentGem = nil
			continue
		}

		// Unindented line: section header
		if len(line) > 0 && line[0] != ' ' {
			currentGem = nil
			switch strings.TrimSpace(line) {
			case "GEM":
				ctx.reset(sectionGEM)
			case "GIT":
				ctx.reset(sectionGIT)
			case "PATH":
				ctx.reset(sectionPATH)
			case "PLUGIN SOURCE":
				ctx.reset(sectionPlugin)
			default:
				ctx.reset(sectionOther)
			}
			continue
		}

		// Only parse details inside sections with specs
		if ctx.kind == sectionNone || ctx.kind == sectionOther {
			continue
		}

		// 2-space indented lines: metadata or "specs:"
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "specs:" {
				ctx.inSpecs = true
				continue
			}
			if m := reRemote.FindStringSubmatch(line); m != nil {
				ctx.remote = strings.TrimSpace(m[1])
				ctx.sourceURL = ctx.remote
				continue
			}
			if m := reRevision.FindStringSubmatch(line); m != nil {
				ctx.revision = strings.TrimSpace(m[1])
				continue
			}
			if m := reBranch.FindStringSubmatch(line); m != nil {
				ctx.branch = strings.TrimSpace(m[1])
				continue
			}
			if m := reTag.FindStringSubmatch(line); m != nil {
				ctx.tag = strings.TrimSpace(m[1])
				continue
			}
			if m := reRef.FindStringSubmatch(line); m != nil {
				ctx.ref = strings.TrimSpace(m[1])
				continue
			}
			continue
		}

		if !ctx.inSpecs {
			continue
		}

		// 4-space indent: gem entry
		if m := reGemEntry.FindStringSubmatch(line); m != nil {
			name := m[1]
			version := m[2]
			g := Variant{
				Version:   version,
				Source:    ctx.sourceType(),
				SourceURL: ctx.sourceURL,
				Revision:  ctx.revision,
				Branch:    ctx.branch,
				Tag:       ctx.tag,
				Ref:       ctx.ref,
			}
			group := specs
			if ctx.kind == sectionPlugin {
				group = plugins
			}
			group[name] = append(group[name], g)
			currentGem = &group[name][len(group[name])-1]
			continue
		}

		// 6-space indent: dependency of the current gem
		if currentGem != nil {
			if m := reGemDep.FindStringSubmatch(line); m != nil {
				dep := Dependency{Name: m[1]}
				if len(m) > 2 {
					dep.Constraint = m[2]
				}
				currentGem.Dependencies = append(currentGem.Dependencies, dep)
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scanning Gemfile.lock: %w", err)
	}

	for name, variants := range specs {
		g := summarize(name, variants, lf.platforms)
		lf.gems[name] = g
		lf.addRequirements(g)
	}
	for name, variants := range plugins {
		g := summarize(name, variants, lf.platforms)
		lf.pluginVersions[name] = g.Version
		lf.addRequirements(g)
	}
	return lf, nil
}

func summarize(name string, variants []Variant, platforms []string) *Gem {
	if len(variants) == 1 {
		return &Gem{Name: name, Variant: variants[0]}
	}

	// A matching bare version can itself contain a hyphen, e.g. 2.0-rc1. Only strip a suffix listed in PLATFORMS when identifying that pair.
	generic := make(map[string]bool)
	for _, v := range variants {
		base := v.Version
		for _, platform := range platforms {
			if prefix, ok := strings.CutSuffix(v.Version, "-"+platform); ok && len(prefix) < len(base) {
				base = prefix
			}
		}
		if base != v.Version || !strings.Contains(base, "-") {
			generic[base] = true
		}
	}
	slices.SortFunc(variants, func(a, b Variant) int {
		if generic[a.Version] != generic[b.Version] {
			if generic[a.Version] {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Version, b.Version), cmp.Compare(a.Source, b.Source), cmp.Compare(a.SourceURL, b.SourceURL),
			cmp.Compare(a.Revision, b.Revision), cmp.Compare(a.Branch, b.Branch), cmp.Compare(a.Tag, b.Tag), cmp.Compare(a.Ref, b.Ref),
			slices.CompareFunc(a.Dependencies, b.Dependencies, compareDependencies))
	})

	var deps []Dependency
	for _, v := range variants {
		deps = append(deps, v.Dependencies...)
	}
	slices.SortFunc(deps, compareDependencies)
	g := &Gem{Name: name, Variant: variants[0], Variants: variants}
	g.Dependencies = slices.Compact(deps)
	return g
}

func compareDependencies(a, b Dependency) int {
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Constraint, b.Constraint))
}

func parseMetadata(data []byte, lf *Lockfile) {
	var section string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if line != "" && line[0] != ' ' {
			section = strings.TrimSpace(line)
			continue
		}
		value := strings.TrimSpace(line)
		if value == "" {
			continue
		}
		switch section {
		case "PLATFORMS":
			lf.platforms = append(lf.platforms, value)
		case "RUBY VERSION":
			lf.rubyVersion = strings.TrimPrefix(value, "ruby ")
		case "BUNDLED WITH":
			lf.bundlerVersion = value
		case "DEPENDENCIES":
			if m := reDirect.FindStringSubmatch(line); m != nil {
				lf.direct = appendNewDependency(lf.direct, Dependency{Name: m[1], Constraint: m[2]})
			}
		}
	}
}

// appendNewDependency appends dep unless deps already has a gem of that name.
func appendNewDependency(deps []Dependency, dep Dependency) []Dependency {
	for _, d := range deps {
		if d.Name == dep.Name {
			return deps
		}
	}
	return append(deps, dep)
}

func hasConflictMarkers(data []byte) bool {
	for line := range bytes.Lines(data) {
		if isConflictMarker(string(line)) {
			return true
		}
	}
	return false
}

func isConflictMarker(line string) bool {
	for _, marker := range []string{"<<<<<<<", "|||||||", "=======", ">>>>>>>"} {
		if strings.HasPrefix(line, marker) {
			return true
		}
	}
	return false
}
