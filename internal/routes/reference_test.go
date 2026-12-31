package routes_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

const referenceDir = "../../testdata/rails_reference"

func readReference(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(referenceDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func referenceEntries(t *testing.T, name string) (routes.StaticResult, []routes.RouteEntry) {
	t.Helper()
	static, err := routes.ParseStaticDetailed(filepath.Join(referenceDir, name+".rb"), pluralize.New(nil))
	if err != nil || len(static.SyntaxErrors) != 0 {
		t.Fatalf("static routes: %v, syntax errors: %+v", err, static.SyntaxErrors)
	}
	rails, skipped, err := routes.ParseAppTable(readReference(t, name+".txt"))
	if err != nil || len(skipped) != 0 {
		t.Fatalf("Rails table: %v, skipped: %q", err, skipped)
	}
	return static, rails
}

func compareReference(t *testing.T, name string, wantRails, wantStatic int) (routes.Comparison, []routes.StaticWarning) {
	t.Helper()
	static, rails := referenceEntries(t, name)
	// Compare deduplicates routes. Count each verb before normalization to catch repeated rows.
	count := func(rows []routes.RouteEntry) int {
		n := 0
		for _, row := range rows {
			n += 1 + strings.Count(row.Verb, "|")
		}
		return n
	}
	if count(rails) != wantRails || count(static.Entries) != wantStatic {
		t.Errorf("endpoint counts: Rails %d, want %d, static %d, want %d", count(rails), wantRails, count(static.Entries), wantStatic)
	}
	diff, err := routes.Compare(static.Entries, rails)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Matching != wantRails || len(diff.FrameworkRoutes) > 0 || len(diff.OnlyInRails) > 0 || len(diff.TargetDifferences) > 0 || len(diff.HelperDifferences) > 0 {
		t.Fatalf("unexpected Rails comparison: %+v", diff)
	}
	return diff, static.Warnings
}

func TestRailsReferenceRoutes(t *testing.T) {
	diff, warnings := compareReference(t, "routes", 8, 8)
	if !diff.Empty() || len(warnings) > 0 {
		t.Fatalf("comparison: %+v, warnings: %+v", diff, warnings)
	}
	// Compare ignores constraints.
	static, rails := referenceEntries(t, "routes")
	for _, rows := range [][]routes.RouteEntry{static.Entries, rails} {
		if !slices.ContainsFunc(rows, func(r routes.RouteEntry) bool { return r.ControllerAction == `issues#show {number: /\d+/}` }) {
			t.Errorf("direct constraint missing in %+v", rows)
		}
	}
}

func TestRailsReferenceDynamicOnly(t *testing.T) {
	diff, warnings := compareReference(t, "limited", 1, 8)
	var got strings.Builder
	for _, w := range warnings {
		fmt.Fprintf(&got, "%s:%d %s\n", filepath.Base(w.Path), w.Line, w.Message)
	}
	for _, r := range diff.OnlyInStatic {
		fmt.Fprintf(&got, "%s %s %s %q\n", r.Verb, r.URIPattern, r.ControllerAction, r.Prefix)
	}
	if want := readReference(t, "limited.expected"); got.String() != want {
		t.Errorf("dynamic only limitation changed\ngot:\n%s\nwant:\n%s", got.String(), want)
	}
}

func TestRailsReferencePrecedence(t *testing.T) {
	static, rails := referenceEntries(t, "precedence")
	diff, err := routes.Compare(static.Entries, rails)
	if err != nil || !diff.Empty() || len(static.Warnings) > 0 {
		t.Fatalf("comparison %+v, warnings %+v, error %v", diff, static.Warnings, err)
	}
	targets := func(rows []routes.RouteEntry) []string {
		var names []string
		for _, row := range rows {
			names = append(names, row.ControllerAction)
		}
		return names
	}
	want := []string{"books#featured", "books#recent", "books#show", "books#archive", "books#number {id: /\\d+/}", "books#slug", "pages#fallback", "pages#about"}
	if got := targets(rails); !slices.Equal(got, want) {
		t.Errorf("Rails order %v, want %v", got, want)
	}
	// Static display lists resource actions before routes in the block.
	want[1], want[2] = want[2], want[1]
	if got := targets(static.Entries); !slices.Equal(got, want) {
		t.Errorf("static order %v, want %v", got, want)
	}

	var matches map[string]map[string]string
	testutil.ReadRailsReference(t, "precedence.json", &matches)
	expected := map[string]map[string]string{
		"/books/featured": {"controller": "books", "action": "featured"},
		"/books/recent":   {"controller": "books", "action": "recent"},
		"/books/archive":  {"controller": "books", "action": "show", "id": "archive"},
		"/lookup/42":      {"controller": "books", "action": "number", "id": "42"},
		"/lookup/example": {"controller": "books", "action": "slug", "slug": "example"},
		"/pages/about":    {"controller": "pages", "action": "fallback", "path": "about"},
	}
	if !reflect.DeepEqual(matches, expected) {
		t.Errorf("Rails recognition %v, want %v", matches, expected)
	}
}
