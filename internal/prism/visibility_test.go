package prism_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/testutil"
)

func skeletonFile(t *testing.T, src string) prism.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.rb")
	testutil.WriteFile(t, path, src)
	files, err := (prism.Runner{}).ParseFiles(t.Context(), []string{path})
	if err != nil {
		t.Fatal(err)
	}
	if len(files[0].ParseErrors) != 0 {
		t.Fatal(files[0].ParseErrors)
	}
	return files[0]
}

func checkVisibility(t *testing.T, methods []prism.Method, want string) {
	t.Helper()
	var got []string
	for _, m := range methods {
		name := m.Name
		if m.Singleton {
			name = "self." + name
		}
		got = append(got, m.Visibility+" "+name)
	}
	if actual := strings.Join(got, ", "); actual != want {
		t.Errorf("methods = %s, want %s", actual, want)
	}
}

func TestSkeletonVisibility(t *testing.T) {
	const body = `
def a; end
def b; end
private :b
private def c; end
def b; end
def d; end
protected %i[a d]
protected :missing
def missing; end
private
def f; end
public def g; end
def h; end
public :h
def i; end
protected def j; end
public *[:j, "c"]
`
	const want = "protected a, private b, public c, public b, protected d, public missing, private f, public g, public h, private i, public j"
	file := skeletonFile(t, body+"module Outer\n"+body+"class Inner\n"+body+"class << self\n"+body+"end\nend\nend")
	checkVisibility(t, file.Methods, want)
	outer := file.Modules[0]
	checkVisibility(t, outer.Methods, want)
	singleton := strings.NewReplacer(", ", ", ", " ", " self.").Replace(want)
	checkVisibility(t, outer.Classes[0].Methods, want+", "+singleton)
}

func TestSkeletonClassMethodVisibility(t *testing.T) {
	file := skeletonFile(t, `class Example
  def e; end
  def self.e; end
  private_class_method :e
  private
  def self.s; end
  private def self.w; end
  private_class_method def self.y; end
  public_class_method def self.z; end
  class << self
    def from_block; end
    private def hidden; end
  end
  private_class_method %i[from_block z]
  public_class_method "hidden"
  def self.e; end
  def last; end
end`)
	class := file.Classes[0]
	checkVisibility(t, class.Methods, "public e, private self.e, public self.s, public self.w, private self.y, private self.z, private self.from_block, public self.hidden, public self.e, private last")
	if len(class.Calls) != 3 {
		t.Fatalf("calls = %#v", class.Calls)
	}
}

func TestSkeletonInlineDefHasNoBody(t *testing.T) {
	file := skeletonFile(t, `private(
  def compute(first,
              second)
    secret_body
  end
)
protected def quick = secret_body
`)
	checkVisibility(t, file.Methods, "private compute, protected quick")
	first, last := file.Methods[0], file.Methods[1]
	if first.StartLine != 2 || first.EndLine != 5 || strings.Join(strings.Fields(first.Params), " ") != "first, second" || last.StartLine != 7 || last.EndLine != 7 {
		t.Errorf("unexpected signatures or lines: %#v", file.Methods)
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Calls) != 0 || strings.Contains(string(data), "secret_body") || strings.Contains(prism.Format(file), "secret_body") {
		t.Errorf("inline method leaked into output: %s", data)
	}
}

func TestSkeletonKeepsNamedVisibilityCalls(t *testing.T) {
	file := skeletonFile(t, "def b; end\nprivate :b\n")
	if len(file.Calls) != 1 || file.Calls[0].Source != "private :b" {
		t.Errorf("calls = %#v", file.Calls)
	}
}

// classMethodCases are class bodies with the visibility each method ends up with.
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

func TestSkeletonClassMethodChanges(t *testing.T) {
	for _, tt := range classMethodCases {
		t.Run(tt.name, func(t *testing.T) {
			file := skeletonFile(t, "class Example\n"+tt.body+"\nend\n")
			checkVisibility(t, file.Classes[0].Methods, tt.want)
			for _, call := range file.Classes[0].Calls {
				if strings.Contains(call.Source, "def ") {
					t.Errorf("inline definition listed as a call: %s", call.Source)
				}
			}
		})
	}
}
