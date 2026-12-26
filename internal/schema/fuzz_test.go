package schema_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/testutil"
)

func FuzzRubySchema(f *testing.F) {
	f.Add("create_table \"users\" do |t|\n t.string :name, default: [")
	f.Add("create_table \"posts\" do |t|\n t.json :data, default: " + strings.Repeat("[", 64) + "0" + strings.Repeat("]", 64) + "\nend")
	f.Add("create_join_table :posts, :tags")
	fuzzSchema(f, "schema.rb")
}

func FuzzSQLSchema(f *testing.F) {
	f.Add("CREATE TABLE public.users (id int); CREATE TABLE audit.users (id int);")
	f.Add("CREATE TABLE \"broken\" (name text DEFAULT '")
	f.Add("CREATE TABLE posts (id int DEFAULT " + strings.Repeat("(", 64) + "1" + strings.Repeat(")", 64) + ");")
	fuzzSchema(f, "structure.sql")
}

func fuzzSchema(f *testing.F, filename string) {
	f.Add(testutil.FuzzSeed(f, filepath.Join("../../testdata/db", filename)))
	f.Add("")
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 8<<10 {
			t.Skip()
		}
		testutil.Repeat(t, func() (*schema.Structure, error) {
			return schema.ParseStructure(filename, []byte(src))
		})

		// The display parser supports a different subset of the input.
		path := filepath.Join(t.TempDir(), filename)
		testutil.WriteFile(t, path, src)
		a, b := testutil.Repeat(t, func() (*schema.Schema, error) { return schema.Parse(path) })
		if a == nil {
			return
		}
		names := a.ListTables()
		if !slices.Equal(names, b.ListTables()) {
			t.Fatal("inconsistent table names")
		}
		for _, name := range names {
			if !a.HasTable(name) || !b.HasTable(name) {
				t.Fatalf("listed table %q missing from lookup", name)
			}
		}
		left, errA := a.ExtractTables(names)
		right, errB := b.ExtractTables(names)
		if left != right || fmt.Sprint(errA) != fmt.Sprint(errB) {
			t.Fatalf("inconsistent table extraction: %q (%v) and %q (%v)", left, errA, right, errB)
		}
	})
}
