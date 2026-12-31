package routes_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

func parseForShadowing(t testing.TB, files map[string]string) []routes.RouteEntry {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, "config", name), content)
	}
	result, err := routes.ParseStaticForShadowing(filepath.Join(root, "config", "routes.rb"), root, pluralize.New(nil))
	if err != nil || len(result.SyntaxErrors) > 0 {
		t.Fatalf("error %v, syntax errors %+v", err, result.SyntaxErrors)
	}
	return result.Entries
}

// findShadowed returns each finding as "GET /later < /earlier", with the reasons if it is uncertain.
func findShadowed(t testing.TB, body string) []string {
	t.Helper()
	report, err := routes.FindShadowed(parseForShadowing(t, map[string]string{"routes.rb": "Rails.application.routes.draw do\n" + body + "\nend\n"}))
	if err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for _, s := range report.Shadowed {
		if s.Definite != (len(s.Reasons) == 0) || s.Reasons == nil || s.Earlier.Location == nil || s.Later.Location == nil {
			t.Errorf("inconsistent finding %+v", s)
		}
		text := strings.TrimSpace(fmt.Sprintf("%s %s < %s", s.Verb, s.Later.URIPattern, s.Earlier.URIPattern))
		if !s.Definite {
			text += " ? " + strings.Join(s.Reasons, ",")
		}
		found = append(found, text)
	}
	return found
}

func TestShadowedRegistrationOrder(t *testing.T) {
	const own = "/books/:id"
	for _, tc := range []struct {
		name, body, nested string
		want               []string
	}{
		{"collection route in the block", "resources :books, only: :show do\n get :recent, on: :collection\nend", "/books/recent", nil},
		{"concern", "concern :listed do\n get :recent, on: :collection\nend\nresources :books, only: :show, concerns: :listed", "/books/recent", nil},
		{"nested resource", "resources :books, only: :show do\n collection do\n resources :tags, only: :index\n end\nend", "/books/tags", nil},
		{"after the resource", "resources :books, only: :show\nget \"/books/recent\", to: \"books#recent\"", "/books/recent", []string{"GET /books/recent < /books/:id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := findShadowed(t, tc.body); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			// The displayed order lists the resource's own route first in all cases.
			var paths []string
			for _, e := range parseForShadowing(t, map[string]string{"routes.rb": tc.body}) {
				paths = append(paths, e.URIPattern)
			}
			if !slices.Equal(paths, []string{own, tc.nested}) {
				t.Errorf("displayed order %q", paths)
			}
		})
	}
	if got := findShadowed(t, "resources :users\nresource :profile\nnamespace(:admin) { resources :users }"); len(got) > 0 {
		t.Errorf("plain resources: %q", got)
	}
}

func TestShadowedAcrossDrawFiles(t *testing.T) {
	entries := parseForShadowing(t, map[string]string{
		"routes.rb":       "Rails.application.routes.draw do\n  draw :pages\n  draw :admin\nend\n",
		"routes/pages.rb": "get \"/:page/users\", to: \"pages#users\"\n",
		"routes/admin.rb": "\nget \"/admin/users\", to: \"admin#users\"\n",
	})
	report, err := routes.FindShadowed(entries)
	if err != nil || len(report.Shadowed) != 1 || !report.Shadowed[0].Definite {
		t.Fatalf("%+v, %v", report, err)
	}
	s := report.Shadowed[0]
	if s.Earlier.Location.Path != "config/routes/pages.rb" || s.Earlier.Location.StartLine != 1 || s.Later.Location.Path != "config/routes/admin.rb" || s.Later.Location.StartLine != 2 {
		t.Errorf("locations %+v and %+v", s.Earlier.Location, s.Later.Location)
	}
}

func TestShadowedMatching(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"parameter before literal", `get "/a/:id", to: "a#b"
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/:id"}},
		{"literal before parameter", `get "/a/new", to: "a#c"
			get "/a/:id", to: "a#b"`, nil},
		{"same route twice", `get "/a", to: "a#b"
			get "/a", to: "a#b"`, []string{"GET /a < /a"}},
		{"first definite route", `get "/:x/new", to: "a#b", constraints: Admin
			get "/:x/new", to: "a#c"
			get "/a/:id", to: "a#d"
			get "/a/new", to: "a#e"`, []string{"GET /:x/new < /:x/new ? condition", "GET /a/new < /:x/new"}},

		// Verbs
		{"disjoint verbs", `get "/a", to: "a#b"
			post "/a", to: "a#c"`, nil},
		{"shared verb", `match "/a", to: "a#b", via: [:get, :post]
			match "/a", to: "a#c", via: [:post, :put]`, []string{"POST /a < /a"}},
		{"any verb first", `match "/a", to: "a#b", via: :all
			post "/a", to: "a#c"`, []string{"POST /a < /a"}},
		{"any verb last", `get "/a", to: "a#b"
			match "/a", to: "a#c", via: :all`, []string{"GET /a < /a"}},
		{"any verb twice", `get "/a", to: "a#b"
			match "/a", to: "a#c", via: :all
			match "/a", to: "a#d", via: :all`, []string{"GET /a < /a", "/a < /a"}},
		{"explicit HEAD", `get "/a", to: "a#b"
			match "/a", to: "a#c", via: :all
			match "/a", to: "a#d", via: :head`, []string{"GET /a < /a"}},

		// Constraints
		{"constraint excludes literal", `get "/a/:id", to: "a#b", constraints: { id: /\d+/ }
			get "/a/new", to: "a#c"`, nil},
		{"constraint matches literal", `get "/a/:id", to: "a#b", id: /\d+/
			get "/a/42", to: "a#c"`, []string{"GET /a/42 < /a/:id"}},
		{"equal constraints", `get "/a/:id", to: "a#b", id: /\d+/
			get "/a/:key", to: "a#c", constraints: { key: /\d+/ }`, []string{"GET /a/:key < /a/:id"}},
		{"equal constraints Go cannot evaluate", `get "/a/:id", to: "a#b", id: /\h+/
			get "/a/:id", to: "a#c", id: /\h+/`, []string{"GET /a/:id < /a/:id"}},
		{"numeric before free", `get "/a/:id", to: "a#b", id: /\d+/
			get "/a/:slug", to: "a#c"`, nil},
		{"free before numeric", `get "/a/:slug", to: "a#b"
			get "/a/:id", to: "a#c", id: /\d+/`, []string{"GET /a/:id < /a/:slug ? constraint"}},
		{"glob before numeric", `get "/a/*path", to: "a#b"
			get "/a/:id", to: "a#c", id: /\d+/`, []string{"GET /a/:id < /a/*path"}},
		{"wide constraint", `get "/a/:id", to: "a#b", id: /[^\/]+/
			get "/a/:slug", to: "a#c"`, []string{"GET /a/:slug < /a/:id ? constraint"}},
		{"constant", `get "/a/:id", to: "a#b", id: UUID
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/:id ? constraint"}},
		{"class intersection", `get "/a/:id", to: "a#b", id: /[a-z&&[^n]]+/
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/:id ? constraint"}},
		{"nested class", `get "/a/:id", to: "a#b", id: /[a-c[x-z]]+/
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/:id ? constraint"}},
		{"ignore case", `get "/a/:id", to: "a#b", id: /NEW|OLD/i
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/:id"}},
		{"on resources", `resources :a, only: :show, constraints: { id: /\d+/ }
			get "/a/new", to: "a#c"
			get "/a/7", to: "a#d"`, []string{"GET /a/7 < /a/:id"}},
		{"on a parent resource", `resources :a, only: [], id: /\d+/ do
			 get :b
			end
			get "/a/x/b", to: "a#c"
			get "/a/7/b", to: "a#d"`, []string{"GET /a/7/b < /a/:a_id/b"}},
		{"in the block of a parent resource", `resources :a, only: [] do
			 constraints(id: /\d+/) do
			  get :b
			 end
			end
			resources :c, only: [] do
			 scope(constraints: { id: /\d+/ }) do
			  get :b
			 end
			end
			get "/a/x/b", to: "a#c"
			get "/a/7/b", to: "a#d"
			get "/c/x/b", to: "a#c"
			get "/c/7/b", to: "a#d"`, []string{"GET /a/7/b < /a/:a_id/b", "GET /c/7/b < /c/:c_id/b"}},
		{"direct option of a scope in the block of a parent resource", `resources :a, only: [] do
			 constraints(id: /\d+/) do
			  get :b
			 end
			 scope(id: /\d+/) do
			  get :b
			 end
			end`, []string{}},
		{"several parameters with the constraint of one", `get "/a/:id", to: "a#b", id: /\d+/
			get "/a/:x.:y.:z", to: "a#c", x: /\d+/, y: /\d+/, z: /\d+/`, nil},
		{"globs with equal constraints", `get "/a/*x", to: "a#b", x: /[a-z\/]+/
			get "/a/*y", to: "a#c", y: /[a-z\/]+/
			get "/a/*y/:z", to: "a#c", y: /[a-z\/]+/, z: /[a-z\/]+/`, []string{"GET /a/*y < /a/*x"}},

		{"block constraint on a glob", `scope constraints: { x: /[a-z]+/ } do
			 get "/a/:x", to: "a#b", anchor: false
			 get "/a/*x", to: "a#c"
			 get "/b/*x", to: "a#d", format: false
			end
			get "/a/7", to: "a#e"
			get "/b/7", to: "a#f"`, []string{"GET /a/7 < /a/*x"}},

		// Overrides
		{"request constraint replaced in the block", `constraints subdomain: "api" do
			 get "/a", to: "a#b"
			 get "/a", to: "a#c", constraints: { subdomain: "www" }
			 get "/a", to: "a#d"
			end`, []string{"GET /a < /a ? condition", "GET /a < /a"}},
		{"object replaced in the block", `constraints Admin do
			 get "/a", to: "a#b"
			 get "/a", to: "a#c", constraints: Other
			 get "/a", to: "a#d", constraints: { id: /a/ }
			end`, []string{"GET /a < /a ? condition", "GET /a < /a"}},
		{"object replaced by a mount", `constraints Admin do
			 match "/*path", to: "a#b", via: :all
			 mount Engine => "/a", constraints: Other
			end`, []string{"/a < /*path ? condition"}},
		{"if is not replaced", `if x
			 get "/a", to: "a#b"
			 get "/a", to: "a#c", constraints: Other
			end`, []string{"GET /a < /a"}},
		{"format replaced in the block", `scope format: "json" do
			 get "/a", to: "a#b"
			 get "/a", to: "a#c", format: "xml"
			end`, []string{"GET /a < /a ? partial"}},
		{"direct option of a scope before an inner constraint", `scope id: /[a-z]+/ do
			 scope constraints: { id: /\d+/ } do
			  get "/a/:id", to: "a#b"
			 end
			end
			get "/a/7", to: "a#c"
			get "/a/x", to: "a#d"`, []string{"GET /a/x < /a/:id"}},
		{"constraint on the format before the format", `scope constraints: { format: /json/ } do
			 get "/a", to: "a#b", format: /xml/
			end
			get "/a.xml", to: "a#c", format: false
			get "/a.json", to: "a#d", format: false`, []string{"GET /a.json < /a"}},
		{"on a scope", `scope constraints: { id: /\d+/ } do
			 get "/a/:id", to: "a#b"
			 get "/a/new", to: "a#c"
			end`, nil},
		{"constraints block with a pattern", `constraints(id: /\d+/) do
			 get "/a/:id", to: "a#b"
			end
			get "/a/new", to: "a#c"`, nil},
		{"constraints block with a hash in parentheses", `constraints ({ id: /\d+/ }) do
			 get "/a/:id", to: "a#b"
			 get "/a/new", to: "a#c"
			end`, nil},
		{"constraints block with a splat", `constraints(**rules) do
			 get "/a/:id", to: "a#b"
			 get "/a/new", to: "a#c"
			end`, []string{"GET /a/new < /a/:id ? unsupported_option"}},
		{"unused id constraint", `resources :a, only: :index, constraints: { id: /\d+/ }
			get "/a", to: "a#c"`, []string{"GET /a < /a"}},

		// Globs
		{"glob over one segment", `get "/a/*path", to: "a#b"
			get "/a/x", to: "a#c"`, []string{"GET /a/x < /a/*path"}},
		{"glob over several segments", `get "/a/*path", to: "a#b"
			get "/a/x/:id/y.z.w", to: "a#c"`, []string{"GET /a/x/:id/y.z.w < /a/*path"}},
		{"glob needs a value", `get "/a/*path", to: "a#b"
			get "/a", to: "a#c"`, nil},
		{"parameter before glob", `get "/a/:id", to: "a#b"
			get "/a/*path", to: "a#c"`, nil},
		{"parameter and glob before glob", `get "/:a/*b", to: "a#b"
			get "/*path", to: "a#c"`, nil},

		// Optional segments
		{"optional locale first", `scope "(:locale)" do
			 get "/a", to: "a#b"
			end
			get "/a", to: "a#c"
			get "/en/a", to: "a#d"`, []string{"GET /a < /(:locale)/a", "GET /en/a < /(:locale)/a"}},
		{"optional locale last", `get "/a", to: "a#c"
			get "(/:locale)/a", to: "a#b"`, []string{"GET /(/:locale)/a < /a ? partial"}},
		{"optional locale root", `scope "(:locale)" do
			 root "a#b"
			end
			root to: "a#c"`, []string{"GET / < /(:locale)/"}},
		{"format takes the extension", `get "/a/:id", to: "a#b"
			get "/a/b.c.d", to: "a#d"
			get "/a/x.:ext", to: "a#c"`, []string{"GET /a/x.:ext < /a/:id ? partial"}},
		{"extension of the later route", `get "/a/:id", to: "a#b"
			get "/a/b.c", to: "a#c"
			get "/a/d.e", to: "a#c", format: false`, []string{"GET /a/b.c < /a/:id ? partial", "GET /a/d.e < /a/:id"}},
		{"without a format", `get "/a/:id", to: "a#b", format: false
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/:id ? partial"}},
		{"required format", `get "/a/:id", to: "a#b", format: true
			get "/a/new", to: "a#c", format: false`, nil},
		{"given format", `get "/a", to: "a#b", format: "json"
			get "/a", to: "a#c"
			get "/a.json", to: "a#d", format: false`, []string{"GET /a < /a ? partial", "GET /a.json < /a"}},

		// Conditions
		{"constraints block", `constraints Admin do
			 get "/a", to: "a#b"
			 get "/a", to: "a#c"
			end
			get "/a", to: "a#d"`, []string{"GET /a < /a", "GET /a < /a ? condition"}},
		{"subdomain", `constraints subdomain: "api" do
			 get "/a", to: "a#b"
			end
			get "/a", to: "a#c"`, []string{"GET /a < /a ? condition"}},
		{"authenticated root", `authenticated :user do
			 root "a#b", as: :user_root
			end
			root "a#c"`, []string{"GET / < / ? condition"}},
		{"defaults", `defaults format: :json do
			 get "/a", to: "a#b"
			end
			get "/a", to: "a#c"`, []string{"GET /a < /a"}},
		{"if", `get "/a", to: "a#b" if Rails.env.test?
			get "/a", to: "a#c"`, []string{"GET /a < /a ? condition"}},
		{"branches of if", `if x
			 get "/a", to: "a#b"
			elsif y
			 get "/a", to: "a#c"
			else
			 get "/a", to: "a#d"
			end`, nil},
		{"branches of case", `case x
			when 1 then get "/a", to: "a#b"
			else get "/a", to: "a#d"
			end`, nil},
		{"later route in if", `get "/a", to: "a#b"
			get "/a", to: "a#c" if x`, []string{"GET /a < /a"}},
		{"mount before a route", `mount Engine, at: "/a"
			get "/a/b", to: "a#b"
			get "/ab", to: "a#b"`, []string{"GET /a/b < /a ? mount"}},
		{"route before a mount", `get "/*path", to: "a#b"
			mount Engine, at: "/a"`, []string{"GET /a < /*path"}},
		{"root before a mount", `root "a#b"
			mount Engine, at: "/"`, []string{"GET / < / ? partial"}},
		{"redirect", `get "/a/:id", to: redirect("/b")
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/:id"}},
		{"not anchored", `match "/a", to: "a#b", via: :all, anchor: false
			get "/a/b", to: "a#c"`, []string{"GET /a/b < /a"}},

		{"not anchored before a parameter in the same segment", `get "/b", to: "a#b", anchor: false
			get "/b:id", to: "a#c"
			get "/b-:id", to: "a#d"
			get "/bc", to: "a#e"`, []string{"GET /b-:id < /b", "GET /bc < /b:id"}},
		{"mount before a parameter in the same segment", `mount Engine, at: "/b"
			get "/b:id", to: "a#c"
			get "/b/:id", to: "a#d"`, []string{"GET /b/:id < /b ? mount"}},

		// Paths that may be wrong
		{"shallow", `resources :a, only: [], shallow: true do
			 resources :b, only: :show
			end
			get "/a/:x/b/:y", to: "a#c"`, []string{"GET /a/:x/b/:y < /a/:a_id/b/:id ? unsupported_option"}},
		{"outer resource of shallow", `resources :a, only: :show, shallow: true
			get "/a/x", to: "a#c"`, []string{"GET /a/x < /a/:id"}},
		{"path_names", `resources :a, only: :new, path_names: { new: "neu" }
			get "/a/new", to: "a#c"`, []string{"GET /a/new < /a/new ? unsupported_option"}},
		{"unknown actions", `resources :a, only: ACTIONS
			get "/a/x/edit", to: "a#c"`, []string{"GET /a/x/edit < /a/:id/edit ? unsupported_option"}},
		{"option splat", `get "/a", to: "a#b", **options
			get "/a", to: "a#c"`, []string{"GET /a < /a ? unsupported_option"}},
		{"interpolated path", `get "/#{x}", to: "a#b"
			get "/#{x}", to: "a#c"`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := findShadowed(t, tc.body); !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestShadowedPatterns(t *testing.T) {
	entries := parseForShadowing(t, map[string]string{"routes.rb": `
get "/a/:id", to: "first#show"
get "/a/new", to: "second#new"
get "/b", to: "third#index"
`})
	for _, tc := range []struct {
		pattern        string
		checked, found int
	}{{"FIRST", 1, 1}, {"second", 1, 1}, {"third", 1, 0}, {"/a", 2, 1}} {
		report, err := routes.FindShadowed(entries, tc.pattern)
		if err != nil || report.Checked != tc.checked || len(report.Shadowed) != tc.found || report.Shadowed == nil {
			t.Errorf("%s: %+v, %v", tc.pattern, report, err)
		}
	}
	if _, err := routes.FindShadowed(entries, "absent"); !errors.Is(err, routes.ErrNoMatch) {
		t.Errorf("error %v", err)
	}
}

func TestRailsReferenceShadowing(t *testing.T) {
	result, err := routes.ParseStaticForShadowing(filepath.Join(referenceDir, "precedence.rb"), referenceDir, pluralize.New(nil))
	if err != nil {
		t.Fatal(err)
	}
	report, err := routes.FindShadowed(result.Entries)
	if err != nil {
		t.Fatal(err)
	}
	hidden := map[string]string{} // later target to earlier target
	for _, s := range report.Shadowed {
		if s.Definite {
			target, _, _ := strings.Cut(s.Earlier.ControllerAction, " ")
			hidden[s.Later.ControllerAction] = target
		}
	}

	var matches map[string]map[string]string
	testutil.ReadRailsReference(t, "precedence.json", &matches)
	reached := map[string]string{} // path to target
	for path, m := range matches {
		reached[path] = m["controller"] + "#" + m["action"]
		if hidden[reached[path]] != "" {
			t.Errorf("Rails reaches %s with %s", reached[path], path)
		}
	}
	want := map[string]string{"books#archive": reached["/books/archive"], "pages#about": reached["/pages/about"]}
	if len(hidden) != len(want) || hidden["books#archive"] != want["books#archive"] || hidden["pages#about"] != want["pages#about"] {
		t.Errorf("hidden routes %v, want %v", hidden, want)
	}
}

func BenchmarkFindShadowed(b *testing.B) {
	root := b.TempDir()
	var sb strings.Builder
	for i := range 400 {
		fmt.Fprintf(&sb, "resources :resource_%d do\n get :search, on: :collection\nend\n", i)
	}
	testutil.WriteFile(b, filepath.Join(root, "routes.rb"), sb.String())
	result, err := routes.ParseStaticForShadowing(filepath.Join(root, "routes.rb"), root, pluralize.New(nil))
	if err != nil || len(result.Entries) != 3600 {
		b.Fatal(len(result.Entries), err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if report, err := routes.FindShadowed(result.Entries); err != nil || len(report.Shadowed) > 0 {
			b.Fatal(len(report.Shadowed), err)
		}
	}
}
