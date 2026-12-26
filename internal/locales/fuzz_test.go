package locales_test

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/locales"
	"github.com/janstol/rails-kit/internal/testutil"
)

func FuzzNavigate(f *testing.F) {
	tree, err := locales.Load("../../testdata/config/locales")
	if err != nil {
		f.Fatal(err)
	}
	for _, scope := range []string{"", ".", "en", "en.views.users.index.title", "en.nested_section.nested_key", "en.yaml_section.greeting", "missing.views", "en.missing", "en..views", "en.time.", "en.activerecord.models.user.name", strings.Repeat("en.", 512)} {
		f.Add(scope)
	}
	f.Fuzz(func(t *testing.T, scope string) {
		if len(scope) > 4096 {
			t.Skip()
		}
		testutil.Repeat(t, func() (any, error) {
			input := cloneTree(tree)
			result, err := locales.Navigate(input, scope)
			if !reflect.DeepEqual(input, tree) {
				t.Fatal("Navigate mutated the locale tree")
			}
			return result, err
		})
	})
}

// The locale fixtures contain nested maps with scalar leaves.
func cloneTree(tree map[string]any) map[string]any {
	cloned := maps.Clone(tree)
	for key, value := range tree {
		if child, ok := value.(map[string]any); ok {
			cloned[key] = cloneTree(child)
		}
	}
	return cloned
}
