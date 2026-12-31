package cmd

import (
	"path/filepath"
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
