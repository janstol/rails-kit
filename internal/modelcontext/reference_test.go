package modelcontext_test

import (
	"path/filepath"
	"testing"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/modelcontext"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRailsReferenceTables(t *testing.T) {
	var models []struct{ Class, Table string }
	testutil.ReadRailsReference(t, "models.json", &models)
	tables := map[string]string{}
	for _, m := range models {
		tables[m.Class] = m.Table
	}
	cfg := config.Defaults()
	cfg.ModelsPath = "models"
	for _, class := range []string{"SingletonTable", "Library::Item", "Library::Magazine"} {
		name := astutil.Underscore(class)
		file := filepath.Join(testutil.RailsReferenceDir, cfg.ModelsPath, name+".rb")
		s, err := model.Parse(file, testutil.RailsReferenceDir, cfg.ModelsPath)
		if err != nil {
			t.Fatal(err)
		}
		walk := func(visit func(model.Parent) bool) (*model.Unresolved, error) {
			_, u, err := model.WalkParents(file, testutil.RailsReferenceDir, cfg, visit)
			return u, err
		}
		hasTable := func(name string) bool { return name == "items" || name == "legacy_rows" }
		got, err := modelcontext.ResolveTable(name, s, hasTable, pluralize.New(nil), walk)
		if class == "SingletonTable" {
			if tables[class] != "legacy_rows" || !s.TableNameDynamic || err == nil || got.Name != "" {
				t.Errorf("%s: Rails %q, dynamic %t, table %+v, error %v", class, tables[class], s.TableNameDynamic, got, err)
			}
			continue
		}
		source := modelcontext.SourceClassName
		if class == "Library::Magazine" {
			source = modelcontext.SourceParentModel
		}
		if err != nil || got.Name != tables[class] || got.Source != source {
			t.Errorf("%s: %+v, error %v, want %s from %s", class, got, err, tables[class], source)
		}
	}
}
