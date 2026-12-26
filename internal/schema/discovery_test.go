package schema

import (
	"os"
	"strings"
	"testing"
)

func TestDumpMatchesPrism(t *testing.T) {
	fixture, err := os.ReadFile("../../testdata/db/schema.rb")
	if err != nil {
		t.Fatal(err)
	}
	const mixed = `# create_table :fake
  create_table 'users', force: :cascade do |t|
    t.string :email
  end
  create_join_table :users, "posts" do |t|
  end
  add_index :users, ['email'], unique: true
  add_foreign_key "posts", 'users'`
	for _, src := range [][]byte{fixture, []byte(mixed), []byte(strings.ReplaceAll(mixed, "\n", "\r\n"))} {
		spans, ok := scanDump(src)
		if !ok {
			t.Fatal("expected fast path")
		}
		r := rubyReader{src: src, Structure: newStructure()}
		calls, err := r.discover(true)
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != len(spans) {
			t.Fatalf("Prism found %d calls, scanner found %d", len(calls), len(spans))
		}
		for i, d := range calls {
			if spans[i] != d.rubySpan {
				t.Errorf("scanner %+v, Prism %+v", spans[i], d.rubySpan)
			}
		}
	}
}

func TestRubyDiscoverySkipsComputedAndQuotedCalls(t *testing.T) {
	src := []byte(`create_table "real" do |t|
end
note = <<~TEXT
  create_table "fake" do |t|
  end
TEXT
=begin
create_table :hidden
=end
create_table "prefix_#{name}"
create_join_table :a, :b, table_name: computed
add_index table_name, :id
add_foreign_key source, :real
`)
	s, err := parseRubySchema(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.ListTables(); len(got) != 1 || got[0] != "real" {
		t.Errorf("tables: %v", got)
	}
	structure, err := parseRubyStructure(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(structure.tables) != 1 || structure.tables["real"] == nil || len(structure.Warnings) != 4 {
		t.Errorf("tables %v, warnings %v", structure.tables, structure.Warnings)
	}
}

func TestRubyDiscoveryRecoversOnlyForDisplay(t *testing.T) {
	const block = "  create_table(:events) do |t|\n    t.string 'name'\n  end # keep\n"
	src := []byte(block + "broken(\n")
	s, err := parseRubySchema(src)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ExtractTables([]string{"events"}); err != nil || got != block {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := parseRubyStructure(src); err == nil || !strings.Contains(err.Error(), "Ruby syntax error") {
		t.Fatalf("expected syntax error, got %v", err)
	}
}
