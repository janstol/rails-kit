package schema

import (
	"regexp"
	"strings"
)

// sqlIdent matches a quoted or plain SQL identifier. sqlTableRef matches a table name with an optional schema, capturing the schema in the first group and the table in the second.
const (
	sqlIdent    = `(?:"(?:[^"]|"")+"|\w+)`
	sqlTableRef = `(?:(` + sqlIdent + `)\.)?(` + sqlIdent + `)`
)

var (
	reSQLCreateTable = regexp.MustCompile(`(?i)^\s*CREATE\s+(?:UNLOGGED\s+)?TABLE\s+` + sqlTableRef + `\s*\(`)
	reSQLCreateIndex = regexp.MustCompile(`(?i)^\s*CREATE\s+(?:UNIQUE\s+)?INDEX\s+\S+\s+ON\s+(?:ONLY\s+)?` + sqlTableRef + `[\s(]`)
	reSQLAlterTable  = regexp.MustCompile(`(?i)^\s*ALTER\s+TABLE\s+(?:ONLY\s+)?` + sqlTableRef + `\s*$`)
	reSQLForeignKey  = regexp.MustCompile(`(?i)FOREIGN\s+KEY`)
	reSQLSemicolon   = regexp.MustCompile(`;\s*$`)
)

var sqlInternalTables = map[string]bool{
	"schema_migrations":    true,
	"ar_internal_metadata": true,
}

func isInternalTable(name string) bool {
	return sqlInternalTables[name]
}

func unquoteSQLIdent(raw string) string {
	if !strings.HasPrefix(raw, `"`) {
		return raw
	}
	return strings.ReplaceAll(raw[1:len(raw)-1], `""`, `"`)
}

// sqlTable returns the key and short name for a sqlTableRef match. The key is "schema.table", or just the table name when the statement has no schema.
func sqlTable(m []string) (key, short string) {
	short = unquoteSQLIdent(m[2])
	if m[1] == "" {
		return short, short
	}
	return unquoteSQLIdent(m[1]) + "." + short, short
}

// parseSQLFile parses a PostgreSQL structure.sql file and returns a populated Schema.
func parseSQLFile(lines []string) *Schema {
	s := &Schema{
		tables:     make(map[string]bool),
		shortNames: make(map[string]string),
		byShort:    make(map[string][]string),
	}
	s.blocks = s.parseSQLBlocks(lines)
	s.indexes = s.collectSQLIndexes(lines)
	s.fkeys = s.collectSQLForeignKeys(lines)
	return s
}

func (s *Schema) addSQLTable(key, short string) {
	if s.tables[key] {
		return
	}
	s.tables[key] = true
	s.shortNames[key] = short
	s.byShort[short] = append(s.byShort[short], key)
}

// sqlOwner returns the key of the table that an index or ALTER TABLE statement belongs to. A statement without a schema falls back to the only table with that name.
func (s *Schema) sqlOwner(key, short string) string {
	if !s.tables[key] && key == short && len(s.byShort[short]) == 1 {
		return s.byShort[short][0]
	}
	return key
}

// parseSQLBlocks extracts CREATE TABLE statements by table key and registers each table. A statement ends at the first line ending with a semicolon, counted from the line that closes the column list, because clauses such as PARTITION BY, INHERITS and WITH can follow it.
func (s *Schema) parseSQLBlocks(lines []string) map[string][]string {
	blocks := make(map[string][]string)
	var current string
	open, closed, skip := false, false, false

	for _, line := range lines {
		if !open {
			m := reSQLCreateTable.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			key, short := sqlTable(m)
			skip = isInternalTable(short)
			if !skip {
				s.addSQLTable(key, short)
				current = key
				blocks[current] = nil
			}
			open = true
			closed = reSQLSemicolon.MatchString(line)
		} else if strings.HasPrefix(strings.TrimSpace(line), ")") {
			closed = true
		}

		if !skip {
			blocks[current] = append(blocks[current], line)
		}
		if closed && reSQLSemicolon.MatchString(line) {
			open = false
		}
	}
	return blocks
}

// collectSQLIndexes groups CREATE [UNIQUE] INDEX lines by table key.
func (s *Schema) collectSQLIndexes(lines []string) map[string][]string {
	result := make(map[string][]string)
	for _, line := range lines {
		m := reSQLCreateIndex.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key, short := sqlTable(m)
		if isInternalTable(short) {
			continue
		}
		owner := s.sqlOwner(key, short)
		result[owner] = append(result[owner], line)
	}
	return result
}

// collectSQLForeignKeys groups multi-line ALTER TABLE ... FOREIGN KEY statements by table key.
// In pg_dump output these are typically split across two lines:
//
//	ALTER TABLE ONLY tablename
//	    ADD CONSTRAINT name FOREIGN KEY (col) REFERENCES other(id);
func (s *Schema) collectSQLForeignKeys(lines []string) map[string][]string {
	result := make(map[string][]string)
	var bufTable string
	var bufLines []string

	for _, line := range lines {
		if bufTable == "" {
			m := reSQLAlterTable.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			key, short := sqlTable(m)
			if isInternalTable(short) {
				// skip — but the statement continues on the next line; consume until ;
				bufTable = "\x00"
				bufLines = []string{line}
				continue
			}
			bufTable = s.sqlOwner(key, short)
			bufLines = []string{line}
			continue
		}

		bufLines = append(bufLines, line)

		if reSQLSemicolon.MatchString(line) {
			if bufTable != "\x00" {
				combined := strings.Join(bufLines, "")
				if reSQLForeignKey.MatchString(combined) {
					result[bufTable] = append(result[bufTable], combined)
				}
			}
			bufTable = ""
			bufLines = nil
		}
	}
	return result
}
