package modelcontext

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/related"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/source"
)

func (s *side) readRoutes() []routes.RouteEntry {
	file := filepath.Join(s.root, "config/routes.rb")
	if _, err := os.Stat(file); err != nil {
		s.note(SectionRoutes, "config/routes.rb not found")
		return nil
	}
	parsed, err := routes.ParseStaticWithLocations(file, s.root, s.p)
	if err != nil {
		s.note(SectionRoutes, err.Error())
		return nil
	}
	normalize := func(warnings []routes.StaticWarning) []routes.StaticWarning {
		for i, w := range warnings {
			warnings[i].Path = source.RelPath(s.root, w.Path)
			warnings[i].Message = s.label + ": " + strings.ReplaceAll(w.Message, s.root+string(filepath.Separator), "")
		}
		return warnings
	}
	s.Syntax = append(s.Syntax, normalize(parsed.SyntaxErrors)...)
	s.Unsupported = append(s.Unsupported, normalize(parsed.Warnings)...)
	return parsed.Entries
}

func (b *Batch) compareRoutes(old, cur *side) {
	left, right := old.readRoutes(), cur.readRoutes()
	for controller := range cur.controllers {
		delete(old.controllers, controller)
	}
	old.routeHits(left, right, "removed")
	cur.routeHits(right, left, "added")
}

// Match occurrences in declaration order. Location is evidence, not part of route identity.
func (s *side) routeHits(entries, other []routes.RouteEntry, status string) {
	counts := map[routes.RouteEntry]int{}
	for _, r := range other {
		r.Location = nil
		counts[r]++
	}
	for _, r := range entries {
		key := r
		key.Location = nil
		controller, _, ok := strings.Cut(r.ControllerAction, "#")
		if counts[key] > 0 {
			counts[key]--
			if s.controllers[controller] {
				*s.Routes = append(*s.Routes, RouteHit{Status: "controller", Side: s.label, RouteEntry: r})
			}
			continue
		}
		*s.Routes = append(*s.Routes, RouteHit{Status: status, Side: s.label, RouteEntry: r})
		if !ok {
			continue
		}
		e := Evidence{Path: "config/routes.rb", Reason: r.ControllerAction}
		if r.Location != nil {
			e.Path = r.Location.Path
			e.Line = r.Location.StartLine
		}
		s.infer(related.ResourceCandidates(controller, "", s.p), e)
	}
}

func (s *side) dumpBytes() []byte {
	if s.dump == "" {
		s.note(SectionSchema, "no tracked schema dump found")
		return nil
	}
	data, err := os.ReadFile(filepath.Join(s.root, s.dump))
	if err != nil {
		s.note(SectionSchema, err.Error())
		return nil
	}
	return data
}

func (s *side) structure(data []byte) *schema.Structure {
	st, err := schema.ParseStructure(s.dump, data)
	if err != nil {
		s.note(SectionSchema, err.Error())
		return nil
	}
	for _, w := range st.Warnings {
		s.SchemaWarnings = append(s.SchemaWarnings, routes.StaticWarning{Path: s.dump, Line: w.Line, Message: s.label + ": " + w.Message})
	}
	return st
}

func (b *Batch) compareSchema(old, cur *side) {
	left, right := old.dumpBytes(), cur.dumpBytes()
	if left == nil || right == nil {
		return
	}
	if strings.HasSuffix(old.dump, ".sql") != strings.HasSuffix(cur.dump, ".sql") {
		cur.note(SectionSchema, "cannot compare different schema formats ("+old.dump+" and "+cur.dump+")")
		return
	}
	if bytes.Equal(left, right) {
		return
	}
	before, after := old.structure(left), cur.structure(right)
	if before == nil || after == nil {
		return
	}
	diff, err := schema.Compare(before, after, nil)
	if err != nil {
		cur.note(SectionSchema, err.Error())
		return
	}
	b.Schema = &SchemaChanges{old.dump, cur.dump, diff}
	dropped, added := map[string]bool{}, map[string]bool{}
	for _, t := range diff.Dropped {
		dropped[t.Name] = true
	}
	for _, t := range diff.Added {
		added[t.Name] = true
	}
	for _, t := range diff.Changed {
		dropped[t.Name] = true
		added[t.Name] = true
	}
	old.tables(before, dropped)
	cur.tables(after, added)
}

func (s *side) tables(st *schema.Structure, changed map[string]bool) {
	if len(changed) == 0 || s.reader == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(s.names)) {
		file := filepath.Join(s.root, s.cfg.ModelsPath, name+".rb")
		parsed, err := s.reader.Read(file)
		if err != nil {
			s.note(SectionSchema, err.Error())
			continue
		}
		if parsed.Kind == model.ClassModule || parsed.Kind == model.ClassAbstract {
			continue
		}
		table, err := ResolveTable(name, parsed.Summary, st.HasTable, s.p, func(visit func(model.Parent) bool) (*model.Unresolved, error) {
			return s.reader.WalkParents(file, visit)
		})
		if err != nil {
			continue
		}
		for _, candidate := range append([]string{table.Name}, table.OtherCandidates...) {
			if !changed[candidate] {
				continue
			}
			match := "exact"
			if len(table.OtherCandidates) > 0 {
				match = "ambiguous"
			} else if table.Inferred() {
				match = "inferred"
			}
			s.add(name, Evidence{Path: s.dump, Match: match, Reason: candidate + " (" + string(table.Source) + ")"})
		}
	}
}
