package schema

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/prism"
)

// Directions of a Reference, relative to the table it is listed for.
const (
	Outgoing = "outgoing"
	Self     = "self"
	Incoming = "incoming"
)

// Reference is a relationship between two tables. It points from the table that holds the key to the table it refers to. Column lists are empty, never nil, if the columns are unknown.
type Reference struct {
	Direction   string   `json:"direction"`
	FromTable   string   `json:"from_table"`
	FromColumns []string `json:"from_columns"`
	ToTable     string   `json:"to_table"`
	ToColumns   []string `json:"to_columns"`
	Inferred    bool     `json:"inferred"`
	Name        string   `json:"name,omitempty"`
	OnDelete    string   `json:"on_delete,omitempty"`

	from, to string // table keys
	line     int
}

// TableReferences lists the relationships of one table: outgoing, then to itself, then incoming.
type TableReferences struct {
	Name       string      `json:"name"`
	References []Reference `json:"references"`
}

// foreignKey is a declared constraint.
type foreignKey struct {
	name             string
	columns          []string // nil if schema.rb leaves out the column
	toTable, toShort string   // as returned by tableName
	toColumns        []string // nil for the primary key of the referenced table
	onDelete         string
	line             int // set for schema.rb only
}

// joinTable holds what create_join_table says about the two columns that it adds.
type joinTable struct {
	tables     []string
	columnType Value
}

// References returns the relationships of the named tables, in the order given. Unknown and ambiguous names are returned as a *LookupError. The warnings describe what is missing from the result, also if there is an error.
func (s *Structure) References(names []string, p *pluralize.Pluralizer) ([]TableReferences, []prism.Diagnostic, error) {
	warnings := slices.Concat(s.Warnings, s.foreignKeyWarnings)
	slices.SortStableFunc(warnings, func(a, b prism.Diagnostic) int { return cmp.Compare(a.Line, b.Line) })
	keys, err := s.names.resolve(names)
	if err != nil {
		return nil, warnings, err
	}

	columns := make(map[string][]*Column, len(s.tables))
	for key, table := range s.tables {
		columns[key] = append(slices.Clone(table.Columns), table.joinColumns(p)...)
	}
	all := s.declaredReferences(columns, p)
	all = append(all, s.inferredReferences(columns, all, p)...)
	slices.SortStableFunc(all, compareReferences)

	result := make([]TableReferences, len(keys))
	warned := make(map[int]bool)
	for i, key := range keys {
		result[i] = TableReferences{Name: s.names.displayName(key), References: []Reference{}}
		groups := make(map[string][]Reference)
		for _, ref := range all {
			switch {
			case ref.from == key && ref.to == key:
				ref.Direction = Self
			case ref.from == key:
				ref.Direction = Outgoing
			case ref.to == key:
				ref.Direction = Incoming
			default:
				continue
			}
			groups[ref.Direction] = append(groups[ref.Direction], ref)
			if len(ref.FromColumns) == 0 && !warned[ref.line] {
				warned[ref.line] = true
				warnings = append(warnings, prism.Diagnostic{
					Line:    ref.line,
					Message: fmt.Sprintf("add_foreign_key does not name its column, and no column of %s matches the table name %s. If its plural is irregular, add it to plurals in .rails-kit.yml", ref.FromTable, ref.ToTable),
				})
			}
		}
		for _, direction := range []string{Outgoing, Self, Incoming} {
			result[i].References = append(result[i].References, groups[direction]...)
		}
	}
	return result, warnings, nil
}

func compareReferences(a, b Reference) int {
	if a.Inferred != b.Inferred {
		if b.Inferred {
			return -1
		}
		return 1
	}
	return cmp.Or(
		strings.Compare(a.FromTable, b.FromTable),
		slices.Compare(a.FromColumns, b.FromColumns),
		strings.Compare(a.Name, b.Name),
		strings.Compare(a.ToTable, b.ToTable),
	)
}

func (s *Structure) newReference(from, to string) Reference {
	return Reference{
		FromTable: s.names.displayName(from), FromColumns: []string{},
		ToTable: s.names.displayName(to), ToColumns: []string{},
		from: from, to: to,
	}
}

func (s *Structure) declaredReferences(columns map[string][]*Column, p *pluralize.Pluralizer) []Reference {
	var refs []Reference
	for _, from := range sortedKeys(s.tables) {
		for _, fk := range s.tables[from].foreignKeys {
			ref := s.newReference(from, s.names.sqlOwner(fk.toTable, fk.toShort))
			ref.Name, ref.OnDelete, ref.line = fk.name, fk.onDelete, fk.line
			ref.FromColumns = append(ref.FromColumns, fk.columns...)
			if fk.columns == nil && len(fk.toColumns) == 1 {
				_, short := s.splitKey(ref.to)
				if column := conventionalColumn(columns[from], short, p); column != "" {
					ref.FromColumns = []string{column}
				}
			}
			ref.ToColumns = append(ref.ToColumns, fk.toColumns...)
			if table := s.tables[ref.to]; fk.toColumns == nil && table != nil {
				ref.ToColumns = append(ref.ToColumns, table.primaryKey...)
			}
			refs = append(refs, ref)
		}
	}
	return refs
}

// conventionalColumn returns the column that Rails uses by default for a foreign key to table, or an empty string if there is none.
func conventionalColumn(columns []*Column, table string, p *pluralize.Pluralizer) string {
	for _, form := range singularForms(table, p) {
		for _, column := range columns {
			if strings.EqualFold(column.Name, form+"_id") {
				return column.Name
			}
		}
	}
	return ""
}

var reSingularWithoutES = regexp.MustCompile(`(?:ss|x|ch|sh|bus|status|alias|[^h]o)es$`)

// singularForms returns possible singular forms of a table name, the most likely one first. It covers more words than Pluralizer.Singularize, which returns only one form and gives "cas" for "cases".
func singularForms(table string, p *pluralize.Pluralizer) []string {
	var forms []string
	if singular, ok := p.IrregularSingular(table); ok {
		forms = append(forms, singular)
	}
	start := strings.LastIndex(table, "_") + 1
	if singular, ok := p.IrregularSingular(table[start:]); ok {
		forms = append(forms, table[:start]+singular)
	}
	if stem, ok := strings.CutSuffix(table, "ies"); ok && !strings.HasSuffix(table, "movies") {
		forms = append(forms, stem+"y")
	}
	if reSingularWithoutES.MatchString(table) {
		forms = append(forms, strings.TrimSuffix(table, "es"))
	}
	return append(forms, strings.TrimSuffix(table, "s"), strings.TrimSuffix(table, "es"), table)
}

// joinColumns returns the columns that create_join_table adds. The file does not contain their names, so prefer a form that an index or key of the table mentions.
func (t *Table) joinColumns(p *pluralize.Pluralizer) []*Column {
	if t.join == nil {
		return nil
	}
	var mentioned []*Column
	for _, definition := range t.Definitions {
		for _, name := range reQuotedName.FindAllStringSubmatch(definition.normalized, -1) {
			mentioned = append(mentioned, &Column{Name: name[1]})
		}
	}
	columns := make([]*Column, len(t.join.tables))
	for i, table := range t.join.tables {
		_, short := splitRubyName(table)
		name := conventionalColumn(mentioned, short, p)
		if name == "" {
			name = singularForms(short, p)[0] + "_id"
		}
		columns[i] = &Column{Name: name, Type: t.join.columnType}
	}
	return columns
}

var reQuotedName = regexp.MustCompile(`"(\w+)"`)

// inferredReferences returns relationships that the schema does not declare but a column name such as user_id suggests.
func (s *Structure) inferredReferences(columns map[string][]*Column, declared []Reference, p *pluralize.Pluralizer) []Reference {
	byShort := make(map[string][]string)
	for key := range s.tables {
		_, short := s.splitKey(key)
		byShort[short] = append(byShort[short], key)
	}
	declaredFrom := make(map[string][]Reference)
	for _, ref := range declared {
		declaredFrom[ref.from] = append(declaredFrom[ref.from], ref)
	}

	var refs []Reference
	for from, table := range s.tables {
		if table.partition {
			// pg_dump writes the foreign keys of a partition only for its parent table, so nothing is known about missing ones.
			continue
		}
		schemaName, _ := s.splitKey(from)
		for _, column := range columns[from] {
			name, ok := strings.CutSuffix(column.Name, "_id")
			if !ok || name == "" || findColumn(columns[from], name+"_type") != nil {
				continue
			}
			to := referencedTable(byShort, schemaName, name, p)
			id := findColumn(columns[to], "id")
			if id == nil || referenceType(column) != referenceType(id) {
				continue
			}
			if slices.ContainsFunc(declaredFrom[from], func(ref Reference) bool { return ref.covers(column.Name, to) }) {
				continue
			}
			ref := s.newReference(from, to)
			ref.FromColumns, ref.ToColumns, ref.Inferred = []string{column.Name}, []string{"id"}, true
			refs = append(refs, ref)
		}
	}
	return refs
}

// covers reports whether a declared reference already says what column refers to. A column of a composite key can also refer to another table on its own. If the columns are unknown, column can be one of them.
func (r Reference) covers(column, to string) bool {
	if len(r.FromColumns) == 0 {
		return r.to == to
	}
	return slices.Contains(r.FromColumns, column) && (len(r.FromColumns) == 1 || r.to == to)
}

// referencedTable returns the key of the table whose name is the plural of name, or an empty string. A table in the given PostgreSQL schema wins, otherwise the name must be unique.
func referencedTable(byShort map[string][]string, schemaName, name string, p *pluralize.Pluralizer) string {
	start := strings.LastIndex(name, "_") + 1
	for _, plural := range []string{p.Pluralize(name), name[:start] + p.Pluralize(name[start:])} {
		keys := byShort[plural]
		if key := schemaName + "." + plural; slices.Contains(keys, key) {
			return key
		}
		if len(keys) == 1 {
			return keys[0]
		}
		if len(keys) > 1 {
			break
		}
	}
	return ""
}

var (
	reTypeLimit    = regexp.MustCompile(`\s*\([^)]*\)`)
	reIntegerTypes = regexp.MustCompile(`^(?:(?:tiny|small|medium|big)?int(?:eger)?|int[248]|(?:small|big)?serial|primary_key)$`)
)

// referenceType returns the type of a column for comparing both sides of a reference, without limits and with one name for all integer types.
func referenceType(column *Column) string {
	name := reTypeLimit.ReplaceAllString(strings.ToLower(column.Type.Source), "")
	if reIntegerTypes.MatchString(name) {
		name = "integer"
	}
	if column.Options["array"].normalized == "true" {
		name += "[]"
	}
	return name
}

func findColumn(columns []*Column, name string) *Column {
	return (&Table{Columns: columns}).column(name)
}

// splitKey splits a table key into the PostgreSQL schema, which can be empty, and the table name.
func (s *Structure) splitKey(key string) (schemaName, short string) {
	if short, ok := s.names.shortNames[key]; ok {
		return strings.TrimSuffix(strings.TrimSuffix(key, short), "."), short
	}
	return splitRubyName(key)
}

// splitRubyName splits names such as "audit.users". Rails writes them to schema.rb if it dumps several PostgreSQL schemas.
func splitRubyName(name string) (schemaName, short string) {
	if before, after, ok := strings.Cut(name, "."); ok {
		return before, after
	}
	return "", name
}
