package cmd

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const shadowedRoutes = `Rails.application.routes.draw do
  draw :users
  get "/users/new", to: "users#new"
  constraints subdomain: "api" do
    get "/status", to: "api/status#show"
  end
  get "/status", to: "status#show"
  get "/about", to: "pages#about"
end
`

func writeShadowedRoot(t *testing.T, routesRb string) string {
	t.Helper()
	return writeWarningsRoot(t, map[string]string{"config/routes.rb": routesRb, "config/routes/users.rb": "resources :users, only: :show\n"})
}

func TestRoutesShadowedGolden(t *testing.T) {
	const possible = "get \"/a\", to: \"a#b\" if beta?\nget \"/a\", to: \"a#c\"\n"
	for _, tc := range []struct {
		name, routes string
		args         []string
		exitCode     int
	}{
		{"routes_shadowed", shadowedRoutes, nil, 1},
		{"routes_shadowed_json", shadowedRoutes, []string{"--json"}, 1},
		{"routes_shadowed_possible", possible, nil, 0},
		{"routes_shadowed_clean", "resources :users\n", nil, 0},
		{"routes_shadowed_clean_json", "resources :users\n", []string{"--json"}, 0},
		{"routes_shadowed_strict", shadowedRoutes + "devise_for :users\n", []string{"--strict"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeShadowedRoot(t, tc.routes)
			stdout, stderr, exitCode := runRoutesTopLevel(t, root, append([]string{"--static", "--shadowed"}, tc.args...)...)
			if exitCode != tc.exitCode {
				t.Errorf("exit = %d, want %d", exitCode, tc.exitCode)
			}
			got := stdout
			if stderr != "" {
				got += "--- stderr ---\n" + strings.ReplaceAll(filepath.ToSlash(stderr), filepath.ToSlash(root), "<ROOT>")
			}
			compareGolden(t, filepath.Join("testdata/golden", tc.name+".golden"), got)
		})
	}
}

// The concern has a catch-all route in one branch only.
func TestRoutesConditionalConcern(t *testing.T) {
	const archive, show = `get "archive", to: "posts#archive"`, `get ":id", to: "posts#show"`
	routesRb := func(open, middle, first, second, between string) string {
		return "Rails.application.routes.draw do\n  " + open + "\n    concern :listing do\n      " + first + "\n    end\n  " + middle + "\n    concern :listing do\n      " + second + "\n    end\n  end\n  concerns :listing\n" + between + "  get \"search\", to: \"posts#search\"\nend\n"
	}
	type shadowReport struct {
		Checked  int `json:"checked"`
		Shadowed []struct {
			Definite       bool     `json:"definite"`
			Reasons        []string `json:"reasons"`
			Earlier, Later struct {
				URIPattern string `json:"uri_pattern"`
				Location   struct {
					Path      string `json:"path"`
					StartLine int    `json:"start_line"`
				} `json:"location"`
			}
		} `json:"shadowed"`
	}
	for _, tc := range []struct {
		name, routes string
		paths        []string
		showLine     int
		hidden       bool
	}{
		{name: "if", routes: routesRb("if beta?", "else", archive, show, ""), paths: []string{"/archive", "/:id", "/search"}, showLine: 8},
		{name: "if reversed", routes: routesRb("if beta?", "else", show, archive, ""), paths: []string{"/:id", "/archive", "/search"}, showLine: 4},
		{name: "case", routes: routesRb("case mode when 1", "when 2", archive, show, ""), paths: []string{"/archive", "/:id", "/search"}, showLine: 8},
		{name: "case reversed", routes: routesRb("case mode when 1", "when 2", show, archive, ""), paths: []string{"/:id", "/archive", "/search"}, showLine: 4},
		{name: "catch-all", routes: routesRb("if beta?", "else", archive, show, "  get \"/*path\", to: \"pages#show\"\n"), paths: []string{"/archive", "/:id", "/*path", "/search"}, hidden: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeShadowedRoot(t, tc.routes)

			stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--locations", "--json")
			var listed struct {
				Routes []struct {
					URIPattern string `json:"uri_pattern"`
					Location   struct {
						StartLine int `json:"start_line"`
					} `json:"location"`
				} `json:"routes"`
			}
			unwrapJSONEnvelope(t, stdout, "routes", &listed)
			var paths []string
			for _, r := range listed.Routes {
				paths = append(paths, r.URIPattern)
				if r.URIPattern == "/:id" && tc.showLine > 0 && r.Location.StartLine != tc.showLine {
					t.Errorf("/:id is at line %d, want %d", r.Location.StartLine, tc.showLine)
				}
			}
			if exitCode != 0 || stderr != "" || !slices.Equal(paths, tc.paths) {
				t.Errorf("exit = %d, stderr = %q, paths = %q", exitCode, stderr, paths)
			}

			stdout, stderr, exitCode = runRoutesTopLevel(t, root, "--static", "--shadowed", "--json")
			var report shadowReport
			unwrapJSONEnvelope(t, stdout, "routes", &report)
			if report.Checked != len(tc.paths) {
				t.Errorf("checked = %d", report.Checked)
			}
			text, textErr, textExit := runRoutesTopLevel(t, root, "--static", "--shadowed", "--strict")
			if tc.hidden {
				if exitCode != 1 || textExit != 1 || !strings.Contains(stderr, `"code": "check_failed"`) || !strings.HasPrefix(text, "Hidden routes (1):\n  GET /search") {
					t.Errorf("exit = %d and %d, stderr = %q, text = %q", exitCode, textExit, stderr, text)
				}
				if last := report.Shadowed[len(report.Shadowed)-1]; !last.Definite || last.Earlier.URIPattern != "/*path" || last.Later.URIPattern != "/search" {
					t.Errorf("finding %+v", last)
				}
				return
			}
			if exitCode != 0 || textExit != 0 || stderr != "" || textErr != "" || !strings.HasPrefix(text, "Possibly hidden (1):\n  GET /search") || !strings.Contains(text, "(condition)") {
				t.Errorf("exit = %d and %d, stderr = %q and %q, text = %q", exitCode, textExit, stderr, textErr, text)
			}
			if len(report.Shadowed) != 1 {
				t.Fatalf("findings %+v", report.Shadowed)
			}
			s := report.Shadowed[0]
			if s.Definite || !slices.Equal(s.Reasons, []string{"condition"}) || s.Earlier.URIPattern != "/:id" || s.Later.URIPattern != "/search" ||
				s.Earlier.Location.Path != "config/routes.rb" || s.Earlier.Location.StartLine != tc.showLine || s.Later.Location.StartLine != 12 {
				t.Errorf("finding %+v", s)
			}
		})
	}

	// Without a later route, the exclusive definitions hide nothing.
	root := writeShadowedRoot(t, strings.Replace(routesRb("if beta?", "else", show, archive, ""), `get "search", to: "posts#search"`, "", 1))
	stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--shadowed")
	if exitCode != 0 || stderr != "" || stdout != "No hidden routes found (2 routes).\n" {
		t.Errorf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
}

func TestRoutesShadowedPatterns(t *testing.T) {
	root := writeShadowedRoot(t, shadowedRoutes)
	for _, tc := range []struct {
		pattern, want string
		exitCode      int
	}{
		{"users#show", "Hidden routes (1):", 1},
		{"pages", "No hidden routes found (1 route).", 0},
		{"status", "Possibly hidden (1):", 0},
	} {
		stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--shadowed", tc.pattern)
		if exitCode != tc.exitCode || !strings.HasPrefix(stdout, tc.want) {
			t.Errorf("%s: exit = %d, stdout = %q, stderr = %q", tc.pattern, exitCode, stdout, stderr)
		}
	}
	stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--shadowed", "absent", "--json")
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "routes", codeNotFound)
}

func TestRoutesShadowedFlags(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"--shadowed", "--shadowed requires --static"},
		{"--static --shadowed --check", "--shadowed cannot be combined with --check"},
		{"--static --shadowed --watch", "--shadowed cannot be combined with --watch"},
		{"--static --shadowed --locations", "--shadowed cannot be combined with --locations"},
	} {
		// The root does not exist, so a missing check cannot start watching or boot Rails.
		stdout, stderr, exitCode := runRoutesTopLevel(t, filepath.Join(t.TempDir(), "absent"), strings.Fields(tc.args)...)
		if exitCode != 1 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit = %d, stdout = %q, stderr = %q", tc.args, exitCode, stdout, stderr)
		}
	}
}
