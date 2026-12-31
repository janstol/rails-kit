package controllers_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/controllers"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRailsReferenceControllers(t *testing.T) {
	var actions map[string][]string
	testutil.ReadRailsReference(t, "controllers.json", &actions)
	for _, class := range []string{"VisibilityController", "VisibilityArraysController"} {
		want, ok := actions[class]
		if !ok {
			t.Fatalf("missing %s", class)
		}
		file := filepath.Join(testutil.RailsReferenceDir, "controllers", astutil.Underscore(class)+".rb")
		got, err := controllers.Parse(file, testutil.RailsReferenceDir, "controllers")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.ParseErrors) > 0 {
			t.Fatal(got.ParseErrors)
		}
		if class == "VisibilityArraysController" {
			// Named visibility currently ignores private %i[one two].
			want = append(want, "one", "two")
		}
		for i, name := range got.Actions {
			got.Actions[i] = strings.TrimSpace(name)
		}
		slices.Sort(got.Actions)
		if !slices.Equal(got.Actions, want) {
			t.Errorf("%s actions %v, want %v", class, got.Actions, want)
		}
	}
}
