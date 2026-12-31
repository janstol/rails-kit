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
