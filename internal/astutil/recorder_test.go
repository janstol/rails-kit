package astutil_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/source"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRecorderKeepsListsInStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.rb")
	testutil.WriteFile(t, path, "first\nsecond(\n  1\n)\n")
	p, err := astutil.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}

	recorder := astutil.NewRecorder(p.Src, "lib/example.rb")
	var entries []string
	var locations []source.Location
	for i, node := range p.Program.Statements.Body {
		recorder.Add(&entries, &locations, []string{"a", "b"}[i], node)
	}
	want := []source.Location{{Path: "lib/example.rb", StartLine: 1, EndLine: 1}, {Path: "lib/example.rb", StartLine: 2, EndLine: 4}}
	if !slices.Equal(entries, []string{"a", "b"}) || !slices.Equal(locations, want) {
		t.Errorf("entries = %v, locations = %v", entries, locations)
	}
	if got := recorder.At(p.Program.Statements.Body[1]); got != want[1] {
		t.Errorf("At = %v, want %v", got, want[1])
	}
}

func TestRecorderCountsHeredocs(t *testing.T) {
	for _, tc := range []struct {
		name, src  string
		start, end int
	}{
		{"constant", "A = <<~SQL.freeze\n  SELECT 1\nSQL\nafter\n", 1, 3},
		{"interpolated", "A = <<~SQL\n  #{x}\n  y\nSQL\nafter\n", 1, 4},
		{"command", "A = <<~`SH`\n  ls\nSH\nafter\n", 1, 3},
		{"interpolated command", "A = <<~`SH`\n  ls #{x}\nSH\nafter\n", 1, 3},
		{"two", "call(<<~A, <<~B)\n  a\nA\n  b\nB\nafter\n", 1, 5},
		{"empty", "A = <<~SQL\nSQL\nafter\n", 1, 2},
		{"endless method", "def a = <<~SQL\n  x\nSQL\nafter\n", 1, 3},
		{"inside method", "def a\n  <<~SQL\n    x\n  SQL\nend\nafter\n", 1, 5},
		{"at the end of the file", "A = <<~SQL\n  x\nSQL", 1, 3},
		{"crlf", "A = <<~SQL\r\n  x\r\nSQL\r\nafter\r\n", 1, 3},
		{"unterminated", "A = <<~SQL\n  x\n", 1, 3},
		{"append", "list << 1\nafter\n", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "example.rb")
			testutil.WriteFile(t, path, tc.src)
			p, err := astutil.ParseFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got := astutil.NewRecorder(p.Src, "a.rb").At(p.Program.Statements.Body[0])
			if got.StartLine != tc.start || got.EndLine != tc.end {
				t.Errorf("lines = %d-%d, want %d-%d", got.StartLine, got.EndLine, tc.start, tc.end)
			}
		})
	}
}
