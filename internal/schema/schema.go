package schema

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/janstol/rails-kit/internal/suggest"
)

// JoinTableName returns the canonical join table name for two tables (alphabetically sorted).
func JoinTableName(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "_" + b
}

// LookupError reports requested tables that do not exist or whose names are ambiguous.
type LookupError struct {
	msg string
}

func (e *LookupError) Error() string { return e.msg }

// Schema holds the parsed contents of a schema.rb or structure.sql file. The maps are keyed by table name, qualified with the PostgreSQL schema when structure.sql has one.
type Schema struct {
	tables  map[string]bool
	blocks  map[string][]string
	indexes map[string][]string
	fkeys   map[string][]string

	// Set for structure.sql only.
	shortNames map[string]string   // key to table name without the schema
	byShort    map[string][]string // table name without the schema to keys
}

// Parse reads and parses the schema file at schemaPath.
// Both db/schema.rb (Ruby DSL) and db/structure.sql (PostgreSQL DDL) are supported;
// the format is detected by file extension.
func Parse(schemaPath string) (*Schema, error) {
	if strings.HasSuffix(schemaPath, ".sql") {
		lines, err := readLines(schemaPath)
		if err != nil {
			return nil, err
		}
		return parseSQLFile(lines), nil
	}
	src, err := os.ReadFile(schemaPath)
	if err != nil {
		return nil, fmt.Errorf("cannot open schema: %w", err)
	}
	return parseRubySchema(src)
}

// ListTables returns all table names found in the schema, sorted. A name that exists in several PostgreSQL schemas is qualified, such as "audit.users".
func (s *Schema) ListTables() []string {
	tables := make([]string, 0, len(s.tables))
	for key := range s.tables {
		tables = append(tables, s.displayName(key))
	}
	sort.Strings(tables)
	return tables
}

// ExtractTables returns the create_table blocks plus associated indexes and
// foreign keys for the requested tables, each table once. Unknown and ambiguous
// table names are returned as a *LookupError.
func (s *Schema) ExtractTables(names []string) (string, error) {
	keys, err := s.resolve(names)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, key := range keys {
		if i > 0 {
			sb.WriteString("\n")
		}
		s.writeBlock(&sb, key)
	}
	return sb.String(), nil
}

// ExtractTableMap returns a map of table name, as listed by ListTables, to its schema block string
// (create_table block + associated indexes + foreign keys) for the requested tables.
// Unknown and ambiguous table names are returned as a *LookupError.
func (s *Schema) ExtractTableMap(names []string) (map[string]string, error) {
	keys, err := s.resolve(names)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(keys))
	for _, key := range keys {
		var sb strings.Builder
		s.writeBlock(&sb, key)
		result[s.displayName(key)] = sb.String()
	}
	return result, nil
}

// HasTable reports whether name is a table, either exactly or without its PostgreSQL schema.
func (s *Schema) HasTable(name string) bool {
	return s.tables[name] || len(s.byShort[name]) > 0
}

func (s *Schema) displayName(key string) string {
	if short, ok := s.shortNames[key]; ok && len(s.byShort[short]) == 1 {
		return short
	}
	return key
}

// resolve returns the keys of the named tables in order, without duplicates. A name matches a key exactly, or a table name that is unique across schemas.
func (s *Schema) resolve(names []string) ([]string, error) {
	var keys, unknown, ambiguous []string
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		key := name
		if !s.tables[name] {
			switch matches := s.byShort[name]; len(matches) {
			case 0:
				unknown = append(unknown, name)
				continue
			case 1:
				key = matches[0]
			default:
				ambiguous = append(ambiguous, name)
				continue
			}
		}
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	if len(unknown) == 0 && len(ambiguous) == 0 {
		return keys, nil
	}

	var problems []string
	if len(unknown) == 1 && len(ambiguous) == 0 {
		problems = append(problems, "table(s) not found in schema: "+unknown[0]+s.hint(unknown[0]))
	} else if len(unknown) > 0 {
		parts := make([]string, len(unknown))
		for i, name := range unknown {
			parts[i] = name
			if hint := s.hint(name); hint != "" {
				parts[i] += " (" + strings.TrimPrefix(hint, "; ") + ")"
			}
		}
		problems = append(problems, "table(s) not found in schema: "+strings.Join(parts, ", "))
	}
	if len(ambiguous) > 0 {
		parts := make([]string, len(ambiguous))
		for i, name := range ambiguous {
			matches := append([]string(nil), s.byShort[name]...)
			sort.Strings(matches)
			parts[i] = name + " (use '" + strings.Join(matches, "' or '") + "')"
		}
		problems = append(problems, "table name is ambiguous: "+strings.Join(parts, ", "))
	}
	return nil, &LookupError{msg: strings.Join(problems, "; ")}
}

// hint suggests close table names, qualified when name is.
func (s *Schema) hint(name string) string {
	candidates := s.ListTables()
	if strings.Contains(name, ".") {
		candidates = candidates[:0]
		for key := range s.tables {
			candidates = append(candidates, key)
		}
	}
	return suggest.Hint(suggest.Closest(name, candidates))
}

func (s *Schema) writeBlock(sb *strings.Builder, key string) {
	if block, ok := s.blocks[key]; ok {
		sb.WriteString(strings.Join(block, ""))
	}
	if idxLines := s.indexes[key]; len(idxLines) > 0 {
		sb.WriteString("\n")
		sb.WriteString(strings.Join(idxLines, ""))
	}
	if fkLines := s.fkeys[key]; len(fkLines) > 0 {
		sb.WriteString("\n")
		sb.WriteString(strings.Join(fkLines, ""))
	}
}

// ListTables returns all table names found in the schema file, sorted.
func ListTables(schemaPath string) ([]string, error) {
	s, err := Parse(schemaPath)
	if err != nil {
		return nil, err
	}
	return s.ListTables(), nil
}

// ExtractTables returns the create_table blocks plus associated indexes and
// foreign keys for the requested tables, each table once. Unknown and ambiguous
// table names are returned as a *LookupError.
func ExtractTables(schemaPath string, names []string) (string, error) {
	s, err := Parse(schemaPath)
	if err != nil {
		return "", err
	}
	return s.ExtractTables(names)
}

// ExtractTableMap returns a map of table name, as listed by ListTables, to its schema block string
// (create_table block + associated indexes + foreign keys) for the requested tables.
// Unknown and ambiguous table names are returned as a *LookupError.
func ExtractTableMap(schemaPath string, names []string) (map[string]string, error) {
	s, err := Parse(schemaPath)
	if err != nil {
		return nil, err
	}
	return s.ExtractTableMap(names)
}

func readLines(path string) (lines []string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot open schema: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			lines = append(lines, line)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return lines, readErr
		}
	}
	return lines, nil
}

func isRubyWordByte(ch byte) bool {
	return ch == '_' ||
		(ch >= 'a' && ch <= 'z') ||
		(ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9')
}
