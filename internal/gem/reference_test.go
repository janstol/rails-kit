package gem

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRailsReferenceVariants(t *testing.T) {
	var specs []struct {
		Name, Version string
		Dependencies  []Dependency
	}
	testutil.ReadRailsReference(t, "specs.json", &specs)
	if len(specs) != 4 {
		t.Fatalf("got %d Bundler specs, want 4", len(specs))
	}
	lock, err := Parse(filepath.Join(testutil.RailsReferenceDir, "variants.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(lock.List()); got != 3 {
		t.Fatalf("got %d gems, want 3", got)
	}

	byName := make(map[string][]Variant)
	for _, spec := range specs {
		byName[spec.Name] = append(byName[spec.Name], Variant{Version: spec.Version, Dependencies: spec.Dependencies})
	}
	for name, want := range byName {
		g := lock.Find(name)
		if g == nil {
			t.Fatalf("missing gem %s", name)
		}
		variants := g.Variants
		if len(variants) == 0 {
			variants = []Variant{g.Variant}
		}
		if len(variants) != len(want) {
			t.Fatalf("%s: got %d variants, want %d", name, len(variants), len(want))
		}
		var union []Dependency
		for i, spec := range want {
			got := variants[i]
			if got.Version != spec.Version || !slices.Equal(got.Dependencies, spec.Dependencies) {
				t.Errorf("%s: got %s %v, want %s %v", name, got.Version, got.Dependencies, spec.Version, spec.Dependencies)
			}
			for _, dep := range spec.Dependencies {
				if !slices.Contains(union, dep) {
					union = append(union, dep)
				}
			}
		}
		if !slices.Equal(g.Dependencies, union) {
			t.Errorf("%s: dependency union %v, want %v", name, g.Dependencies, union)
		}
	}
}
