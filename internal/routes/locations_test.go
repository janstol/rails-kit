package routes_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

// routeLocations parses the route files below root and returns each route with its location.
func routeLocations(t *testing.T, root string) []string {
	t.Helper()
	result, err := routes.ParseStaticWithLocations(filepath.Join(root, "config", "routes.rb"), root, pluralize.Default())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range result.Entries {
		if e.Location == nil {
			t.Fatalf("no location for %+v", e)
		}
		got = append(got, fmt.Sprintf("%s %s:%d-%d", e.URIPattern, e.Location.Path, e.Location.StartLine, e.Location.EndLine))
	}
	return got
}

func writeRouteFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, "config", filepath.FromSlash(name)), content)
	}
	return root
}

func TestParseStaticWithLocations(t *testing.T) {
	root := writeRouteFiles(t, map[string]string{"routes.rb": `Rails.application.routes.draw do
  root "home#index"
  get "/about",
    to: "pages#about"
  resources :photos,
    only: :index
  resources :cats, :dogs,
    only: :index do
    get :latest, on: :collection
  end
  mount Blog::Engine => "/blog"
  mount Dev::Engine => "/dev" if Rails.env.development?
  namespace(:api) { resource :status, only: :show }
  get "/old", to: redirect("/new")
end
`})
	want := []string{
		"/ config/routes.rb:2-2",
		"/about config/routes.rb:3-4",
		"/photos config/routes.rb:5-6",
		"/cats config/routes.rb:7-8",
		"/cats/latest config/routes.rb:9-9",
		"/dogs config/routes.rb:7-8",
		"/dogs/latest config/routes.rb:9-9",
		"/blog config/routes.rb:11-11",
		"/dev config/routes.rb:12-12",
		"/api/status config/routes.rb:13-13",
		"/old config/routes.rb:14-14",
	}
	if got := routeLocations(t, root); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestParseStaticWithLocations_DrawnFiles(t *testing.T) {
	root := writeRouteFiles(t, map[string]string{
		"routes.rb": `Rails.application.routes.draw do
  concern :commentable do
    get :comments, on: :member
  end
  draw :admin
  get "/last", to: "pages#last"
end
`,
		"routes/admin.rb":      "\nget \"/users\", to: \"users#index\"\ndraw \"admin/deep\"\nresources :posts, only: :show, concerns: :commentable\n",
		"routes/admin/deep.rb": "get \"/deep\", to: \"deep#index\"\n",
	})
	want := []string{
		"/users config/routes/admin.rb:2-2",
		"/deep config/routes/admin/deep.rb:1-1",
		"/posts/:id config/routes/admin.rb:4-4",
		"/posts/:id/comments config/routes.rb:3-3",
		"/last config/routes.rb:6-6",
	}
	if got := routeLocations(t, root); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	t.Run("relative root", func(t *testing.T) {
		t.Chdir(filepath.Dir(root))
		if got := routeLocations(t, filepath.Base(root)); !slices.Equal(got, want) {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	})
}

func TestParseStaticDetailedHasNoLocations(t *testing.T) {
	result, err := routes.ParseStaticDetailed(writeRoutesFile(t, "resources :posts\nroot \"home#index\"\n"), pluralize.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range result.Entries {
		if e.Location != nil {
			t.Errorf("%s has location %+v", e.URIPattern, *e.Location)
		}
	}
}
