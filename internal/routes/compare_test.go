package routes_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

// The rows of both outputs were printed by an app with a mounted engine, on Rails 8.1.4.1 with Ruby 3.4 and on Rails 7.2.3.2 with Ruby 3.3.
const rails81Output = `Loading app...
Routes for application:
                                  Prefix Verb     URI Pattern                Controller#Action
                                    root GET      /                          home#index
                                  blorgh          /blog                      Blorgh::Engine
                                                  /lambda                    Inline handler (Proc/Lambda)
                                  search GET|POST /search(.:format)          search#index
                                     any          /any(.:format)             any#thing
                                         GET      /items/:id(.:format)       items#show {id: /[0-9]+/}
                                         GET      /multi/:id(.:format)       multi#show {id: /
    [0-9]+
  /x}
                                   books GET      (/:locale)/books(.:format) books#index

Routes for Blorgh::Engine:
  Prefix Verb URI Pattern             Controller#Action
articles GET  /articles(.:format)     blorgh/articles#index
    root GET  /                       blorgh/articles#index
`

const rails72Output = `                                  Prefix Verb     URI Pattern                Controller#Action
                                    root GET      /                          home#index
                                  blorgh          /blog                      Blorgh::Engine
                                                  /lambda                    Inline handler (Proc/Lambda)
                                  search GET|POST /search(.:format)          search#index
                                     any          /any(.:format)             any#thing
                                         GET      /items/:id(.:format)       items#show {:id=>/[0-9]+/}
                                         GET      /multi/:id(.:format)       multi#show {:id=>/
    [0-9]+
  /x}
                                   books GET      (/:locale)/books(.:format) books#index

Routes for Blorgh::Engine:
articles GET  /articles(.:format)     blorgh/articles#index
    root GET  /                       blorgh/articles#index
`

func row(prefix, verb, path, target string) routes.RouteEntry {
	return routes.RouteEntry{Prefix: prefix, Verb: verb, URIPattern: path, ControllerAction: target}
}

func rows(entries ...routes.RouteEntry) []routes.RouteEntry { return entries }

func TestParseAppTable(t *testing.T) {
	for name, tc := range map[string]struct{ output, items, multi string }{
		"8.1": {rails81Output, "items#show {id: /[0-9]+/}", "multi#show {id: /"},
		"7.2": {rails72Output, "items#show {:id=>/[0-9]+/}", "multi#show {:id=>/"},
	} {
		t.Run(name, func(t *testing.T) {
			want := rows(
				row("root", "GET", "/", "home#index"),
				row("blorgh", "", "/blog", "Blorgh::Engine"),
				row("", "", "/lambda", "Inline handler (Proc/Lambda)"),
				row("search", "GET|POST", "/search(.:format)", "search#index"),
				row("any", "", "/any(.:format)", "any#thing"),
				row("", "GET", "/items/:id(.:format)", tc.items),
				row("", "GET", "/multi/:id(.:format)", tc.multi),
				row("books", "GET", "(/:locale)/books(.:format)", "books#index"),
			)
			got, skipped, err := routes.ParseAppTable(tc.output)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("entries = %+v\nwant %+v", got, want)
			}
			if !reflect.DeepEqual(skipped, []string{"[0-9]+", "/x}"}) {
				t.Errorf("skipped = %q", skipped)
			}

			// ParseTable has the routes of the engine as well.
			all, err := routes.ParseTable(tc.output)
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, row("articles", "GET", "/articles(.:format)", "blorgh/articles#index"), row("root", "GET", "/", "blorgh/articles#index"))
			if !reflect.DeepEqual(all, want) {
				t.Errorf("ParseTable = %+v\nwant %+v", all, want)
			}
		})
	}
}

func TestParseAppTableErrors(t *testing.T) {
	if _, _, err := routes.ParseAppTable("You don't have any routes defined!\n"); !errors.Is(err, routes.ErrNotTabular) {
		t.Errorf("without a table: %v", err)
	}
	if _, _, err := routes.ParseAppTable("Prefix Verb URI Pattern Controller#Action\nnothing here\n"); err == nil || errors.Is(err, routes.ErrNotTabular) {
		t.Errorf("without rows: %v", err)
	}
}

func TestRunTimeout(t *testing.T) {
	binDir := t.TempDir()
	testutil.WriteFakeBundleSleep(t, binDir, 2*time.Second)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := routes.Run(ctx, t.TempDir(), &strings.Builder{}); err == nil || !strings.Contains(err.Error(), "running rails routes: timed out after") {
		t.Errorf("err = %v", err)
	}
}

func compare(t *testing.T, static, rails []routes.RouteEntry, patterns ...string) routes.Comparison {
	t.Helper()
	result, err := routes.Compare(static, rails, patterns...)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCompareNormalForm(t *testing.T) {
	const sprockets = `#<Sprockets::Environment:0x3750 root="/app", paths=["/app/assets"]>`
	tests := []struct {
		name          string
		static, rails []routes.RouteEntry
		equal         bool
	}{
		{"verb order", rows(row("", "GET|POST", "/a", "a#b")), rows(row("", "POST|GET", "/a", "a#b")), true},
		{"combined and separate verbs", rows(row("", "GET|POST", "/a", "a#b")), rows(row("", "GET", "/a", "a#b"), row("", "POST", "/a", "a#b")), true},
		{"any verb", rows(row("", "", "/a", "a#b")), rows(row("", "", "/a", "a#b")), true},
		{"any verb is not GET", rows(row("", "", "/a", "a#b")), rows(row("", "GET", "/a", "a#b")), false},
		{"format", rows(row("", "GET", "/a", "a#b")), rows(row("", "GET", "/a(.:format)", "a#b")), true},
		{"root", rows(row("", "GET", "/", "a#b")), rows(row("", "GET", "/", "a#b")), true},
		{"nested root", rows(row("", "GET", "/admin/", "a#b")), rows(row("", "GET", "/admin(.:format)", "a#b")), true},
		{"optional scope", rows(row("", "GET", "/(:locale)/books", "a#b")), rows(row("", "GET", "(/:locale)/books(.:format)", "a#b")), true},
		{"root in an optional scope", rows(row("", "GET", "/(:locale)/", "a#b")), rows(row("", "GET", "/(:locale)(.:format)", "a#b")), true},
		{"parameter name", rows(row("", "GET", "/a/:id", "a#b")), rows(row("", "GET", "/a/:slug", "a#b")), false},
		{"wildcard", rows(row("", "GET", "/a/*path", "a#b")), rows(row("", "GET", "/a/:path", "a#b")), false},
		{"constraints on Ruby 3.4", rows(row("", "GET", "/a/:id", "a#b")), rows(row("", "GET", "/a/:id", "a#b {id: /[0-9]+/}")), true},
		{"constraints on Ruby 3.3", rows(row("", "GET", "/a/:id", "a#b {id: /[0-9]+/}")), rows(row("", "GET", "/a/:id", "a#b {:id=>/[0-9]+/}")), true},
		{"multi-line constraint", rows(row("", "GET", "/a/:id", "a#b {id: /\n  [0-9]+\n/x}")), rows(row("", "GET", "/a/:id", "a#b {id: /")), true},
		{"mounted constant", rows(row("", "", "/a", "Blorgh::Engine")), rows(row("", "", "/a", "Blorgh::Engine")), true},
		{"other mounted constant", rows(row("", "", "/a", "Blorgh::Engine")), rows(row("", "", "/a", "Other::Engine")), false},
		{"object target", rows(row("", "", "/assets", "App.assets")), rows(row("", "", "/assets", sprockets)), true},
		{"redirect", rows(row("", "GET", "/a", "redirect(301, /b)")), rows(row("", "GET", "/a(.:format)", "redirect(301, /b)")), true},
		{"redirect status", rows(row("", "GET", "/a", "redirect(301, /b)")), rows(row("", "GET", "/a", "redirect(302, /b)")), false},
		{"redirect destination", rows(row("", "GET", "/a", "redirect(301, /b)")), rows(row("", "GET", "/a", "redirect(301, /c)")), false},
		{"repeated route", rows(row("", "GET", "/a", "a#b"), row("", "GET", "/a", "a#b")), rows(row("", "GET", "/a(.:format)", "a#b")), true},
		{"order", rows(row("", "GET", "/a", "a#a"), row("", "GET", "/b", "a#b")), rows(row("", "GET", "/b", "a#b"), row("", "GET", "/a", "a#a")), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result := compare(t, tt.static, tt.rails); result.Empty() != tt.equal {
				t.Errorf("equal = %v, want %v: %+v", result.Empty(), tt.equal, result)
			}
		})
	}
}

func TestCompareHelpers(t *testing.T) {
	tests := []struct {
		name          string
		static, rails []routes.RouteEntry
		want          []routes.HelperDifference
	}{
		{
			"name on another row",
			rows(row("", "GET", "/users", "users#index"), row("users", "POST", "/users", "users#create")),
			rows(row("users", "GET", "/users", "users#index"), row("", "POST", "/users", "users#create")),
			[]routes.HelperDifference{},
		},
		{
			"other name",
			rows(row("create", "POST", "/login", "sessions#create")),
			rows(row("login", "POST", "/login", "sessions#create")),
			[]routes.HelperDifference{{URIPattern: "/login", Static: []string{"create"}, Rails: []string{"login"}}},
		},
		{
			"no name in Rails",
			rows(row("page", "GET", "/pages/:slug", "pages#show")),
			rows(row("", "GET", "/pages/:slug", "pages#show")),
			[]routes.HelperDifference{{URIPattern: "/pages/:slug", Static: []string{"page"}, Rails: []string{}}},
		},
		{
			"several names",
			rows(row("b", "GET", "/x", "x#b"), row("a", "GET", "/x", "x#a")),
			rows(row("a", "GET", "/x", "x#a"), row("c", "GET", "/x", "x#b")),
			[]routes.HelperDifference{{URIPattern: "/x", Static: []string{"a", "b"}, Rails: []string{"a", "c"}}},
		},
		{
			"name of a repeated route",
			rows(row("", "GET", "/x", "x#a"), row("x", "GET", "/x", "x#a")),
			rows(row("x", "GET", "/x", "x#a")),
			[]routes.HelperDifference{},
		},
		{
			"only name is on a missing route",
			rows(row("", "POST", "/x", "x#b")),
			rows(row("x", "GET", "/x", "x#a"), row("", "POST", "/x", "x#b")),
			[]routes.HelperDifference{},
		},
		{
			"name moves because a route is missing",
			rows(row("x", "POST", "/x", "x#b")),
			rows(row("x", "GET", "/x", "x#a"), row("", "POST", "/x", "x#b")),
			[]routes.HelperDifference{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compare(t, tt.static, tt.rails).HelperDifferences; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("helpers = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	static := rows(
		row("root", "GET", "/", "home#index"),
		row("beta", "GET", "/beta", "beta#show"),
		row("reports", "GET", "/reports", "reports#index"),
		row("two", "GET", "/two", "two#a"),
		row("", "GET", "/two", "two#old"),
	)
	rails := rows(
		row("two", "GET", "/two(.:format)", "two#new"),
		row("", "GET", "/two(.:format)", "two#a"),
		row("user_session", "POST", "/users/sign_in(.:format)", "devise/sessions#create"),
		row("new_user_session", "GET", "/users/sign_in(.:format)", "devise/sessions#new"),
		row("reports", "GET", "/reports(.:format)", "admin/reports#index"),
		row("root", "GET", "/", "home#index"),
	)
	want := routes.Comparison{
		Matching:     2,
		OnlyInRails:  rows(row("new_user_session", "GET", "/users/sign_in", "devise/sessions#new"), row("user_session", "POST", "/users/sign_in", "devise/sessions#create")),
		OnlyInStatic: rows(row("beta", "GET", "/beta", "beta#show")),
		TargetDifferences: []routes.TargetDifference{
			{Verb: "GET", URIPattern: "/reports", Static: "reports#index", Rails: "admin/reports#index"},
			{Verb: "GET", URIPattern: "/two", Static: "two#old", Rails: "two#new"},
		},
		HelperDifferences: []routes.HelperDifference{},
		FrameworkRoutes:   []routes.RouteEntry{},
	}
	for range 2 {
		if got := compare(t, static, rails); !reflect.DeepEqual(got, want) {
			t.Fatalf("got  %+v\nwant %+v", got, want)
		}
	}

	t.Run("patterns", func(t *testing.T) {
		// The pattern is only in the target that Rails has.
		got := compare(t, static, rails, "ADMIN/")
		if got.Matching != 0 || len(got.TargetDifferences) != 1 || len(got.OnlyInRails) != 0 || len(got.OnlyInStatic) != 0 {
			t.Errorf("target of one side: %+v", got)
		}
		got = compare(t, static, rails, "home", "beta")
		if got.Matching != 1 || len(got.OnlyInStatic) != 1 || len(got.TargetDifferences) != 0 {
			t.Errorf("two patterns: %+v", got)
		}
		if _, err := routes.Compare(static, rails, "nope"); !errors.Is(err, routes.ErrNoMatch) {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("pattern in the helper of one side", func(t *testing.T) {
		got := compare(t, rows(row("create", "POST", "/login", "s#c")), rows(row("signin", "POST", "/login", "s#c")), "signin")
		if len(got.HelperDifferences) != 1 {
			t.Errorf("got %+v", got)
		}
	})
}

func TestCompareFrameworkRoutes(t *testing.T) {
	framework := rows(
		row("", "", "/assets", `#<Sprockets::Environment:0x3750 root="/app">`),
		row("rails_conductor_inbound_emails", "GET", "/rails/conductor/action_mailbox/inbound_emails", "rails/conductor/action_mailbox/inbound_emails#index"),
		row("rails_direct_uploads", "POST", "/rails/direct_uploads", "active_storage/direct_uploads#create"),
		row("rails_relay_inbound_emails", "POST", "/rails/relay", "action_mailbox/ingresses/relay/inbound_emails#create"),
		row("turbo_recede_historical_location", "GET", "/recede_historical_location", "turbo/native/navigation#recede"),
	)
	health := row("rails_health_check", "GET", "/up", "rails/health#show")

	got := compare(t, nil, append(rows(health), framework...))
	if len(got.FrameworkRoutes) != len(framework) || !reflect.DeepEqual(got.OnlyInRails, rows(health)) {
		t.Errorf("got %+v", got)
	}
	if names := got.FrameworkNames(); !reflect.DeepEqual(names, []string{"Active Storage", "Action Mailbox", "Turbo", "Sprockets"}) {
		t.Errorf("names = %q", names)
	}
	// The address of an object changes with every run.
	if target := got.FrameworkRoutes[0].ControllerAction; target != "#<Sprockets::Environment>" {
		t.Errorf("target = %q", target)
	}

	got = compare(t, framework[2:3], framework)
	if got.Matching != 1 || len(got.FrameworkRoutes) != len(framework)-1 || !got.Empty() {
		t.Errorf("declared by the app: %+v", got)
	}
}
