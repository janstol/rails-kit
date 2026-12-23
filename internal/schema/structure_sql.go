package schema

import (
	"errors"
	"maps"
	"slices"
	"strings"
)

var errUnsupportedSQL = errors.New("only PostgreSQL is supported for structure.sql, and this file looks like a MySQL or SQLite dump")

func parseSQLStructure(src []byte) (*Structure, error) {
	statements, err := scanSQL(src)
	// Checked before the scan error, because MySQL strings can confuse the scanner.
	if slices.ContainsFunc(statements, isUnsupportedCreateTable) {
		return nil, errUnsupportedSQL
	}
	if err != nil {
		return nil, err
	}

	s := newStructure()
	for _, statement := range statements {
		if name, unlogged, ok := sqlCreateTable(statement); ok {
			s.readSQLTable(name, unlogged)
		}
	}
	for _, statement := range statements {
		switch {
		case statement.match("ALTER", "TABLE"):
			s.readSQLAlterTable(statement[2:])
		case statement.match("CREATE", "INDEX"), statement.match("CREATE", "UNIQUE", "INDEX"):
			s.readSQLIndex(statement)
		case statement.match("COMMENT", "ON"):
			s.readSQLComment(statement[2:])
		}
	}
	return s, nil
}

// sqlCreateTable returns the tokens of a CREATE TABLE statement from the table name on.
func sqlCreateTable(statement sqlTokens) (rest sqlTokens, unlogged, ok bool) {
	if statement.match("CREATE", "UNLOGGED", "TABLE") {
		return statement[3:], true, true
	}
	if statement.match("CREATE", "TABLE") {
		return statement[2:], false, true
	}
	return nil, false, false
}

func isUnsupportedCreateTable(statement sqlTokens) bool {
	rest, _, ok := sqlCreateTable(statement)
	return ok && (rest.match("IF", "NOT", "EXISTS") || slices.ContainsFunc(rest, func(t sqlToken) bool { return t.is("`") }))
}

// sqlOwner returns the table that a statement belongs to and the remaining tokens. The table is nil if it is internal or not a table, such as a materialized view.
func (s *Structure) sqlOwner(name sqlTokens) (*Table, sqlTokens) {
	key, short, rest := name.after("IF", "EXISTS").after("ONLY").tableName()
	return s.tables[s.names.sqlOwner(key, short)], rest
}

func (s *Structure) readSQLTable(tokens sqlTokens, unlogged bool) {
	key, short, rest := tokens.tableName()
	if key == "" || isInternalTable(short) {
		return
	}
	table := &Table{Options: make(map[string]Value)}
	s.names.addSQLTable(key, short)
	s.tables[key] = table
	if unlogged {
		table.Options["unlogged"] = Value{Source: "true", normalized: "true"}
	}

	if rest.match("(") {
		end := rest.index(1, func(i int) bool { return rest[i].is(")") })
		items := rest[1:end].splitCommas()
		for _, item := range items {
			if len(item) > 0 && !isSQLConstraint(item) {
				table.readSQLColumn(item)
			}
		}
		for _, item := range items {
			if isSQLConstraint(item) {
				table.addSQLConstraint(item)
			}
		}
		rest = rest[min(end+1, len(rest)):]
	}

	// Clauses after the column list, such as PARTITION BY RANGE (created_at) or WITH (fillfactor='70').
	clause := func(i int) bool {
		return slices.ContainsFunc([]string{"PARTITION", "INHERITS", "USING", "WITH", "TABLESPACE"}, rest[i].is)
	}
	for len(rest) > 0 {
		end := rest.index(1, clause)
		addSQLOption(table.Options, strings.ToLower(rest[0].text), rest[1:end].value())
		rest = rest[end:]
	}
}

// sqlConstraintKind returns the kind of a table constraint, or an empty string if tokens are something else.
func sqlConstraintKind(tokens sqlTokens) string {
	if tokens.match("CONSTRAINT") && len(tokens) > 2 {
		tokens = tokens[2:]
	}
	switch {
	case tokens.match("PRIMARY", "KEY"):
		return "primary_key"
	case tokens.match("FOREIGN", "KEY"):
		return "foreign_key"
	case tokens.match("UNIQUE"):
		return "unique_constraint"
	case tokens.match("CHECK"):
		return "check_constraint"
	case tokens.match("EXCLUDE", "USING"), tokens.match("EXCLUDE", "("):
		return "exclusion_constraint"
	case tokens.match("NOT", "NULL"):
		return "not_null_constraint"
	case tokens.match("LIKE"):
		return "like"
	}
	return ""
}

func isSQLConstraint(tokens sqlTokens) bool { return sqlConstraintKind(tokens) != "" }

func (t *Table) addSQLConstraint(tokens sqlTokens) {
	kind := sqlConstraintKind(tokens)
	if kind == "not_null_constraint" {
		// NOT NULL column, with nothing after it such as NOT VALID.
		name := tokens
		if tokens.match("CONSTRAINT") {
			name = tokens[2:]
		}
		if name = name[2:]; len(name) == 1 {
			if column := t.column(unquoteSQLIdent(name[0].text)); column != nil {
				column.NotNull = true
				return
			}
		}
	}
	t.define(kind, tokens.value())
	t.readSQLKey(tokens, "")
}

// readSQLKey reads a primary or foreign key from a table constraint or, if column is not empty, from a constraint of that column. Other constraints are ignored.
func (t *Table) readSQLKey(tokens sqlTokens, column string) {
	fk := foreignKey{}
	if tokens.match("CONSTRAINT") && len(tokens) > 2 {
		fk.name = unquoteSQLIdent(tokens[1].text)
		tokens = tokens[2:]
	}
	if column != "" {
		fk.columns = []string{column}
	}
	switch {
	case tokens.match("PRIMARY", "KEY"):
		if t.primaryKey = fk.columns; column == "" {
			t.primaryKey, _ = tokens[2:].columnNames()
		}
		return
	case tokens.match("FOREIGN", "KEY"):
		fk.columns, tokens = tokens[2:].columnNames()
	}
	if !tokens.match("REFERENCES") {
		return
	}
	fk.toTable, fk.toShort, tokens = tokens[1:].tableName()
	fk.toColumns, tokens = tokens.columnNames()
	action := tokens[tokens.index(0, func(i int) bool { return tokens[i:].match("ON", "DELETE") }):].after("ON", "DELETE")
	switch {
	case action.match("CASCADE"):
		fk.onDelete = "cascade"
	case action.match("RESTRICT"):
		fk.onDelete = "restrict"
	case action.match("SET", "NULL"):
		fk.onDelete = "nullify"
	case action.match("SET", "DEFAULT"):
		fk.onDelete = "set_default"
	}
	t.foreignKeys = append(t.foreignKeys, fk)
}

// columnNames reads a list of column names in parentheses and returns the remaining tokens. The names are nil if there is no list.
func (ts sqlTokens) columnNames() ([]string, sqlTokens) {
	if !ts.match("(") {
		return nil, ts
	}
	end := ts.index(1, func(i int) bool { return ts[i].is(")") })
	var names []string
	for _, item := range ts[1:end].splitCommas() {
		// The last column of a temporal key is written as PERIOD valid_at in a foreign key and as valid_at WITHOUT OVERLAPS in a primary key.
		if len(item) > 1 {
			item = item.after("PERIOD")
		}
		if len(item) > 0 {
			names = append(names, unquoteSQLIdent(item[0].text))
		}
	}
	return names, ts[min(end+1, len(ts)):]
}

// readSQLColumn reads a column from the column list: its name, its type and then clauses such as DEFAULT 0 or NOT NULL.
func (t *Table) readSQLColumn(tokens sqlTokens) {
	column := &Column{Name: unquoteSQLIdent(tokens[0].text), Options: make(map[string]Value)}
	rest := tokens[1:]
	end := rest.nextColumnClause()
	column.Type = rest[:end].value()
	for rest = rest[end:]; len(rest) > 0; rest = rest[end:] {
		end = rest.nextColumnClause()
		column.addSQLClause(rest[:end])
		t.readSQLKey(rest[:end], column.Name)
	}
	t.Columns = append(t.Columns, column)
}

// nextColumnClause returns the position where the next column clause starts. The type or clause at the start of ts does not count.
func (ts sqlTokens) nextColumnClause() int {
	first := 1
	switch {
	case ts.match("CONSTRAINT"):
		first = 3 // CONSTRAINT name NOT NULL
	case ts.match("NOT", "NULL"), ts.match("DEFAULT"):
		first = 2
	case ts.match("GENERATED", "BY", "DEFAULT"):
		first = 3
	}
	return ts.index(0, func(i int) bool {
		if i < first {
			return false
		}
		token := ts[i]
		switch {
		case token.is("NOT"):
			return ts[i:].match("NOT", "NULL")
		case token.is("NULL"), token.is("DEFAULT"):
			return !ts[i-1].is("SET") // ON DELETE SET NULL
		}
		return slices.ContainsFunc([]string{"COLLATE", "GENERATED", "CONSTRAINT", "PRIMARY", "UNIQUE", "REFERENCES", "CHECK", "STORAGE", "COMPRESSION"}, token.is)
	})
}

func (c *Column) addSQLClause(clause sqlTokens) {
	keyword := clause
	if clause.match("CONSTRAINT") && len(clause) > 2 {
		keyword = clause[2:]
	}
	switch {
	case keyword.match("NOT", "NULL") && len(keyword) == 2:
		c.NotNull = true
	case keyword.match("NULL"):
	case keyword.match("DEFAULT"):
		c.setSQLDefault(keyword[1:])
	case keyword.match("COLLATE"), keyword.match("GENERATED"), keyword.match("STORAGE"), keyword.match("COMPRESSION"):
		c.Options[strings.ToLower(keyword[0].text)] = keyword[1:].value()
	default:
		// A constraint of this column, with its name if it has one.
		if keyword.match("PRIMARY", "KEY") {
			c.NotNull = true
		}
		addSQLOption(c.Options, "constraint", clause.value())
	}
}

// addSQLOption adds value to an option that can be given several times.
func addSQLOption(options map[string]Value, name string, value Value) {
	if existing, ok := options[name]; ok {
		value.Source = existing.Source + " " + value.Source
		value.normalized = existing.normalized + " " + value.normalized
	}
	options[name] = value
}

func (c *Column) setSQLDefault(expression sqlTokens) {
	c.Default = expression.value()
	if expression.match("NULL") && (len(expression) == 1 || expression.match("NULL", ":", ":")) {
		c.Default = Value{}
	}
}

func (s *Structure) readSQLAlterTable(tokens sqlTokens) {
	table, rest := s.sqlOwner(tokens)
	if table == nil {
		return
	}
	for _, action := range rest.splitCommas() {
		switch {
		case action.match("ADD") && isSQLConstraint(action[1:]):
			table.addSQLConstraint(action[1:])
		case action.match("ATTACH", "PARTITION"):
			table.define("partition", action[2:].value())
			if partition, _ := s.sqlOwner(action[2:]); partition != nil {
				partition.partition = true
			}
		case action.match("ALTER"):
			action = action[1:].after("COLUMN")
			if len(action) < 2 {
				continue
			}
			if column := table.column(unquoteSQLIdent(action[0].text)); column != nil {
				column.alterSQL(action[1:])
			}
		}
	}
}

func (c *Column) alterSQL(action sqlTokens) {
	switch {
	case action.match("SET", "DEFAULT"):
		c.setSQLDefault(action[2:])
	case action.match("SET", "NOT", "NULL"):
		c.NotNull = true
	case action.match("ADD", "GENERATED"):
		c.Options["generated"] = action[2:].value()
	case action.match("SET", "("):
		addSQLOption(c.Options, "options", action[1:].value())
	case action.match("SET") && len(action) > 2:
		// SET STORAGE, SET STATISTICS, SET COMPRESSION
		c.Options[strings.ToLower(action[1].text)] = action[2:].value()
	}
}

func (s *Structure) readSQLIndex(statement sqlTokens) {
	on := statement.index(0, func(i int) bool { return statement[i].is("ON") })
	if on == len(statement) {
		return
	}
	if table, _ := s.sqlOwner(statement[on+1:]); table != nil {
		table.define("index", statement.value())
	}
}

// readSQLComment reads the comments of tables and columns.
func (s *Structure) readSQLComment(tokens sqlTokens) {
	is := tokens.index(0, func(i int) bool { return tokens[i].is("IS") })
	if is == len(tokens) {
		return
	}
	target, text := tokens[1:is], tokens[is+1:]
	if tokens.match("TABLE") {
		if table, _ := s.sqlOwner(target); table != nil {
			table.Options["comment"] = text.value()
		}
		return
	}
	// The column name follows the table name: public.users.email
	if tokens.match("COLUMN") && len(target) > 2 {
		if table, _ := s.sqlOwner(target[:len(target)-2]); table != nil {
			if column := table.column(unquoteSQLIdent(target[len(target)-1].text)); column != nil {
				column.Options["comment"] = text.value()
			}
		}
	}
}

// addNames copies the table names of s into index.
func (s *Structure) addNames(index *Schema) {
	for _, key := range slices.Sorted(maps.Keys(s.names.tables)) {
		if short, ok := s.names.shortNames[key]; ok {
			index.addSQLTable(key, short)
		} else {
			index.tables[key] = true
		}
	}
}
