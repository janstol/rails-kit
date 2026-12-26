package schema

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type referenceTable struct {
	Columns map[string]struct {
		Type    string  `json:"type"`
		Null    bool    `json:"null"`
		Default *string `json:"default"`
	} `json:"columns"`
	Indexes     map[string][]string `json:"indexes"`
	ForeignKeys [][]string          `json:"foreign_keys"`
}

func TestRailsReferenceSchema(t *testing.T) {
	dir := "../../testdata/rails_reference"
	file := filepath.Join(dir, "schema.rb")
	metadata, err := os.ReadFile(filepath.Join(dir, "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]referenceTable
	if err := json.Unmarshal(metadata, &want); err != nil {
		t.Fatal(err)
	}
	names := slices.Sorted(maps.Keys(want))
	if len(names) != 2 {
		t.Fatalf("expected two reference tables, got %v", names)
	}
	if got, err := ListTables(file); err != nil || !slices.Equal(got, names) {
		t.Errorf("ListTables: %v, %v, want %v", got, err, names)
	}
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseStructure(file, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings)+len(s.foreignKeyWarnings) > 0 {
		t.Fatalf("unexpected diagnostics: %v %v", s.Warnings, s.foreignKeyWarnings)
	}
	if got := slices.Sorted(maps.Keys(s.tables)); !slices.Equal(got, names) {
		t.Fatalf("tables: %v, want %v", got, names)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) { checkReferenceTable(t, s.tables[name], want[name]) })
	}
}

func checkReferenceTable(t *testing.T, table *Table, want referenceTable) {
	t.Helper()
	if len(table.Columns) != len(want.Columns) {
		t.Errorf("column count %d, want %d", len(table.Columns), len(want.Columns))
	}
	for name, c := range want.Columns {
		got := table.column(name)
		if got == nil {
			t.Errorf("missing column %s", name)
			continue
		}
		// Rails omits the implicit primary key from schema.rb. Only this SQLite integer maps to the parser's default bigint.
		typ := c.Type
		if name == "id" && typ == "integer" {
			typ = "bigint"
		}
		if got.Type.Source != typ {
			t.Errorf("%s type %q, want %q", name, got.Type.Source, typ)
		}
		if nullable := !got.NotNull; nullable != c.Null {
			t.Errorf("%s null %t, want %t", name, nullable, c.Null)
		}
		literal := ""
		if c.Default != nil {
			literal = strconv.Quote(*c.Default)
		}
		if got.Default.normalized != literal {
			t.Errorf("%s default %q, want %q", name, got.Default.normalized, literal)
		}
	}

	// Build the expected normalized index signatures from Active Record metadata, preserving column order.
	var indexes, expected []string
	for _, def := range table.Definitions {
		if def.Kind == "index" {
			indexes = append(indexes, def.normalized)
		}
	}
	for name, columns := range want.Indexes {
		var quoted []string
		for _, col := range columns {
			quoted = append(quoted, strconv.Quote(col))
		}
		expected = append(expected, fmt.Sprintf("[%s], name: %q", strings.Join(quoted, ", "), name))
	}
	slices.Sort(indexes)
	slices.Sort(expected)
	if !slices.Equal(indexes, expected) {
		t.Errorf("indexes %v, want %v", indexes, expected)
	}

	var keys [][]string
	for _, fk := range table.foreignKeys {
		if len(fk.columns) != 1 || len(fk.toColumns) != 1 {
			t.Fatalf("expected single-column foreign key, got %+v", fk)
		}
		keys = append(keys, []string{fk.columns[0], fk.toTable, fk.toColumns[0]})
	}
	slices.SortFunc(keys, slices.Compare[[]string])
	if !slices.EqualFunc(keys, want.ForeignKeys, slices.Equal[[]string]) {
		t.Errorf("foreign keys %v, want %v", keys, want.ForeignKeys)
	}
}
