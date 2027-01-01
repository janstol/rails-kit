package routes_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

func FuzzParseStaticDetailed(f *testing.F) {
	f.Add(testutil.FuzzSeed(f, "../../testdata/config/routes.rb"), "")
	f.Add(testutil.FuzzSeed(f, "../../testdata/rails_reference/routes.rb"), "")
	f.Add("Rails.application.routes.draw do\n draw :extra\nend", "resources :posts\ndraw :cycle")
	f.Add("concern :recursive do\n concerns :recursive\nend\nconcerns :recursive", "")
	f.Add(strings.Repeat("namespace :api do\n", 32)+"resources :users\n"+strings.Repeat("end\n", 32), "")
	f.Add("resources :posts, only: [:index", "")
	f.Add("get \"/a/:id\", id: /1/, to: \"a#b\", constraints: { \"\": /2/, id: X }", "root \"a#b\", id: /1/")
	f.Add("if A\n # get :a\nend\nget :b", "")
	f.Add("if A\n get :a\nelsif B\n get :b\nelse\n draw :extra\nend", "get :a")
	f.Add("case A\nwhen 1 then get :a\nwhen 2\nelse\n get :b\nend", "")
	f.Add("concern :a do\n get :a\nend\nif A\n concern :a do\n  get :b\n end\nend\nconcerns :a", "")
	f.Add("concern :a do\nend\n"+strings.Repeat("if A\nelsif B\n concern :a do\n end\nend\n", 40)+"concerns :a", "")
	f.Fuzz(func(t *testing.T, main, extra string) {
		if len(main)+len(extra) > 2048 {
			t.Skip()
		}
		// Both parses use the same tree so diagnostic paths can be compared verbatim.
		config := filepath.Join(t.TempDir(), "config")
		path := filepath.Join(config, "routes.rb")
		testutil.WriteFile(t, path, main)
		testutil.WriteFile(t, filepath.Join(config, "routes", "extra.rb"), extra)
		testutil.WriteFile(t, filepath.Join(config, "routes", "cycle.rb"), "draw :extra")
		testutil.Repeat(t, func() (routes.StaticResult, error) {
			return routes.ParseStaticDetailed(path, pluralize.New(nil))
		})
	})
}

func FuzzParseTable(f *testing.F) {
	table := testutil.FuzzSeed(f, "../../testdata/rails_reference/routes.txt")
	f.Add(table)
	f.Add(table[:len(table)/2])
	f.Add("Prefix Verb URI Pattern Controller#Action\nposts GET /posts")
	f.Add(" GET|POST /search(.:format) search#index")
	f.Add("")
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 8<<10 {
			t.Skip()
		}
		testutil.Repeat(t, func() ([]routes.RouteEntry, error) { return routes.ParseTable(src) })
	})
}
