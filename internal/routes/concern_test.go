package routes_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

const (
	archiveConcern = "concern :listing do\n      get \"archive\", to: \"posts#archive\"\n    end"
	showConcern    = "concern :listing do\n      get \":id\", to: \"posts#show\"\n    end"
)

// conditionalListing defines the concern in both branches of a condition. open and middle are its keywords.
func conditionalListing(open, middle, first, second string) string {
	return "Rails.application.routes.draw do\n  " + open + "\n    " + first + "\n  " + middle + "\n    " + second + "\n  end\n  concerns :listing\n  get \"search\", to: \"posts#search\"\nend\n"
}

func TestConditionalConcernDefinitions(t *testing.T) {
	archive, show, search := "GET /archive posts#archive", "GET /:id posts#show", "GET /search posts#search config/routes.rb:12"
	for _, condition := range []struct{ name, open, middle string }{
		{"if", "if feature_enabled?", "else"},
		{"unless", "unless feature_enabled?", "else"},
		{"elsif", "if feature_enabled?", "elsif other?"},
		{"case when", "case mode when 1", "else"},
		{"case when without else", "case mode when 1", "when 2"},
		{"case in", "case mode; in 1", "else"},
		{"case in without else", "case mode; in 1", "in 2"},
	} {
		for _, order := range []struct {
			name, first, second string
			want                []string
		}{
			{"archive first", archiveConcern, showConcern, []string{archive + " config/routes.rb:4", show + " config/routes.rb:8", search}},
			{"show first", showConcern, archiveConcern, []string{show + " config/routes.rb:4", archive + " config/routes.rb:8", search}},
		} {
			t.Run(condition.name+" "+order.name, func(t *testing.T) {
				root := t.TempDir()
				path := filepath.Join(root, "config", "routes.rb")
				testutil.WriteFile(t, path, conditionalListing(condition.open, condition.middle, order.first, order.second))
				plain, err := routes.ParseStaticDetailed(path, pluralize.New(nil))
				if err != nil {
					t.Fatal(err)
				}
				located, err := routes.ParseStaticWithLocations(path, root, pluralize.New(nil))
				if err != nil {
					t.Fatal(err)
				}
				matched, err := routes.ParseStaticForShadowing(path, root, pluralize.New(nil))
				if err != nil {
					t.Fatal(err)
				}
				for i, result := range []routes.StaticResult{plain, located, matched} {
					var got []string
					for _, e := range result.Entries {
						row := fmt.Sprintf("%s %s %s", e.Verb, e.URIPattern, e.ControllerAction)
						if e.Location != nil {
							row += fmt.Sprintf(" %s:%d", e.Location.Path, e.Location.StartLine)
						}
						got = append(got, row)
					}
					want := slices.Clone(order.want)
					if i == 0 {
						for j := range want {
							want[j], _, _ = strings.Cut(want[j], " config/")
						}
					}
					if !slices.Equal(got, want) || len(result.Warnings) > 0 || len(result.SyntaxErrors) > 0 {
						t.Errorf("got  %q\nwant %q\nwarnings %+v, syntax errors %+v", got, want, result.Warnings, result.SyntaxErrors)
					}
				}
				report, err := routes.FindShadowed(matched.Entries)
				if err != nil || len(report.Shadowed) != 1 {
					t.Fatalf("%+v, %v", report, err)
				}
				if s := report.Shadowed[0]; s.Definite || s.Earlier.URIPattern != "/:id" || s.Later.URIPattern != "/search" || !slices.Equal(s.Reasons, []string{routes.ReasonCondition}) {
					t.Errorf("finding %+v", s)
				}
			})
		}
	}
}

// Each concern in the bodies has one route that names it. The bodies use `def_x(path)` for the definition of :x.
func TestConcernDefinitionsOnEachPath(t *testing.T) {
	expand := func(body string) string {
		for _, name := range []string{"x", "y"} {
			for _, path := range []string{"a", "b", "c", ":id"} {
				body = strings.ReplaceAll(body, fmt.Sprintf("def_%s(%s)", name, path), fmt.Sprintf("concern(:%s) do\n get %q, to: \"p#%s\"\nend", name, path, name))
			}
		}
		return body
	}
	for _, tc := range []struct {
		name, body string
		rows       []string
		shadowed   []string
	}{
		{"one branch without else", "def_x(:id)\nif A\n def_x(a)\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"a", ":id", "z"}, []string{"GET /z < /:id ? condition"}},
		{"case without a matching branch", "def_x(:id)\ncase A\nwhen 1\n def_x(a)\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"a", ":id", "z"}, []string{"GET /z < /:id ? condition"}},
		{"case in always matches", "def_x(:id)\ncase A\nin 1\n def_x(a)\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"a", "z"}, nil},
		{"both branches", "def_x(:id)\nif A\n def_x(a)\nelse\n def_x(b)\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"a", "b", "z"}, nil},
		{"replaced afterwards", "if A\n def_x(:id)\nelse\n def_x(a)\nend\ndef_x(b)\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"b", "z"}, nil},
		{"last definition in a branch", "if A\n def_x(:id)\n def_x(a)\nelse\n def_x(:id)\n def_x(b)\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"a", "b", "z"}, nil},
		{"used in the other branch", "def_x(:id)\nif A\n def_x(a)\n concerns :x\nelse\n concerns :x\nend\nget :z, to: \"p#z\"",
			[]string{"a", ":id", "z"}, []string{"GET /z < /:id ? condition"}},
		{"used before the definition", "def_x(:id)\nif A\n concerns :x\n def_x(a)\n concerns :x\nend",
			[]string{":id", "a"}, []string{"GET /a < /:id"}},
		{"unrelated conditions", "def_x(:id)\nif A\n def_y(a)\nend\ncase B\nwhen 1 then get :b, to: \"p#b\"\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"b", ":id", "z"}, []string{"GET /z < /:id"}},
		{"nested", "def_x(:id)\nif A\n if B\n  def_x(a)\n end\nelse\n def_x(b)\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{"a", ":id", "b", "z"}, []string{"GET /z < /:id ? condition"}},
		// The first definition remains on two paths but is listed once.
		{"several unchanged branches", "def_x(:id)\ncase A\nwhen 1\nwhen 2\n def_x(a)\nelse\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{":id", "a", "z"}, []string{"GET /z < /:id ? condition"}},
		{"unchanged on paths of different depth", "def_x(:id)\nif A\nelsif B\n def_x(a)\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{":id", "a", "z"}, []string{"GET /z < /:id ? condition"}},
		{"independent conditions", "if A\n def_x(a)\nelse\n def_x(:id)\nend\nif B\n def_x(b)\nend\nconcerns :x",
			[]string{"b", "a", ":id"}, nil},

		// Use under a condition
		{"only the possible definition", "if A\n def_x(:id)\n def_y(a)\nelse\n def_x(b)\n def_y(c)\nend\nconcern :outer do\n concerns :x, :y\nend\nconcerns :outer",
			[]string{":id", "b", "a", "c"}, []string{"GET /a < /:id"}},
		{"nested concern follows the outer one", "if A\n def_x(a)\n concern(:outer) do\n  concerns :x\n end\nelse\n def_x(b)\n concern(:outer) do\n  concerns :x\n  get :z, to: \"p#z\"\n end\nend\nconcerns :outer",
			[]string{"a", "b", "z"}, nil},
		{"same branch stays certain", "if A\n concern(:x) do\n  get \":id\", to: \"p#x\"\n  get :z, to: \"p#z\"\n end\nend\nconcerns :x",
			[]string{":id", "z"}, []string{"GET /z < /:id"}},
		{"used twice", "if A\n def_x(a)\nelse\n def_x(b)\nend\nconcerns :x\nconcerns :x",
			[]string{"a", "b", "a", "b"}, []string{"GET /a < /a", "GET /b < /b"}},
		{"certain route after a possible one", "if A\n def_x(:id)\nend\nconcerns :x\nget \"*path\", to: \"p#all\"\nget :z, to: \"p#z\"",
			[]string{":id", "*path", "z"}, []string{"GET /z < /*path"}},
		{"defined on all paths of an outer condition", "if A\n def_x(:id)\nelse\nend\nif B\n concerns :x\n get :z, to: \"p#z\"\nend",
			[]string{":id", "z"}, []string{"GET /z < /:id ? condition"}},

		// One definition that runs in both branches
		{"same definition in both branches", "concern :defs do\n def_y(:id)\nend\nif A\n concerns :defs\nelse\n concerns :defs\nend\nconcerns :y\nget :z, to: \"p#z\"",
			[]string{":id", "z"}, []string{"GET /z < /:id"}},
		{"definition that uses itself under a condition", "concern :x do\n concern :y do\n  get :a, to: \"p#y\"\n  concerns :x if A\n end\nend\nconcerns :x\n" + strings.Repeat("concerns :y\n", 20),
			slices.Repeat([]string{"a"}, 20), slices.Repeat([]string{"GET /a < /a"}, 19)},
		{"concern used by both definitions", "def_y(:id)\nif A\n concern(:x) do\n  concerns :y\n end\nelse\n concern(:x) do\n  concerns :y\n end\nend\nconcerns :x\nget :z, to: \"p#z\"",
			[]string{":id", ":id", "z"}, []string{"GET /z < /:id ? condition"}},

		// Definitions in the bodies of concerns
		{"defined by a concern", "def_y(:id)\nif A\n concern(:x) do\n  def_y(a)\n end\nelse\n concern(:x) do\n  get :b, to: \"p#b\"\n end\nend\nconcerns :x\nconcerns :y\nget :z, to: \"p#z\"",
			[]string{"b", "a", ":id", "z"}, []string{"GET /z < /:id ? condition"}},
		{"defined by a concern that may be missing", "def_y(:id)\nif A\n concern(:x) do\n  def_y(a)\n end\nend\nconcerns :x\nconcerns :y",
			[]string{"a", ":id"}, nil},
		{"defined by a concern in a constraints block", "if A\n concern(:x) do\n  def_y(:id)\n end\nelse\n concern(:x) do\n  def_y(:id)\n  concerns :y\n end\nend\nauthenticated :user do\n concerns :x\n if B\n  concerns :y\n end\nend\nconcerns :y\nconcerns :y",
			[]string{":id", ":id", ":id", ":id", ":id", ":id", ":id"},
			[]string{"GET /:id < /:id", "GET /:id < /:id ? condition", "GET /:id < /:id ? condition", "GET /:id < /:id", "GET /:id < /:id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := expand(tc.body)
			rows, warnings := parseStaticRows(t, body)
			var got []string
			for _, row := range rows {
				_, path, _ := strings.Cut(row, "GET /")
				got = append(got, strings.Fields(path)[0])
			}
			if !slices.Equal(got, tc.rows) || len(warnings) > 0 {
				t.Errorf("rows %q, want %q, warnings %+v", got, tc.rows, warnings)
			}
			if got := findShadowed(t, body); !slices.Equal(got, tc.shadowed) {
				t.Errorf("shadowed %q\nwant     %q", got, tc.shadowed)
			}
		})
	}
}

func TestConditionalConcernInResources(t *testing.T) {
	// Both definitions can have the same helper name, but routes after them cannot.
	assertStaticRows(t, `if A
  concern(:listed) do
    get :recent, on: :collection
  end
else
  concern(:listed) do
    get :recent, on: :collection, to: "other#recent"
  end
end
resources :posts, only: :show, concerns: :listed do
  get :recent, on: :collection, to: "late#recent" if B
end
resources :books, only: :show, concerns: [:listed]
get "recent/books", to: "x#y"`,
		"post GET /posts/:id posts#show",
		"GET /posts/recent posts#recent",
		"GET /posts/recent other#recent",
		"recent_posts GET /posts/recent late#recent",
		"book GET /books/:id books#show",
		"recent_books GET /books/recent books#recent",
		"recent_books GET /books/recent other#recent",
		"GET /recent/books x#y",
	)
	body := "if A\n concern(:listed) do\n  get :recent, on: :collection\n end\nend\nresources :books, only: :show, concerns: :listed\nget \"books/recent\", to: \"x#y\""
	// The concern comes before the resource's own route, which hides only the last one.
	if got, want := findShadowed(t, body), []string{"GET /books/recent < /books/:id"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestConcernFileDrawnInBothBranches(t *testing.T) {
	report, err := routes.FindShadowed(parseForShadowing(t, map[string]string{
		"routes.rb":        "if A\n draw :shared\nelse\n draw :shared\nend\nconcerns :x\nget :z, to: \"p#z\"\n",
		"routes/shared.rb": "concern(:x) do\n get \":id\", to: \"p#x\"\nend\n",
	}))
	if err != nil || report.Checked != 2 || report.Definite() != 1 {
		t.Errorf("%+v, %v", report, err)
	}
}

// Above the limit of paths, contradictions between conditions can be missed. This must never make a finding certain.
func TestConcernWithTooManyPaths(t *testing.T) {
	// Only the first definition of :x redefines :y, so no combination of branches has two routes for /c.
	var body strings.Builder
	body.WriteString("concern(:x) do\n get :c, to: \"p#base\"\nend\nconcern(:y) do\n get :d, to: \"p#y\"\nend\n")
	for i := range 6 {
		redefined := ""
		if i == 0 {
			redefined = " concern(:y) do\n  get :e, to: \"p#e\"\n end\n"
		}
		fmt.Fprintf(&body, "if A\nelsif B\nconcern(:x) do\n get :x%d, to: \"p#x\"\n%send\nconcern(:y) do\n get :c, to: \"p#y%d\"\nend\nend\n", i, redefined, i)
	}
	for _, found := range findShadowed(t, body.String()+"concerns :x\nconcerns :y") {
		if !strings.Contains(found, "?") {
			t.Errorf("certain: %s", found)
		}
	}

	// The alternatives still exclude each other, so the only findings are between the two uses of the same one.
	body.Reset()
	body.WriteString("concern(:x) do\n get \":id\", to: \"p#base\"\nend\n")
	want := []string{"GET /:id < /:id ? condition"}
	for i := range 6 {
		fmt.Fprintf(&body, "if A\nelsif B\nconcern(:x) do\n get :x%d, to: \"p#x\"\nend\nend\n", i)
		want = append(want, fmt.Sprintf("GET /x%[1]d < /x%[1]d", i))
	}
	got := findShadowed(t, body.String()+"concerns :x\nconcerns :x")
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestConditionalConcernInDrawnFiles(t *testing.T) {
	entries := parseForShadowing(t, map[string]string{
		"routes.rb":       "Rails.application.routes.draw do\n  concern(:x) do\n    get \":id\", to: \"p#first\"\n  end\n  draw :extra if A\n  concerns :x\n  get :z, to: \"p#z\"\nend\n",
		"routes/extra.rb": "concern(:x) do\n  get :a, to: \"p#extra\"\nend\n",
	})
	var got []string
	for _, e := range entries {
		got = append(got, fmt.Sprintf("%s %s:%d", e.ControllerAction, e.Location.Path, e.Location.StartLine))
	}
	if want := []string{"p#extra config/routes/extra.rb:2", "p#first config/routes.rb:3", "p#z config/routes.rb:7"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	report, err := routes.FindShadowed(entries)
	if err != nil || len(report.Shadowed) != 1 || report.Shadowed[0].Definite {
		t.Errorf("%+v, %v", report, err)
	}
}

func TestConditionalConcernWarnings(t *testing.T) {
	const good = "concern(:x) do\n get :a, to: \"p#a\"\nend"
	for _, tc := range []struct {
		name, body string
		rows       int
		warnings   []string
	}{
		{"not defined in one branch", "if A\n" + good + "\nend\nconcerns :x", 1, nil},
		{"not defined in this branch", "if A\n" + good + "\nelse\nconcerns :x\nend", 0, []string{"6: route concern was not found: x"}},
		{"never defined", "if A\nend\nconcerns :x", 0, []string{"3: route concern was not found: x"}},
		{"unsupported in one branch", "if A\n" + good + "\nelse\nconcern :x, Callable\nend\nconcerns :x", 1, []string{"6: callable or dynamic route concern is not modeled: x"}},
		{"unsupported replaces", good + "\nif A\nconcern :x, Callable\nelse\nconcern :x, Callable\nend\nconcerns :x", 0,
			[]string{"5: callable or dynamic route concern is not modeled: x", "7: callable or dynamic route concern is not modeled: x"}},
		{"recursive in one branch", "if A\nconcern(:x) do\nconcerns :x\nend\nelse\n" + good + "\nend\nconcerns :x", 1, []string{"3: cyclic route concern was skipped: x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "routes.rb")
			testutil.WriteFile(t, path, tc.body)
			result, err := routes.ParseStaticDetailed(path, pluralize.New(nil))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, w := range result.Warnings {
				got = append(got, fmt.Sprintf("%d: %s", w.Line, w.Message))
			}
			if len(result.Entries) != tc.rows || !slices.Equal(got, tc.warnings) {
				t.Errorf("rows %+v, warnings %q", result.Entries, got)
			}
		})
	}
}

// A definition that stays in place on two paths of each condition has 2^n paths.
func TestConcernUnchangedByManyConditions(t *testing.T) {
	const definition = "concern(:x) do\n get %q, to: \"p#a\"\nend\n"
	body := fmt.Sprintf(definition, ":id") + strings.Repeat("if A\nelsif B\n"+fmt.Sprintf(definition, "a")+"end\n", 60) + "concerns :x\nget :z, to: \"p#z\"\nget \"*path\", to: \"p#all\"\nget :last, to: \"p#last\""
	rows, _ := parseStaticRows(t, body)
	if len(rows) != 1+60+3 {
		t.Errorf("%d rows", len(rows))
	}
	// Later definitions have fewer paths and exclude each other.
	got := findShadowed(t, body)
	if !slices.Contains(got, "GET /z < /:id ? condition") || !slices.Contains(got, "GET /last < /*path") {
		t.Errorf("shadowed %q", got)
	}
}
