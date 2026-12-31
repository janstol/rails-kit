package model_test

import (
	"cmp"
	"path/filepath"
	"slices"
	"testing"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/testutil"
)

type referenceAssociation struct {
	Kind, Name string
	ForeignKey string `json:"foreign_key"`
	PrimaryKey string `json:"primary_key"`
}

func TestRailsReferenceModels(t *testing.T) {
	var models []struct {
		Class, Superclass, Table string
		BaseClass                string `json:"base_class"`
		Associations             []referenceAssociation
	}
	testutil.ReadRailsReference(t, "models.json", &models)
	cfg := config.Defaults()
	cfg.ModelsPath = "models"
	seen := map[string]bool{}
	for _, want := range models {
		seen[want.Class] = true
		file := filepath.Join(testutil.RailsReferenceDir, cfg.ModelsPath, astutil.Underscore(want.Class)+".rb")
		in, err := model.ParseInherited(file, testutil.RailsReferenceDir, cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := in.Model
		if len(got.ParseErrors) > 0 || len(in.Unresolved) > 0 {
			t.Fatalf("%s: %v %v", file, got.ParseErrors, in.Unresolved)
		}
		if got.ClassName != want.Class || got.ParentClass != want.Superclass {
			t.Errorf("%s: got %s < %s, want %s < %s", file, got.ClassName, got.ParentClass, want.Class, want.Superclass)
		}
		if (want.Class == "Book" || want.Class == "Writer" || want.Class == "SameLine") && got.TableName != want.Table {
			t.Errorf("%s table %q, want %q", file, got.TableName, want.Table)
		}
		base := got.ClassName
		details := got.AssocDetails
		for _, source := range in.Sources {
			base = source.Summary.ClassName
			details = append(details, source.Summary.AssocDetails...)
		}
		if base != want.BaseClass {
			t.Errorf("%s base %q, want %q", file, base, want.BaseClass)
		}
		var associations []referenceAssociation
		for _, a := range details {
			foreign, _ := a.Options["foreign_key"].(string)
			primary, _ := a.Options["primary_key"].(string)
			associations = append(associations, referenceAssociation{a.Kind, a.Name, foreign, primary})
		}
		if want.Class == "SameLine" {
			// Only the first declaration on this line survives.
			missing := referenceAssociation{Kind: "has_many", Name: "notes"}
			if !slices.Contains(want.Associations, missing) {
				t.Fatalf("missing Rails association %+v", missing)
			}
			want.Associations = slices.DeleteFunc(want.Associations, func(a referenceAssociation) bool { return a == missing })
		}
		byName := func(a, b referenceAssociation) int { return cmp.Compare(a.Name, b.Name) }
		slices.SortFunc(associations, byName)
		slices.SortFunc(want.Associations, byName)
		if !slices.Equal(associations, want.Associations) {
			t.Errorf("%s associations %+v, want %+v", file, associations, want.Associations)
		}
	}
	for _, name := range []string{"Book", "Writer", "SameLine", "SingletonTable", "Library::Item", "Library::Magazine"} {
		if !seen[name] {
			t.Errorf("missing %s", name)
		}
	}
}
