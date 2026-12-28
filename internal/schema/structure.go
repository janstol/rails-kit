package schema

import (
	"bytes"
	"strings"

	"github.com/janstol/rails-kit/internal/prism"
)

// Structure is a schema file parsed into columns and definitions. Parse keeps the raw text of each table instead and is much cheaper, so it stays the source for listing and printing tables.
type Structure struct {
	// Warnings describe statements that could not be read.
	Warnings []prism.Diagnostic

	foreignKeyWarnings []prism.Diagnostic // foreign keys that only References cannot use

	names  *Schema // table names only
	tables map[string]*Table
}

// Table is a table with its columns in source order. Options are table-level settings such as a comment.
type Table struct {
	Columns     []*Column
	Options     map[string]Value
	Definitions []Definition

	// Used by References only. Definitions has the same keys as text.
	foreignKeys []foreignKey
	primaryKey  []string   // set for structure.sql only
	partition   bool       // set for structure.sql only
	join        *joinTable // set for create_join_table only
}

// Column is a table column. Default is the zero Value if the column has none or it is null.
type Column struct {
	Name    string
	Type    Value
	NotNull bool
	Default Value
	Options map[string]Value
}

// Definition is an index, key or constraint. Kind is a word such as "index" or "foreign_key".
type Definition struct {
	Kind string
	Value
}

// Value is a piece of source text. Two values that differ only in formatting have the same normalized form.
type Value struct {
	Source     string
	normalized string
}

// ParseStructure parses the contents of a schema file. The format is detected from the extension of filename, as in Parse. The file itself is not read, so src can come from anywhere, for example from Git.
func ParseStructure(filename string, src []byte) (*Structure, error) {
	src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	if strings.HasSuffix(filename, ".sql") {
		return parseSQLStructure(src)
	}
	return parseRubyStructure(src)
}

func newStructure() *Structure {
	return &Structure{
		names:  newNameIndex(),
		tables: make(map[string]*Table),
	}
}

// newNameIndex returns a Schema that only knows table names, for resolve and displayName.
func newNameIndex() *Schema {
	return &Schema{
		tables:     make(map[string]bool),
		shortNames: make(map[string]string),
		byShort:    make(map[string][]string),
	}
}

// HasTable reports whether name is a table, as Schema.HasTable does.
func (s *Structure) HasTable(name string) bool { return s.names.HasTable(name) }

// TableColumns is a read-only view of the columns of one table.
type TableColumns struct {
	Name string // as listed by Schema.ListTables

	// Complete is false if the table can have columns that were not read, such as inherited ones or those with a computed name.
	Complete bool
	// OtherSchema is set if the table was requested without its PostgreSQL schema and is not in public. Whether Rails finds it depends on the search path.
	OtherSchema bool

	table *Table
}

// Columns looks up one table. An unknown or ambiguous name is returned as a *LookupError.
func (s *Structure) Columns(name string) (TableColumns, error) {
	keys, err := s.names.resolve([]string{name})
	if err != nil {
		return TableColumns{}, err
	}
	key := keys[0]
	return TableColumns{
		Name:        s.names.displayName(key),
		Complete:    s.tables[key].complete(),
		OtherSchema: key != name && key != "public."+name,
		table:       s.tables[key],
	}, nil
}

// Column reports whether the table has the column and whether it is NOT NULL.
func (c TableColumns) Column(name string) (notNull, found bool) {
	if column := c.table.column(name); column != nil {
		return column.NotNull, true
	}
	return false, false
}

// complete reports whether Columns has every column of the table. The other statements in a table are kept as definitions, so one of an unknown kind can add columns, such as t.timestamps.
func (t *Table) complete() bool {
	if len(t.Columns) == 0 || t.join != nil {
		return false
	}
	for _, option := range []string{"inherits", "of"} {
		if _, ok := t.Options[option]; ok {
			return false
		}
	}
	for _, c := range t.Columns {
		if c.Type.Source == "references" || c.Type.Source == "belongs_to" { // adds a column with another name
			return false
		}
	}
	for _, d := range t.Definitions {
		switch d.Kind {
		case "index", "primary_key", "foreign_key", "check_constraint", "unique_constraint", "exclusion_constraint", "not_null_constraint", "partition":
		default:
			return false
		}
	}
	return true
}

func (t *Table) column(name string) *Column {
	for _, c := range t.Columns {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (t *Table) define(kind string, value Value) {
	t.Definitions = append(t.Definitions, Definition{Kind: kind, Value: value})
}
