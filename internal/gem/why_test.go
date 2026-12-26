package gem

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

func parseString(t *testing.T, content string) *Lockfile {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Gemfile.lock")
	testutil.WriteFile(t, path, content)
	lf, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	return lf
}

// lockfileWith builds a lockfile from direct dependencies and "gem: dependency, dependency" lines.
func lockfileWith(direct []string, gems ...string) string {
	var b strings.Builder
	b.WriteString("GEM\n  remote: https://rubygems.org/\n  specs:\n")
	for _, g := range gems {
		name, deps, _ := strings.Cut(g, ":")
		fmt.Fprintf(&b, "    %s (1.0)\n", name)
		for _, d := range strings.Split(deps, ",") {
			if d = strings.TrimSpace(d); d != "" {
				fmt.Fprintf(&b, "      %s\n", d)
			}
		}
	}
	b.WriteString("\nDEPENDENCIES\n")
	for _, d := range direct {
		fmt.Fprintf(&b, "  %s\n", d)
	}
	return b.String()
}

func pathStrings(paths [][]Dependency) []string {
	out := []string{}
	for _, path := range paths {
		var steps []string
		for _, d := range path {
			step := d.Name
			if d.Constraint != "" {
				step += " (" + d.Constraint + ")"
			}
			steps = append(steps, step)
		}
		out = append(out, strings.Join(steps, " -> "))
	}
	return out
}

func TestWhyPaths(t *testing.T) {
	cases := []struct {
		name       string
		direct     []string
		gems       []string
		wantDirect bool
		want       []string
		wantOther  bool
	}{
		{name: "only direct", direct: []string{"x"}, gems: []string{"x"}, wantDirect: true, want: []string{"x"}},
		{name: "direct with constraint", direct: []string{"x (~> 1.0, >= 1.0.2)"}, gems: []string{"x"}, wantDirect: true, want: []string{"x (~> 1.0, >= 1.0.2)"}},
		{name: "direct with other source", direct: []string{"x!"}, gems: []string{"x"}, wantDirect: true, want: []string{"x"}},
		{name: "direct with constraint and other source", direct: []string{"x (= 1.0)!"}, gems: []string{"x"}, wantDirect: true, want: []string{"x (= 1.0)"}},
		{name: "direct and transitive", direct: []string{"a", "x (>= 1)"}, gems: []string{"a: x (< 2)", "x"}, wantDirect: true, want: []string{"x (>= 1)", "a -> x (< 2)"}},
		{name: "path through another direct dependency", direct: []string{"a", "b"}, gems: []string{"a: b", "b: x", "x"}, want: []string{"b -> x", "a -> b -> x"}},
		{name: "shared dependency", direct: []string{"app"}, gems: []string{"app: a, b", "a: x", "b: x", "x"}, want: []string{"app -> a -> x", "app -> b -> x"}},
		{name: "shared dependency with a longer route", direct: []string{"app"}, gems: []string{"app: a, b, c", "a: x", "b: x", "c: a", "x"}, want: []string{"app -> a -> x", "app -> b -> x"}, wantOther: true},
		{name: "first by name among equally short paths", direct: []string{"app"}, gems: []string{"app: c, b", "b: y", "c: y", "y: x", "x"}, want: []string{"app -> b -> y -> x"}, wantOther: true},
		{name: "cycle between intermediate gems", direct: []string{"app"}, gems: []string{"app: a", "a: b, x", "b: a", "x"}, want: []string{"app -> a -> x"}},
		{name: "cycle through the requested gem", direct: []string{"app"}, gems: []string{"app: x", "x: y", "y: x"}, want: []string{"app -> x"}},
		{name: "gem that requires itself", direct: []string{"x"}, gems: []string{"x: x"}, wantDirect: true, want: []string{"x"}},
		{name: "no direct dependency reaches it", direct: []string{"app"}, gems: []string{"app", "a: x", "x"}, want: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			why := parseString(t, lockfileWith(tc.direct, tc.gems...)).Why("x")
			if why == nil {
				t.Fatal("x not found")
			}
			if why.Direct != tc.wantDirect {
				t.Errorf("direct = %v, want %v", why.Direct, tc.wantDirect)
			}
			if got := pathStrings(why.Paths); !slices.Equal(got, tc.want) {
				t.Errorf("paths = %q, want %q", got, tc.want)
			}
			if why.OtherPaths != tc.wantOther {
				t.Errorf("other paths = %v, want %v", why.OtherPaths, tc.wantOther)
			}
		})
	}
}

// Each of the 200 shared dependencies doubles the number of paths, so this only finishes if they are not all enumerated.
func TestWhyManySharedDependencies(t *testing.T) {
	var gems []string
	for i := range 200 {
		gems = append(gems, fmt.Sprintf("n%d: a%d, b%d", i, i, i), fmt.Sprintf("a%d: n%d", i, i+1), fmt.Sprintf("b%d: n%d", i, i+1))
	}
	gems = append(gems, "n200")

	why := parseString(t, lockfileWith([]string{"n0"}, gems...)).Why("n200")
	if len(why.Paths) != 2 || !why.OtherPaths {
		t.Errorf("got %d paths and other paths %v, want 2 and true", len(why.Paths), why.OtherPaths)
	}
}

func TestWhyMatchesBruteForce(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for range 5000 {
		lf := &Lockfile{requirements: make(map[string][]Dependency)}
		names := []string{"a", "b", "c", "d", "e", "f", "g"}[:2+r.Intn(6)]
		for _, from := range names {
			for _, to := range names {
				if r.Intn(4) == 0 {
					lf.requirements[from] = append(lf.requirements[from], Dependency{Name: to})
				}
			}
			if r.Intn(3) == 0 {
				lf.direct = append(lf.direct, Dependency{Name: from})
			}
		}

		// All paths that don't visit a gem twice, with the shortest length by first gem and by requiring gem.
		all := make(map[string]bool)
		shortest := make(map[string]int)
		var visit func(path []string)
		visit = func(path []string) {
			last := path[len(path)-1]
			if last == "a" {
				all[strings.Join(path, " -> ")] = true
				keys := []string{"from " + path[0]}
				if len(path) > 1 {
					keys = append(keys, "through "+path[len(path)-2])
				}
				for _, key := range keys {
					if n, ok := shortest[key]; !ok || len(path) < n {
						shortest[key] = len(path)
					}
				}
				return
			}
			for _, d := range lf.requirements[last] {
				if !slices.Contains(path, d.Name) {
					visit(append(slices.Clone(path), d.Name))
				}
			}
		}
		for _, d := range lf.direct {
			visit([]string{d.Name})
		}

		why := lf.Why("a")
		if why == nil {
			if len(all) > 0 {
				t.Fatalf("%v: a not found", lf)
			}
			continue
		}
		listed := pathStrings(why.Paths)
		seen := make(map[string]bool)
		for i, path := range listed {
			if !all[path] || seen[path] {
				t.Fatalf("%v: invalid or repeated path %q", lf, path)
			}
			seen[path] = true
			p := why.Paths[i]
			if len(p) == shortest["from "+p[0].Name] {
				delete(shortest, "from "+p[0].Name)
			}
			// A requiring gem may be covered by a longer path that is the shortest one from its direct dependency.
			if len(p) > 1 {
				delete(shortest, "through "+p[len(p)-2].Name)
			}
		}
		if len(shortest) > 0 {
			t.Fatalf("%v: %q doesn't cover %v", lf, listed, shortest)
		}
		if want := len(all) > len(listed); why.OtherPaths != want {
			t.Fatalf("%v: other paths = %v, want %v", lf, why.OtherPaths, want)
		}
	}
}

func TestWhyDoesNotDependOnFileOrder(t *testing.T) {
	const git = "GIT\n  remote: https://example.com/a.git\n  specs:\n    a (1.0)\n      x (>= 1)\n      b\n\n"
	first := git + "GEM\n  specs:\n    app (1.0)\n      a\n      b\n      c\n    b (1.0)\n      x (< 2)\n    c (1.0)\n      b\n    x (1.0)\n\nDEPENDENCIES\n  app\n  c (~> 1.0)\n"
	second := "DEPENDENCIES\n  c (~> 1.0)\n  app\n\nGEM\n  specs:\n    x (1.0)\n    c (1.0)\n      b\n    b (1.0)\n      x (< 2)\n    app (1.0)\n      c\n      b\n      a\n\n" + git

	got, want := parseString(t, second).Why("x"), parseString(t, first).Why("x")
	if len(want.Paths) < 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

const variantsLockfile = `GIT
  remote: https://example.com/from_git.git
  revision: abc
  specs:
    from_git (0.1.0)
      Shared (>= 1)

PATH
  remote: gems/from_path
  specs:
    from_path (0.2.0)
      Shared (>= 2)

PLUGIN SOURCE
  remote: https://example.com/plugin
  type: example
  specs:
    from_plugin (0.3.0)
      nokogiri

GEM
  remote: https://rubygems.org/
  remote: https://gems.example.com/
  specs:
    Shared (2.1)
    loofah (2.24.0)
      nokogiri (>= 1.12.0)
    mini_portile2 (2.8.8)
    nokogiri (1.18.0)
      mini_portile2 (~> 2.8.2)
      racc (~> 1.4)
    nokogiri (1.18.0-arm64-darwin)
      racc (~> 1.5)
    orphan (1.0)
    racc (1.8.1)

PLATFORMS
  arm64-darwin
  ruby

DEPENDENCIES
  bundler (>= 2)
  from_git!
  from_path!
  from_plugin!
  loofah
  tzinfo-data
`

func TestWhyLockfileEntries(t *testing.T) {
	cases := []struct {
		gem         string
		wantName    string
		wantVersion string
		want        []string
	}{
		{"nokogiri", "nokogiri", "1.18.0", []string{"from_plugin -> nokogiri", "loofah -> nokogiri (>= 1.12.0)"}},
		{"mini_portile2", "mini_portile2", "2.8.8", []string{"from_plugin -> nokogiri -> mini_portile2 (~> 2.8.2)", "loofah -> nokogiri (>= 1.12.0) -> mini_portile2 (~> 2.8.2)"}},
		{"racc", "racc", "1.8.1", []string{"from_plugin -> nokogiri -> racc (~> 1.4)", "loofah -> nokogiri (>= 1.12.0) -> racc (~> 1.4)"}},
		{"shared", "Shared", "2.1", []string{"from_git -> Shared (>= 1)", "from_path -> Shared (>= 2)"}},
		{"from_plugin", "from_plugin", "0.3.0", []string{"from_plugin"}},
		{"bundler", "bundler", "", []string{"bundler (>= 2)"}},
		{"tzinfo-data", "tzinfo-data", "", []string{"tzinfo-data"}},
		{"orphan", "orphan", "1.0", []string{}},
	}
	for _, newline := range []string{"\n", "\r\n"} {
		lf := parseString(t, strings.ReplaceAll(variantsLockfile, "\n", newline))
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s %q", tc.gem, newline), func(t *testing.T) {
				why := lf.Why(tc.gem)
				if why == nil {
					t.Fatal("not found")
				}
				if why.Name != tc.wantName || why.Version != tc.wantVersion {
					t.Errorf("got %s %q, want %s %q", why.Name, why.Version, tc.wantName, tc.wantVersion)
				}
				if got := pathStrings(why.Paths); !slices.Equal(got, tc.want) {
					t.Errorf("paths = %q, want %q", got, tc.want)
				}
			})
		}

		if lf.Why("unknown") != nil {
			t.Error("expected nil for an unknown gem")
		}
	}
}

func TestWhyPrefersExactName(t *testing.T) {
	lf := parseString(t, lockfileWith([]string{"RedCloth", "redcloth"}, "RedCloth", "redcloth"))
	for _, name := range []string{"RedCloth", "redcloth"} {
		if got := lf.Why(name).Name; got != name {
			t.Errorf("Why(%q) found %q", name, got)
		}
	}
}

// List and Find must not change with the data that Why needs.
func TestListAndFindIgnoreWhyData(t *testing.T) {
	lf := parseString(t, variantsLockfile)

	var names []string
	for _, g := range lf.List() {
		names = append(names, g.Name)
	}
	want := []string{"Shared", "from_git", "from_path", "loofah", "mini_portile2", "nokogiri", "orphan", "racc"}
	if !slices.Equal(names, want) {
		t.Errorf("List() = %q, want %q", names, want)
	}
	for _, name := range []string{"from_plugin", "bundler", "tzinfo-data"} {
		if lf.Find(name) != nil {
			t.Errorf("Find(%q) should be nil", name)
		}
	}
	g := lf.Find("nokogiri")
	if g.Version != "1.18.0" || !slices.Equal(g.Dependencies, []Dependency{{"mini_portile2", "~> 2.8.2"}, {"racc", "~> 1.4"}, {"racc", "~> 1.5"}}) {
		t.Errorf("Find(nokogiri) = %+v, want both variants’ dependencies", g)
	}
}

func TestParseFailsOnConflictMarkers(t *testing.T) {
	parseString(t, variantsLockfile) // valid without a marker
	for _, marker := range []string{"<<<<<<< HEAD", "||||||| abc123", "=======", ">>>>>>> topic"} {
		path := filepath.Join(t.TempDir(), "Custom.lock")
		testutil.WriteFile(t, path, strings.Replace(variantsLockfile, "    loofah", marker+"\n    loofah", 1))
		lf, err := Parse(path)
		if lf != nil || err == nil || err.Error() != "Custom.lock contains merge conflict markers" {
			t.Errorf("%q: got %v, %v, want an error about conflict markers", marker, lf, err)
		}
	}
}

func TestVariantOrder(t *testing.T) {
	locks := testutil.VariantLockfiles()
	a, b := parseString(t, locks[0]), parseString(t, locks[1])
	if !reflect.DeepEqual(a.List(), b.List()) || !reflect.DeepEqual(a.Find("nokogiri"), b.Find("nokogiri")) {
		t.Fatalf("spec order changed gems: %+v vs %+v", a.List(), b.List())
	}
	for _, name := range []string{"nokogiri", "mini_portile2", "racc"} {
		x, y := a.Why(name), b.Why(name)
		if !reflect.DeepEqual(x, y) || len(x.Paths) != 1 || x.OtherPaths {
			t.Errorf("Why(%s): %+v vs %+v", name, x, y)
		}
	}
	g := a.Find("nokogiri")
	want := []Dependency{{"mini_portile2", "~> 2.8.2"}, {"racc", "~> 1.4"}}
	if !slices.Equal(g.Dependencies, want) || len(g.Variants) != 2 || !slices.Equal(g.Variants[0].Dependencies, want) || !slices.Equal(g.Variants[1].Dependencies, want[1:]) {
		t.Errorf("wrong dependency membership: %+v", g)
	}
}

func TestVariantSelection(t *testing.T) {
	lf := parseString(t, `PATH
  remote: ../local
  specs:
    native (2.0-rc1-x86_64-linux)
    native (1.0-arm64-darwin)
    mixed (1.0-x86_64-linux)
    prerelease (2.0-rc1-x86_64-linux)
    prerelease (1.0-unknown)
    prerelease (2.0-rc1)
    single (1.0)
      z
      a

GIT
  remote: https://example.org/repo
  revision: abc
  branch: main
  specs:
    mixed (2.0)
      foo

PLATFORMS
  linux
  x86_64-linux
  arm64-darwin
  ruby
`)
	for name, want := range map[string][]string{
		"native":     {"1.0-arm64-darwin", "2.0-rc1-x86_64-linux"},
		"mixed":      {"2.0", "1.0-x86_64-linux"},
		"prerelease": {"2.0-rc1", "1.0-unknown", "2.0-rc1-x86_64-linux"},
	} {
		g := lf.Find(name)
		if g.Version != want[0] || !slices.Equal(g.VariantVersions(), want) {
			t.Errorf("%s: %+v, want %v", name, g, want)
		}
	}
	g := lf.Find("mixed")
	if g.Source != SourceGit || g.Revision != "abc" || g.Variants[0].Branch != "main" || g.Variants[1].Source != SourcePath || g.Variants[1].SourceURL != "../local" {
		t.Errorf("wrong source metadata: %+v", g)
	}
	single := lf.Find("single")
	if single.Variants != nil || !slices.Equal(single.Dependencies, []Dependency{{Name: "z"}, {Name: "a"}}) {
		t.Errorf("single spec changed: %+v", single)
	}
}
