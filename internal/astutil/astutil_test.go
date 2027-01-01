package astutil_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
)

// writeRuby writes src to a temp .rb file and returns its path.
func writeRuby(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.rb")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("writing sample file: %v", err)
	}
	return path
}

// classBody parses src -- expected to declare a single top-level class -- and
// returns its source bytes and body statements.
func classBody(t *testing.T, src string) ([]byte, []parser.Node) {
	t.Helper()
	p, err := astutil.ParseFile(writeRuby(t, src))
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if p.Program == nil {
		t.Fatalf("no program recovered from source: %s", src)
	}
	class := astutil.TopLevelClass(p.Program)
	if class == nil {
		t.Fatalf("no top-level class found in source: %s", src)
	}
	return p.Src, prism.BlockStatements(class.Body)
}

func TestUnderscore(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"S3BucketArchivePolicy", "s3_bucket_archive_policy"},
		{"OrderItem", "order_item"},
		{"APIKey", "api_key"},
		{"User", "user"},
		{"order_item", "order_item"},
		{"Admin::Dashboard", "admin/dashboard"},
	}
	for _, c := range cases {
		got := astutil.Underscore(c.input)
		if got != c.want {
			t.Errorf("Underscore(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestNormalizeLookupName(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{`admin\dashboard`, filepath.Join("admin", "dashboard")},
		{"admin/dashboard", filepath.Join("admin", "dashboard")},
		{"./admin/dashboard", filepath.Join("admin", "dashboard")},
	}
	for _, c := range cases {
		got := astutil.NormalizeLookupName(c.input)
		if got != c.want {
			t.Errorf("NormalizeLookupName(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestParseFile(t *testing.T) {
	p, err := astutil.ParseFile(writeRuby(t, "class Foo\nend\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p.Diagnostics) != 0 {
		t.Errorf("Diagnostics = %#v, want none", p.Diagnostics)
	}
	if p.Program == nil {
		t.Fatal("Program = nil, want a recovered program")
	}
	if class := astutil.TopLevelClass(p.Program); class == nil {
		t.Error("expected TopLevelClass to find Foo")
	}
}

func TestParseFile_SyntaxError(t *testing.T) {
	p, err := astutil.ParseFile(writeRuby(t, "class Foo\n  def bar(\nend\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p.Diagnostics) == 0 {
		t.Fatal("expected at least one parse diagnostic")
	}
	if p.Diagnostics[0].Line == 0 {
		t.Errorf("Diagnostics[0].Line = 0, want a positive line number")
	}
}

// programFrom parses src and returns its recovered *parser.ProgramNode,
// failing the test if Prism could not recover one.
func programFrom(t *testing.T, src string) *parser.ProgramNode {
	t.Helper()
	p, err := astutil.ParseFile(writeRuby(t, src))
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if p.Program == nil {
		t.Fatalf("no program recovered from source: %s", src)
	}
	return p.Program
}

func TestTopLevelClassOrModule_PureNamespaceDescendsToNestedClass(t *testing.T) {
	// A module with nothing but a nested class is pure namespacing --
	// descend into it, mirroring the `module Admin; class ReportsHelper;
	// ...; end; end` idiom.
	program := programFrom(t, `module Admin
  class ReportsHelper
    def summary; end
  end
end
`)
	class, module := astutil.TopLevelClassOrModule(program)
	if module != nil {
		t.Fatalf("module = %v, want nil", module)
	}
	if class == nil || class.Name != "ReportsHelper" {
		t.Fatalf("class = %v, want ReportsHelper", class)
	}
}

func TestTopLevelClassOrModule_PureNamespaceWithConstantsDescends(t *testing.T) {
	// Namespace-level constants alongside a nested class don't disqualify
	// the descent -- they're shared values, not the module's own behavior
	// (real shape: a namespace module holding shared constants plus the one
	// class that is the file's actual target).
	program := programFrom(t, `module Wrapper
  TYPE_A = :a
  TYPE_B = :b

  class Worker
    def call; end
  end
end
`)
	class, module := astutil.TopLevelClassOrModule(program)
	if module != nil {
		t.Fatalf("module = %v, want nil", module)
	}
	if class == nil || class.Name != "Worker" {
		t.Fatalf("class = %v, want Worker", class)
	}
}

func TestTopLevelClassOrModule_OwnMethodsKeepModuleAsTarget(t *testing.T) {
	// A module that defines its own methods alongside a nested class is not
	// pure namespacing -- the nested class is a private implementation
	// detail (e.g. a link-renderer helper class), not the file's real
	// target. Returning the nested class here would silently drop the
	// module's own, actually-callable methods.
	program := programFrom(t, `module Paginator
  def paginate_remote(collection); end

  class RemoteLinkRenderer
    def link; end
  end

  def paginate_turbo(collection); end
end
`)
	class, module := astutil.TopLevelClassOrModule(program)
	if class != nil {
		t.Fatalf("class = %v, want nil (must not pick the nested implementation class)", class)
	}
	if module == nil || module.Name != "Paginator" {
		t.Fatalf("module = %v, want Paginator", module)
	}
}

func TestTopLevelClassOrModule_OwnMacroCallKeepsModuleAsTarget(t *testing.T) {
	// A receiverless macro call (not just a def) at the module's own level
	// is also real content -- not pure namespacing.
	program := programFrom(t, `module WithConcern
  include Formattable

  class Internal
    def helper_method; end
  end
end
`)
	class, module := astutil.TopLevelClassOrModule(program)
	if class != nil {
		t.Fatalf("class = %v, want nil", class)
	}
	if module == nil || module.Name != "WithConcern" {
		t.Fatalf("module = %v, want WithConcern", module)
	}
}

func TestTopLevelClass_PureNamespaceDescendsToNestedClass(t *testing.T) {
	// A module with nothing but a nested class is pure namespacing --
	// descend into it, mirroring the `module Admin; class
	// ReportsController; ...; end; end` idiom.
	program := programFrom(t, `module Admin
  class ReportsController
    def index; end
  end
end
`)
	class := astutil.TopLevelClass(program)
	if class == nil || class.Name != "ReportsController" {
		t.Fatalf("class = %v, want ReportsController", class)
	}
}

func TestTopLevelClass_PureNamespaceWithConstantsDescends(t *testing.T) {
	// Namespace-level constants alongside a nested class don't disqualify
	// the descent -- they're shared values, not the module's own behavior.
	program := programFrom(t, `module Wrapper
  TYPE_A = :a
  TYPE_B = :b

  class Worker
    def call; end
  end
end
`)
	class := astutil.TopLevelClass(program)
	if class == nil || class.Name != "Worker" {
		t.Fatalf("class = %v, want Worker", class)
	}
}

func TestTopLevelClass_ContentBearingModuleDoesNotHijackLaterClass(t *testing.T) {
	// A content-bearing module preceding the real class must not hijack the
	// search -- its own nested class is a private implementation detail,
	// not the file's real target, and a real top-level class follows it.
	program := programFrom(t, `module Reportable
  def reportable?
    true
  end

  class Internal
    def helper; end
  end
end

class ReportsController < ApplicationController
  def index; end
end
`)
	class := astutil.TopLevelClass(program)
	if class == nil || class.Name != "ReportsController" {
		t.Fatalf("class = %v, want ReportsController", class)
	}
}

func TestTopLevelClass_ContentBearingModuleWrappingOnlyClassStillResolves(t *testing.T) {
	// When a content-bearing module is the *only* path to a class anywhere
	// in the file, the pure-namespace pass finds nothing and the fallback
	// pass must still descend into it -- returning the nested class
	// imperfectly beats returning nil (and thus an empty summary) for a
	// file that plainly contains a controller class.
	program := programFrom(t, `module Paginator
  def paginate(collection); end

  class RemoteLinkRenderer
    def link; end
  end
end
`)
	class := astutil.TopLevelClass(program)
	if class == nil || class.Name != "RemoteLinkRenderer" {
		t.Fatalf("class = %v, want RemoteLinkRenderer", class)
	}
}

func TestTopLevelClass_NestedClassInsideClassNotDescended(t *testing.T) {
	// A class nested inside another class (e.g. a rescued error type
	// defined inline) does not count and is not descended into -- only the
	// outer class is returned.
	program := programFrom(t, `class ReportsController < ApplicationController
  class InvalidReport < StandardError; end

  def index; end
end
`)
	class := astutil.TopLevelClass(program)
	if class == nil || class.Name != "ReportsController" {
		t.Fatalf("class = %v, want ReportsController", class)
	}
}

func TestSummaryPath_Nested(t *testing.T) {
	railsRoot := filepath.FromSlash("/rails")
	dirPath := "app/controllers"
	filePath := filepath.Join(railsRoot, "app", "controllers", "admin", "users_controller.rb")

	relPath, className := astutil.SummaryPath(filePath, railsRoot, dirPath)

	if want := "app/controllers/admin/users_controller.rb"; relPath != want {
		t.Errorf("relPath = %q, want %q", relPath, want)
	}
	if want := "Admin::UsersController"; className != want {
		t.Errorf("className = %q, want %q", className, want)
	}
}

func TestSummaryPath_OutsideRailsRoot(t *testing.T) {
	railsRoot := filepath.FromSlash("/rails")
	filePath := filepath.FromSlash("/elsewhere/users_controller.rb")

	relPath, _ := astutil.SummaryPath(filePath, railsRoot, "app/controllers")

	if relPath != filepath.ToSlash(filePath) {
		t.Errorf("relPath = %q, want the absolute filePath %q", relPath, filePath)
	}
}

func TestSummaryPath_OutsideDirPath(t *testing.T) {
	railsRoot := filepath.FromSlash("/rails")
	filePath := filepath.Join(railsRoot, "lib", "users_controller.rb")

	_, className := astutil.SummaryPath(filePath, railsRoot, "app/controllers")

	if want := "UsersController"; className != want {
		t.Errorf("className = %q, want %q (falls back to the base name)", className, want)
	}
}

func TestWalkClassBody_Visibility(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  def a; end

  private

  def b; end

  public

  def c; end
end
`)

	var defs []string
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, visibility string, _ bool) {
			defs = append(defs, def.Name+":"+visibility)
		},
	})

	want := []string{"a:public", "b:private", "c:public"}
	if !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %#v, want %#v", defs, want)
	}
}

func TestWalkClassBody_PrivateDefSingleMethodForm(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  private def a; end
  def b; end
end
`)

	var defs []string
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, visibility string, _ bool) {
			defs = append(defs, def.Name+":"+visibility)
		},
	})

	want := []string{"a:private", "b:public"}
	if !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %#v, want %#v", defs, want)
	}
}

func TestWalkClassBody_SymbolListForm(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  def a; end
  private :a, :b
  other_macro :x
end
`)

	t.Run("forwarded by default", func(t *testing.T) {
		var calls []string
		astutil.WalkClassBody(nodes, astutil.ClassBody{
			Call: func(call *parser.CallNode) {
				calls = append(calls, call.Name)
			},
		})
		want := []string{"private", "other_macro"}
		if !reflect.DeepEqual(calls, want) {
			t.Errorf("calls = %#v, want %#v", calls, want)
		}
	})

	t.Run("dropped with SkipVisibilityCalls", func(t *testing.T) {
		var calls []string
		astutil.WalkClassBody(nodes, astutil.ClassBody{
			Call: func(call *parser.CallNode) {
				calls = append(calls, call.Name)
			},
			SkipVisibilityCalls: true,
		})
		want := []string{"other_macro"}
		if !reflect.DeepEqual(calls, want) {
			t.Errorf("calls = %#v, want %#v", calls, want)
		}
	})
}

func TestWalkClassBody_NilCallbacks(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  include Bar
  BAZ = 1

  def a; end
end
`)

	// Nothing should panic when every callback is nil.
	astutil.WalkClassBody(nodes, astutil.ClassBody{})
}

func TestWalkClassBody_Const(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  LIMIT = 100
  def a; end
end
`)

	var consts []string
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Const: func(n *parser.ConstantWriteNode) {
			consts = append(consts, n.Name)
		},
	})

	want := []string{"LIMIT"}
	if !reflect.DeepEqual(consts, want) {
		t.Errorf("consts = %#v, want %#v", consts, want)
	}
}

func TestIncludedConcerns(t *testing.T) {
	framework := []string{"ActionController", "ActiveSupport"}
	tests := []struct {
		name, include string
		skipped, want []string
	}{
		{"one", "include A", framework, []string{"A"}},
		{"no arguments", "include", framework, nil},
		{"several with nested constants", "include A, B::C, ::D", nil, []string{"A", "B::C", "::D"}},
		{"repeated", "include A, A", nil, []string{"A", "A"}},
		{"trailing comma", "include A,", nil, []string{"A"}},
		{"skipped first", "include ActiveSupport::Configurable, A", framework, []string{"A"}},
		{"skipped between two", "include A, ActionController::Cookies, B", framework, []string{"A", "B"}},
		{"only skipped", "include ActionController::Cookies", framework, nil},
		{"no skipped prefixes", "include ActionController::Cookies", nil, []string{"ActionController::Cookies"}},
		{"dotted call", "include Rails.application.routes.url_helpers, A", nil, []string{"Rails.application.routes.url_helpers", "A"}},
		{"call over several lines", "include Registry.lookup(:a,\n    :b), A", nil, []string{"Registry.lookup(:a, :b)", "A"}},
		{"splat", "include *MODULES", nil, []string{"*MODULES"}},
		{"splat with a block", "include(*MODULES.select { |m| m.name }, A)", nil, []string{"*MODULES.select", "A"}},
		{"block of an argument", "include Module.new {\n    def x; end\n  }, A", nil, []string{"Module.new", "A"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, nodes := classBody(t, "class Foo\n  "+tt.include+"\nend\n")
			var calls []*parser.CallNode
			astutil.WalkClassBody(nodes, astutil.ClassBody{
				Call: func(call *parser.CallNode) {
					calls = append(calls, call)
				},
			})
			if len(calls) != 1 {
				t.Fatalf("got %d include calls, want 1", len(calls))
			}
			if got := astutil.IncludedConcerns(src, prism.ArgNodes(calls[0]), tt.skipped); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLayoutValue(t *testing.T) {
	src, nodes := classBody(t, `class Foo
  layout false
  layout "admin"
  layout :application
  layout resolve_layout
end
`)

	var calls []*parser.CallNode
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Call: func(call *parser.CallNode) {
			calls = append(calls, call)
		},
	})
	if len(calls) != 4 {
		t.Fatalf("got %d layout calls, want 4", len(calls))
	}

	tests := []struct {
		name string
		want string
	}{
		{"false literal", "false"},
		{"string", `"admin"`},
		{"symbol", ":application"},
		{"other expression", "resolve_layout"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := astutil.LayoutValue(src, prism.ArgNodes(calls[i]))
			if got != tt.want {
				t.Errorf("LayoutValue = %q, want %q", got, tt.want)
			}
		})
	}

	if got := astutil.LayoutValue(src, nil); got != "" {
		t.Errorf("LayoutValue with no args = %q, want \"\"", got)
	}
}

func TestAssocsBySymbolKey(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  before_action :check, only: [:show], if: :admin?
end
`)

	var call *parser.CallNode
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Call: func(c *parser.CallNode) { call = c },
	})
	if call == nil {
		t.Fatal("expected to find before_action call")
	}

	var assocs []*parser.AssocNode
	for _, arg := range prism.ArgNodes(call) {
		assocs = append(assocs, prism.KeywordAssocs(arg)...)
	}

	byKey := astutil.AssocsBySymbolKey(assocs)
	if _, ok := byKey["only"]; !ok {
		t.Error(`expected "only" key`)
	}
	if _, ok := byKey["if"]; !ok {
		t.Error(`expected "if" key`)
	}
	if len(byKey) != 2 {
		t.Errorf("byKey has %d entries, want 2", len(byKey))
	}
}

func TestSignature(t *testing.T) {
	src, nodes := classBody(t, `class Foo
  def bare
  end

  def with_params(a, b = 1, *rest, key:, other: 2, &block)
  end

  def multiline(
    a,
    b
  )
  end
end
`)

	var defs []*parser.DefNode
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, _ string, _ bool) { defs = append(defs, def) },
	})
	if len(defs) != 3 {
		t.Fatalf("got %d defs, want 3", len(defs))
	}

	cases := []struct {
		def  *parser.DefNode
		want string
	}{
		{defs[0], "bare"},
		{defs[1], "with_params(a, b = 1, *rest, key:, other: 2, &block)"},
		{defs[2], "multiline(a, b)"},
	}
	for _, c := range cases {
		if got := astutil.Signature(src, c.def); got != c.want {
			t.Errorf("Signature(%s) = %q, want %q", c.def.Name, got, c.want)
		}
	}
}

func TestCollectCalls_SourceOrder(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  def bar
    third_call
    if true
      first_call
    end
    second_call
  end
end
`)

	var def *parser.DefNode
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(d *parser.DefNode, _ string, _ bool) { def = d },
	})
	if def == nil {
		t.Fatal("expected to find def bar")
	}

	calls := astutil.CollectCalls(def.Body, func(call *parser.CallNode) bool {
		return call.Name == "first_call" || call.Name == "second_call" || call.Name == "third_call"
	})

	var names []string
	for _, call := range calls {
		names = append(names, call.Name)
	}
	want := []string{"third_call", "first_call", "second_call"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("names = %#v, want %#v", names, want)
	}
}

func TestCollectCalls_NoMatch(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  def bar
    baz
  end
end
`)

	var def *parser.DefNode
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(d *parser.DefNode, _ string, _ bool) { def = d },
	})
	if def == nil {
		t.Fatal("expected to find def bar")
	}

	calls := astutil.CollectCalls(def.Body, func(call *parser.CallNode) bool {
		return call.Name == "nonexistent"
	})
	if calls != nil {
		t.Errorf("calls = %#v, want nil", calls)
	}
}

func TestWalkClassBody_SingletonClass(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  def a; end

  class << self
    def b; end
  end
end
`)

	type entry struct {
		name      string
		singleton bool
	}
	var defs []entry
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, _ string, singleton bool) {
			defs = append(defs, entry{def.Name, singleton})
		},
	})

	want := []entry{{"a", false}, {"b", true}}
	if !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %#v, want %#v", defs, want)
	}
}

func TestWalkClassBody_SingletonClass_ForwardsCallsAndConsts(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  class << self
    LIMIT = 100
    attr_accessor :instance
  end
end
`)

	var consts []string
	var calls []string
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Const: func(n *parser.ConstantWriteNode) { consts = append(consts, n.Name) },
		Call:  func(call *parser.CallNode) { calls = append(calls, call.Name) },
	})

	if want := []string{"LIMIT"}; !reflect.DeepEqual(consts, want) {
		t.Errorf("consts = %#v, want %#v", consts, want)
	}
	if want := []string{"attr_accessor"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %#v, want %#v", calls, want)
	}
}

// TestWalkClassBody_SingletonClass_VisibilityDoesNotLeak pins that
// private/protected/public tracked inside a `class << self` block is local
// to it -- it neither inherits the enclosing body's visibility nor leaks its
// own back out once the block ends.
func TestWalkClassBody_SingletonClass_VisibilityDoesNotLeak(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  private

  class << self
    def b; end

    private

    def c; end
  end

  def d; end
end
`)

	type entry struct {
		name       string
		visibility string
	}
	var defs []entry
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, visibility string, _ bool) {
			defs = append(defs, entry{def.Name, visibility})
		},
	})

	want := []entry{{"b", "public"}, {"c", "private"}, {"d", "private"}}
	if !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %#v, want %#v", defs, want)
	}
}

// TestWalkClassBody_SingletonClass_NonSelfSkipped pins that `class << obj`
// (anything but bare `self`) is skipped entirely -- it declares methods on
// some other object, not the class being summarized.
func TestWalkClassBody_SingletonClass_NonSelfSkipped(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  OTHER = Object.new

  class << OTHER
    def b; end
  end
end
`)

	var defs []string
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, _ string, _ bool) { defs = append(defs, def.Name) },
	})

	if defs != nil {
		t.Errorf("defs = %#v, want nil", defs)
	}
}

func TestWalkClassBody_NamedVisibility(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  def a; end
  private def b; end
  def c; end
  protected :a, :b, "c"
  public :b
  private :unknown
  def unknown; end
  def a; end
  private a
  other.private :a
  def after; end
end
`)
	var events []string
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, visibility string, _ bool) {
			events = append(events, def.Name+":"+visibility)
		},
		Call: func(call *parser.CallNode) {
			events = append(events, call.Name)
		},
	})
	want := []string{"a:protected", "b:public", "c:protected", "protected", "public", "private", "unknown:public", "a:public", "private", "after:public"}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("events = %v, want %v", events, want)
	}
}

func TestWalkClassBody_NamedVisibilityScopes(t *testing.T) {
	_, nodes := classBody(t, `class Foo
  def show; end
  def show; end
  def self.show; end
  class << self
    def show; end
    protected :show
  end
  private :show
end
`)
	var defs []string
	astutil.WalkClassBody(nodes, astutil.ClassBody{
		Def: func(def *parser.DefNode, visibility string, singleton bool) {
			if singleton {
				visibility = "singleton:" + visibility
			}
			defs = append(defs, visibility)
		},
		SkipVisibilityCalls: true,
	})
	want := []string{"public", "private", "singleton:public", "singleton:protected"}
	if !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %v, want %v", defs, want)
	}
}

func TestWalkClassBody_VisibilityArrays(t *testing.T) {
	const body = `
  def one; end
  def two; end
  def three; end
  def four; end
  def five; end
  def six; end
  def seven; end
  def eight; end
  def nine; end
  def ten; end
  def eleven; end
  def twelve; end
  def computed; end
  private %i[one two]
  protected %w[three]
  private [:four, computed, "five"]
  private(*%i[six])
  private %i[seven]
  public %i[seven]
  protected(:eight, *%w[nine], "ten")
  NAMES = [:eleven]
  private *NAMES
  private(*%i[one], [:twelve])
  def one; end
`
	for _, singleton := range []bool{false, true} {
		src := body
		if singleton {
			src = "class << self\n" + body + "end\n"
		}
		_, nodes := classBody(t, "class Foo\n"+src+"end\n")
		var got []string
		astutil.WalkClassBody(nodes, astutil.ClassBody{
			Def: func(def *parser.DefNode, visibility string, classMethod bool) {
				if classMethod != singleton {
					t.Errorf("%s singleton = %v, want %v", def.Name, classMethod, singleton)
				}
				got = append(got, def.Name+":"+visibility)
			},
		})
		want := []string{
			"one:private", "two:private", "three:protected", "four:private", "five:private", "six:private",
			"seven:public", "eight:protected", "nine:protected", "ten:protected", "eleven:public", "twelve:public", "computed:public", "one:public",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("singleton = %v, got %v, want %v", singleton, got, want)
		}
	}
}

// classMethodCases matches the table in internal/prism/visibility_test.go, because skeleton and the other readers have to agree.
var classMethodCases = []struct{ name, body, want string }{
	{"change in a singleton block", "def self.a; end\nclass << self\nprivate :a\nend", "private self.a"},
	{"change across blocks", "class << self\ndef a; end\nend\nclass << self\nprotected :a\nend", "protected self.a"},
	{"change after a block", "class << self\ndef a; end\nend\nprivate_class_method :a", "private self.a"},
	{"instance method with the same name", "def a; end\ndef self.a; end\nclass << self\nprivate :a\nend", "public a, private self.a"},
	{"instance change leaves class method", "def a; end\ndef self.a; end\nprivate :a", "private a, public self.a"},
	{"public again", "private_class_method def self.a; end\nclass << self\npublic :a\nend", "public self.a"},
	{"public again outside", "class << self\nprivate def a; end\nend\npublic_class_method :a", "public self.a"},
	{"redefined after the change", "def self.a; end\nclass << self\nprivate :a\nend\ndef self.a; end", "private self.a, public self.a"},
	{"redefined in a block after the change", "def self.a; end\nprivate_class_method :a\nclass << self\ndef a; end\nend", "private self.a, public self.a"},
	{"redefined before the change", "def self.a; end\nclass << self\ndef a; end\nend\nprivate_class_method :a", "public self.a, private self.a"},
	{"change before the definition", "class << self\nprivate :a\nend\ndef self.a; end", "public self.a"},
	{"bare switches stay in their block", "private\nclass << self\ndef a; end\nprivate\ndef b; end\nend\nclass << self\ndef c; end\nend\ndef self.d; end\ndef e; end", "public self.a, private self.b, public self.c, public self.d, private e"},
	{"names in arrays", "def self.a; end\ndef self.b; end\ndef self.c; end\nclass << self\nprivate %i[a b]\nprotected(*%w[c])\nend", "private self.a, private self.b, protected self.c"},
	{"inline definitions", "private_class_method def self.a; end\npublic_class_method def self.b; end", "private self.a, public self.b"},
	{"other receivers", "def self.a; end\nOther.private_class_method :a\nclass << other\nprivate :a\ndef b; end\nend", "public self.a"},
	{"deeper singleton", "def self.a; end\nclass << self\nclass << self\ndef a; end\nprivate :a\nend\nend", "public self.a, private self.a"},
	{"change of a deeper singleton", "def self.a; end\nclass << self\ndef self.a; end\nprivate_class_method :a\nend", "public self.a, private self.a"},
	{"nested class", "def self.a; end\nclass Inner\nclass << self\nprivate :a\nend\nend", "public self.a"},
}

func TestWalkClassBody_ClassMethodChanges(t *testing.T) {
	for _, tt := range classMethodCases {
		t.Run(tt.name, func(t *testing.T) {
			_, nodes := classBody(t, "class Foo\n"+tt.body+"\nend\n")
			var got []string
			astutil.WalkClassBody(nodes, astutil.ClassBody{
				Def: func(def *parser.DefNode, visibility string, singleton bool) {
					name := def.Name
					if singleton {
						name = "self." + name
					}
					got = append(got, visibility+" "+name)
				},
				Call: func(call *parser.CallNode) {
					if prism.InlineDef(call) != nil {
						t.Errorf("inline definition forwarded as a call: %s", call.Name)
					}
				},
			})
			if actual := strings.Join(got, ", "); actual != tt.want {
				t.Errorf("got %s, want %s", actual, tt.want)
			}
		})
	}
}
