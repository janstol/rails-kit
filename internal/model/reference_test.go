package model_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRailsReferenceModels(t *testing.T) {
	var models []struct {
		Class, Superclass, Table string
		Associations             [][2]string
	}
	testutil.ReadRailsReference(t, "models.json", &models)
	if len(models) != 2 {
		t.Fatalf("got %d models, want 2", len(models))
	}
	for _, want := range models {
		file := filepath.Join(testutil.RailsReferenceDir, "models", strings.ToLower(want.Class)+".rb")
		got, err := model.Parse(file, testutil.RailsReferenceDir, "models")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.ParseErrors) != 0 {
			t.Fatalf("%s: %v", file, got.ParseErrors)
		}
		if got.ClassName != want.Class || got.ParentClass != want.Superclass || got.TableName != want.Table {
			t.Errorf("%s: got %s < %s on %q, want %s < %s on %q", file, got.ClassName, got.ParentClass, got.TableName, want.Class, want.Superclass, want.Table)
		}
		var associations [][2]string
		for _, declaration := range got.Assocs {
			macro, name, ok := strings.Cut(strings.TrimSpace(declaration), " :")
			if !ok {
				t.Fatalf("%s: unexpected association %q", file, declaration)
			}
			associations = append(associations, [2]string{macro, name})
		}
		if !slices.Equal(associations, want.Associations) {
			t.Errorf("%s: associations %v, want %v", file, associations, want.Associations)
		}
	}
}
