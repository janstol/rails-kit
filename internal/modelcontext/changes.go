package modelcontext

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/gitfile"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/related"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/source"
)

// Batch describes the tracked changes and the lookup evidence from both sides.
type Batch struct {
	Mode                                string                 `json:"mode"`
	Base                                string                 `json:"base"`
	Changes                             []gitfile.Change       `json:"changes"`
	Models                              []*Affected            `json:"models"`
	Schema                              *SchemaChanges         `json:"schema,omitempty"`
	Routes                              *[]RouteHit            `json:"routes,omitempty"`
	Unavailable                         []Unavailable          `json:"unavailable"`
	Syntax, Unsupported, SchemaWarnings []routes.StaticWarning `json:"-"`
	affected                            map[string]*Affected
}

type Affected struct {
	Path        string       `json:"path"`
	Evidence    []Evidence   `json:"evidence"`
	Definitions []Definition `json:"definitions,omitempty"`
	Related     []Evidence   `json:"related,omitempty"`
}

type Definition struct {
	Side  string `json:"side"`
	Class string `json:"class"`
	Line  int    `json:"line"`
}

type Evidence struct {
	Side   string `json:"side"`
	Path   string `json:"path"`
	Match  string `json:"match"`
	Reason string `json:"reason"`
	Line   int    `json:"line,omitempty"`
}

type SchemaChanges struct {
	Before string `json:"before"`
	After  string `json:"after"`
	schema.Diff
}

type RouteHit struct {
	Side   string `json:"side"`
	Status string `json:"status"`
	routes.RouteEntry
}

type side struct {
	*Batch
	root, label string
	cfg         config.Config
	p           *pluralize.Pluralizer
	snap        gitfile.Snapshot
	names       map[string]bool
	byBase      map[string][]string
	controllers map[string]bool
	hits        map[string]*Affected
	reader      *model.ColumnReader
	dump        string
}

const settings = ".rails-kit.yml"

// CollectChanges reads each side independently. Only the projected files are visible to the offline parsers.
func CollectChanges(root, revision string, staged bool, selected map[string]bool) (report *Batch, err error) {
	comparison, err := gitfile.Compare(root, revision, staged)
	if err != nil {
		return nil, err
	}
	b := &Batch{Mode: "diff", Base: comparison.Base, Changes: []gitfile.Change{}, Models: []*Affected{}, Unavailable: []Unavailable{}, affected: map[string]*Affected{}}
	if staged {
		b.Mode = "staged"
	}
	if selected[SectionRoutes] {
		b.Routes = &[]RouteHit{}
	}
	if len(comparison.Changes) == 0 {
		return b, comparison.Verify()
	}
	tmp, err := os.MkdirTemp("", "rails-kit-context-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if cleanupErr := os.RemoveAll(tmp); cleanupErr != nil && err == nil {
			report, err = nil, errors.New("could not remove temporary context files")
		}
	}()
	before := &side{Batch: b, label: "before", snap: comparison.Before}
	after := &side{Batch: b, label: "after", snap: comparison.After}
	if err = b.collect(tmp, before, after, comparison.Changes, selected); err != nil {
		return nil, errors.New(strings.ReplaceAll(err.Error(), tmp+string(filepath.Separator), ""))
	}
	for _, key := range slices.Sorted(maps.Keys(b.affected)) {
		m := b.affected[key]
		m.Evidence = sortedEvidence(m.Evidence)
		m.Related = sortedEvidence(m.Related)
		b.Models = append(b.Models, m)
	}
	slices.SortFunc(b.Unavailable, func(a, b Unavailable) int {
		return cmp.Or(strings.Compare(a.Section, b.Section), strings.Compare(a.Reason, b.Reason))
	})
	b.Unavailable = slices.CompactFunc(b.Unavailable, func(a, b Unavailable) bool { return a.Section == b.Section && a.Reason == b.Reason })
	return b, comparison.Verify()
}

func sortedEvidence(entries []Evidence) []Evidence {
	slices.SortFunc(entries, func(a, b Evidence) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), strings.Compare(b.Side, a.Side), strings.Compare(a.Reason, b.Reason), strings.Compare(a.Match, b.Match))
	})
	return slices.Compact(entries)
}

func (b *Batch) collect(tmp string, old, cur *side, changes []gitfile.Change, selected map[string]bool) error {
	for _, s := range []*side{old, cur} {
		if err := s.prepare(filepath.Join(tmp, s.label)); err != nil {
			return err
		}
	}
	for _, c := range changes {
		left := old.changed(c.Old)
		right := cur.changed(c.New)
		if left || right {
			b.Changes = append(b.Changes, c)
		}
	}
	if len(b.Changes) == 0 {
		return nil
	}
	for _, s := range []*side{old, cur} {
		s.skipped(selected)
		if err := s.project(selected); err != nil {
			return err
		}
		if (selected[SectionModel] || selected[SectionSchema]) && len(s.names) > 0 {
			reader, err := model.NewColumnReader(s.root, s.cfg)
			if err != nil {
				return err
			}
			defer reader.Close()
			s.reader = reader
		}
	}
	if selected[SectionRoutes] {
		b.compareRoutes(old, cur)
	}
	if selected[SectionSchema] {
		b.compareSchema(old, cur)
	}
	for _, s := range []*side{old, cur} {
		if selected[SectionModel] {
			s.definitions()
		}
		if selected[SectionRelated] {
			s.relatedFiles()
		}
	}
	return nil
}

func (s *side) prepare(root string) error {
	s.root = root
	if err := os.Mkdir(root, 0700); err != nil {
		return err
	}
	if slices.Contains(s.snap.Paths, settings) {
		if err := s.snap.Project(root, []string{settings}); err != nil {
			return err
		}
	}
	cfg, paths, err := config.LoadWithPaths(root)
	if err != nil {
		return fmt.Errorf("%s %s: %w", s.label, settings, err)
	}
	for _, item := range paths {
		if !filepath.IsLocal(item.Value) {
			return fmt.Errorf("%s %s: %s must stay inside the Rails root for Git context", s.label, settings, item.Key)
		}
	}
	s.cfg = cfg
	s.p = pluralize.New(cfg.Plurals)
	s.names = map[string]bool{}
	s.byBase = map[string][]string{}
	s.controllers = map[string]bool{}
	s.hits = map[string]*Affected{}
	for _, file := range s.snap.Paths {
		if name, ok := under(file, cfg.ModelsPath, ".rb"); ok {
			s.names[name] = true
			s.byBase[path.Base(name)] = append(s.byBase[path.Base(name)], name)
		}
	}
	return nil
}

func (s *side) skipped(selected map[string]bool) {
	for _, file := range s.snap.Skipped {
		if routeFile(file) && !selected[SectionRoutes] || s.dumpFile(file) && !selected[SectionSchema] {
			continue
		}
		if s.relevant(file) || s.inRelatedRoot(file) {
			s.note("files", file+" is a link, submodule or unsupported file")
		}
	}
}

func under(file, dir, suffix string) (string, bool) {
	prefix := path.Clean(filepath.ToSlash(dir)) + "/"
	if prefix == "./" {
		prefix = ""
	}
	rel, ok := strings.CutPrefix(file, prefix)
	return strings.TrimSuffix(rel, suffix), ok && strings.HasSuffix(rel, suffix)
}

func routeFile(file string) bool {
	return file == "config/routes.rb" || strings.HasPrefix(file, "config/routes/") && strings.HasSuffix(file, ".rb")
}

func (s *side) dumpFile(file string) bool {
	primary := path.Clean(filepath.ToSlash(s.cfg.SchemaPath))
	return file == primary || file == config.AlternateSchemaPath(primary)
}

// Service tests can mirror an operation directory (orders/create_spec.rb) without a _service suffix.
func (s *side) candidates(file string) []string {
	if rel, ok := under(file, s.cfg.TestServicesPath, "_test.rb"); ok {
		return related.ServiceCandidates(rel+".rb", s.p)
	}
	if rel, ok := under(file, s.cfg.SpecServicesPath, "_spec.rb"); ok {
		return related.ServiceCandidates(rel+".rb", s.p)
	}
	return related.PathCandidates(s.cfg, file, s.p)
}

func (s *side) relevant(file string) bool {
	if file == "" {
		return false
	}
	_, isModel := under(file, s.cfg.ModelsPath, ".rb")
	return isModel || file == settings || routeFile(file) || s.dumpFile(file) || strings.HasPrefix(file, "db/migrate/") || len(s.candidates(file)) > 0
}

func (s *side) project(selected map[string]bool) error {
	var names []string
	for _, file := range s.snap.Paths {
		_, isModel := under(file, s.cfg.ModelsPath, ".rb")
		_, concern := under(file, s.cfg.ModelConcernsPath, ".rb")
		needModel := (selected[SectionModel] || selected[SectionSchema]) && (isModel || concern)
		if needModel || selected[SectionRoutes] && routeFile(file) || selected[SectionSchema] && s.dumpFile(file) {
			names = append(names, file)
		}
	}
	if err := s.snap.Project(s.root, names); err != nil {
		return err
	}
	file := config.ResolveSchemaPath(s.root, s.cfg)
	if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
		s.dump = source.RelPath(s.root, file)
	}
	return nil
}

func (s *side) note(section, reason string) {
	s.Unavailable = append(s.Unavailable, Unavailable{Section: section, Reason: s.label + ": " + strings.ReplaceAll(reason, s.root+string(filepath.Separator), "")})
}

func (s *side) inRelatedRoot(file string) bool {
	for _, prefix := range related.PathPrefixes(s.cfg) {
		if strings.HasPrefix(file+"/", prefix) {
			return true
		}
	}
	return false
}

func (s *side) changed(file string) bool {
	if slices.Contains(s.snap.Skipped, file) {
		return s.relevant(file) || s.inRelatedRoot(file)
	}
	if !s.relevant(file) {
		return false
	}
	if file == settings || routeFile(file) || s.dumpFile(file) {
		return true
	}
	if strings.HasPrefix(file, "db/migrate/") {
		s.note("migration", file+" is file evidence only")
		return true
	}
	if name, ok := under(file, s.cfg.ModelsPath, ".rb"); ok {
		if s.names[name] {
			s.add(name, Evidence{Path: file, Match: "exact", Reason: "model"})
		}
		return true
	}
	reason := string(related.MatchExactName)
	if controller, ok := under(file, s.cfg.ControllersPath, "_controller.rb"); ok {
		s.controllers[controller] = true
		reason = "controller"
	} else if s.segmentMatch(file) {
		reason = string(related.MatchNameSegment)
	}
	s.infer(s.candidates(file), Evidence{Path: file, Reason: reason})
	return true
}

func (s *side) matches(candidates []string) []string {
	var exact, fallback []string
	for _, name := range candidates {
		if s.names[name] {
			exact = append(exact, name)
		}
		fallback = append(fallback, s.byBase[path.Base(name)]...)
	}
	if len(exact) == 0 {
		exact = fallback
	}
	slices.Sort(exact)
	return slices.Compact(exact)
}

func (s *side) infer(candidates []string, e Evidence) {
	names := s.matches(candidates)
	if len(names) == 0 {
		s.note(SectionModel, e.Path+" ("+e.Reason+"): no matching model")
		return
	}
	e.Match = "inferred"
	if len(names) > 1 {
		e.Match = "ambiguous"
	}
	for _, name := range names {
		s.add(name, e)
	}
}

func (s *side) add(name string, e Evidence) {
	file := path.Join(filepath.ToSlash(s.cfg.ModelsPath), name+".rb")
	m := s.affected[file]
	if m == nil {
		m = &Affected{Path: file}
		s.affected[file] = m
	}
	e.Side = s.label
	m.Evidence = append(m.Evidence, e)
	s.hits[name] = m
}

// Reverse the path rules once per snapshot instead of walking every directory for each affected model.
func (s *side) relatedFiles() {
	if len(s.hits) == 0 {
		return
	}
	for _, file := range s.snap.Paths {
		candidates := s.candidates(file)
		if len(candidates) == 0 {
			continue
		}
		names := s.matches(candidates)
		reason := string(related.MatchExactName)
		if s.segmentMatch(file) {
			reason = string(related.MatchNameSegment)
		}
		match := "inferred"
		if len(names) > 1 {
			match = "ambiguous"
		}
		for _, name := range names {
			if m := s.hits[name]; m != nil && file != m.Path {
				m.Related = append(m.Related, Evidence{Side: s.label, Path: file, Match: match, Reason: reason})
			}
		}
	}
}

func (s *side) definitions() {
	if len(s.hits) == 0 || s.reader == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(s.hits)) {
		m := s.hits[name]
		parsed, err := s.reader.Read(filepath.Join(s.root, m.Path))
		if err != nil {
			s.note(SectionModel, err.Error())
			continue
		}
		m.Definitions = append(m.Definitions, Definition{s.label, parsed.Summary.ClassName, parsed.Location.StartLine})
		for _, f := range parsed.Files {
			for _, d := range f.ParseErrors {
				s.Syntax = append(s.Syntax, routes.StaticWarning{Path: source.RelPath(s.root, f.Path), Line: d.Line, Message: s.label + ": " + d.Message})
			}
		}
	}
}

func (s *side) segmentMatch(file string) bool {
	for _, dir := range []string{s.cfg.ServicesPath, s.cfg.TestServicesPath, s.cfg.SpecServicesPath, s.cfg.FormersPath} {
		if _, ok := under(file, dir, ".rb"); ok {
			return true
		}
	}
	return false
}
