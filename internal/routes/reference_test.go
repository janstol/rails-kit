package routes_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/routes"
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

func compareReference(t *testing.T, name string, wantRails, wantStatic int) (routes.Comparison, []routes.StaticWarning) {
	t.Helper()
	static, err := routes.ParseStaticDetailed(filepath.Join(referenceDir, name+".rb"), pluralize.New(nil))
	if err != nil || len(static.SyntaxErrors) != 0 {
		t.Fatalf("static routes: %v, syntax errors: %+v", err, static.SyntaxErrors)
	}
	rails, skipped, err := routes.ParseAppTable(readReference(t, name+".txt"))
	if err != nil || len(skipped) != 0 {
		t.Fatalf("Rails table: %v, skipped: %q", err, skipped)
	}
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
	diff, warnings := compareReference(t, "routes", 7, 7)
	if !diff.Empty() || len(warnings) > 0 {
		t.Fatalf("comparison: %+v, warnings: %+v", diff, warnings)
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
