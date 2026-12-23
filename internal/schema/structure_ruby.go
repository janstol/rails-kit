package schema

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/prism"
)

// rubyDefinitions maps the calls that add an index, key or constraint to a table, inside create_table or after it, to the kind of definition.
var rubyDefinitions = map[string]string{
	"index":                    "index",
	"foreign_key":              "foreign_key",
	"check_constraint":         "check_constraint",
	"unique_constraint":        "unique_constraint",
	"exclusion_constraint":     "exclusion_constraint",
	"add_index":                "index",
	"add_foreign_key":          "foreign_key",
	"add_check_constraint":     "check_constraint",
	"add_unique_constraint":    "unique_constraint",
	"add_exclusion_constraint": "exclusion_constraint",
}

type rubyReader struct {
	*Structure
	src []byte
}

func parseRubyStructure(src []byte) (*Structure, error) {
	parsed, err := astutil.ParseSource(src)
	if err != nil {
		return nil, err
	}
	// A partial tree would look like dropped tables and columns.
	if len(parsed.Diagnostics) > 0 {
		d := parsed.Diagnostics[0]
		return nil, fmt.Errorf("line %d: Ruby syntax error: %s", d.Line, d.Message)
	}
	r := &rubyReader{Structure: newStructure(), src: src}
	if parsed.Program == nil {
		return r.Structure, nil
	}

	calls := astutil.CollectCalls(parsed.Program, func(call *parser.CallNode) bool {
		return call.Receiver == nil
	})
	for _, call := range calls {
		if call.Name == "create_table" || call.Name == "create_join_table" {
			r.readTable(call)
		}
	}
	for _, call := range calls {
		if kind, ok := rubyDefinitions[call.Name]; ok && strings.HasPrefix(call.Name, "add_") {
			r.readTableDefinition(call, kind)
		}
	}
	return r.Structure, nil
}

func (r *rubyReader) readTable(call *parser.CallNode) {
	args, options := r.arguments(call)
	delete(options, "force")
	table := &Table{}

	var name string
	if call.Name == "create_table" {
		var ok bool
		if len(args) > 0 {
			name, ok = rubyName(args[0])
		}
		if !ok {
			r.skip(call)
			return
		}
		r.readPrimaryKey(table, options)
	} else {
		var names []string
		for _, arg := range args {
			if n, ok := rubyName(arg); ok {
				names = append(names, n)
			}
		}
		custom, hasCustom := options["table_name"]
		if len(names) != 2 || len(args) != 2 {
			r.skip(call)
			return
		}
		name = JoinTableName(names[0], names[1])
		if hasCustom {
			var ok bool
			if name, ok = rubyName(custom); !ok {
				r.skip(call)
				return
			}
			delete(options, "table_name")
		}
		// Rails derives the two column names by singularizing the table names, which is not possible without the inflections of the project. References makes a guess.
		table.join = &joinTable{tables: names, columnType: Value{Source: "bigint"}}
		if columnOptions, ok := options["column_options"].(*parser.HashNode); ok {
			if node, ok := r.options([]parser.Node{columnOptions})["type"]; ok {
				table.join.columnType = r.typeValue(node)
			}
		}
		names = slices.Sorted(slices.Values(names))
		table.define("join_table", Value{
			Source:     strconv.Quote(names[0]) + ", " + strconv.Quote(names[1]),
			normalized: names[0] + "\x00" + names[1],
		})
	}
	table.Options = r.values(options)

	if block, ok := call.Block.(*parser.BlockNode); ok {
		for _, line := range astutil.CollectCalls(block, func(call *parser.CallNode) bool {
			_, ok := call.Receiver.(*parser.LocalVariableReadNode)
			return ok
		}) {
			r.readTableLine(table, line)
		}
	}

	r.names.tables[name] = true
	r.tables[name] = table
}

// readPrimaryKey takes the options that describe the primary key out of options. Unless there is none or it is composite, create_table adds its column itself.
func (r *rubyReader) readPrimaryKey(table *Table, options map[string]parser.Node) {
	id, key := options["id"], options["primary_key"]
	delete(options, "id")
	delete(options, "primary_key")

	if _, ok := key.(*parser.ArrayNode); ok {
		table.define("primary_key", r.value(key))
		return
	}
	if astutil.IsFalseNode(id) {
		return
	}

	column := &Column{Name: "id", Type: Value{Source: "bigint", normalized: strconv.Quote("bigint")}, NotNull: true}
	if name, ok := rubyName(key); ok {
		column.Name = name
	}
	columnOptions := make(map[string]parser.Node)
	for _, name := range []string{"default", "limit", "precision"} {
		if node, ok := options[name]; ok {
			columnOptions[name] = node
			delete(options, name)
		}
	}
	switch id.(type) {
	case nil, *parser.TrueNode, *parser.NilNode:
	case *parser.HashNode:
		for name, node := range r.options([]parser.Node{id}) {
			columnOptions[name] = node
		}
		if node, ok := columnOptions["type"]; ok {
			column.Type = r.typeValue(node)
			delete(columnOptions, "type")
		}
	default:
		column.Type = r.typeValue(id)
	}
	r.applyColumnOptions(column, columnOptions)
	table.Columns = append(table.Columns, column)
	quoted := strconv.Quote(column.Name)
	table.define("primary_key", Value{Source: quoted, normalized: quoted})
}

// readTableLine reads a call on the block parameter of create_table, such as t.string "name", null: false.
func (r *rubyReader) readTableLine(table *Table, call *parser.CallNode) {
	args, options := r.arguments(call)
	if kind, ok := rubyDefinitions[call.Name]; ok {
		table.define(kind, r.definition(args, options))
		return
	}

	columnType := Value{Source: call.Name, normalized: strconv.Quote(call.Name)}
	names := args
	if call.Name == "column" && len(args) == 2 {
		columnType = r.typeValue(args[1])
		names = args[:1]
	} else if node, ok := options["type"]; ok && call.Name == "virtual" {
		columnType = r.typeValue(node)
		delete(options, "type")
	}

	columns := make([]*Column, 0, len(names))
	for _, arg := range names {
		name, ok := rubyName(arg)
		if !ok {
			columns = nil
			break
		}
		column := &Column{Name: name, Type: columnType}
		r.applyColumnOptions(column, options)
		columns = append(columns, column)
	}
	if len(columns) == 0 {
		// Rails does not dump calls without a literal name, such as t.timestamps. Keep them as they are, so that a change is not lost.
		table.define(call.Name, r.definition(args, options))
		return
	}
	table.Columns = append(table.Columns, columns...)
}

func (r *rubyReader) applyColumnOptions(column *Column, options map[string]parser.Node) {
	column.Options = r.values(options)
	switch options["null"].(type) {
	case *parser.FalseNode:
		column.NotNull = true
		delete(column.Options, "null")
	case *parser.TrueNode, *parser.NilNode:
		delete(column.Options, "null")
	}
	if node, ok := options["default"]; ok {
		if _, isNil := node.(*parser.NilNode); !isNil {
			column.Default = column.Options["default"]
		}
		delete(column.Options, "default")
	}
}

func (r *rubyReader) readTableDefinition(call *parser.CallNode, kind string) {
	args, options := r.arguments(call)
	var name string
	ok := false
	if len(args) > 0 {
		name, ok = rubyName(args[0])
	}
	if !ok {
		r.skip(call)
		return
	}
	// The table is missing for indexes on materialized views.
	if table := r.tables[name]; table != nil {
		table.define(kind, r.definition(args[1:], options))
		if kind == "foreign_key" {
			r.readForeignKey(table, call, args[1:], options)
		}
	}
}

func (r *rubyReader) readForeignKey(table *Table, call *parser.CallNode, args []parser.Node, options map[string]parser.Node) {
	fk := foreignKey{line: prism.LineAt(r.src, call.Location.StartOffset), toColumns: []string{"id"}}
	problem := ""
	if len(args) == 0 {
		problem = "it has no referenced table"
	} else if name, ok := rubyName(args[0]); ok {
		fk.toTable, fk.toShort = name, name
	} else {
		problem = "its referenced table is not a plain string"
	}
	for _, option := range []string{"column", "primary_key", "name", "on_delete"} {
		node := options[option]
		if _, isNil := node.(*parser.NilNode); node == nil || isNil {
			continue
		}
		values, ok := rubyNames(node)
		isList := option == "column" || option == "primary_key"
		switch {
		case !ok || (!isList && len(values) != 1):
			problem = "its " + option + " is not a plain value"
		case option == "column":
			fk.columns = values
		case option == "primary_key":
			fk.toColumns = values
		case option == "name":
			fk.name = values[0]
		case option == "on_delete":
			fk.onDelete = values[0]
		}
	}
	if problem != "" {
		r.foreignKeyWarnings = append(r.foreignKeyWarnings, prism.Diagnostic{
			Line:    fk.line,
			Message: call.Name + " was skipped because " + problem,
		})
		return
	}
	table.foreignKeys = append(table.foreignKeys, fk)
}

func (r *rubyReader) skip(call *parser.CallNode) {
	r.Warnings = append(r.Warnings, prism.Diagnostic{
		Line:    prism.LineAt(r.src, call.Location.StartOffset),
		Message: call.Name + " was skipped because its table name is not a plain string",
	})
}

// arguments splits the arguments of call into positional arguments and options.
func (r *rubyReader) arguments(call *parser.CallNode) ([]parser.Node, map[string]parser.Node) {
	args := prism.ArgNodes(call)
	if len(args) == 0 {
		return nil, nil
	}
	last := len(args) - 1
	switch args[last].(type) {
	case *parser.KeywordHashNode, *parser.HashNode:
		return args[:last], r.options(args[last:])
	}
	return args, nil
}

// options indexes the options of a hash by name. Anything without a literal name, such as **options, is indexed by its source text.
func (r *rubyReader) options(hash []parser.Node) map[string]parser.Node {
	options := make(map[string]parser.Node)
	for _, element := range hashElements(hash[0]) {
		if assoc, ok := element.(*parser.AssocNode); ok {
			if name, ok := rubyName(assoc.Key); ok {
				options[name] = assoc.Value
				continue
			}
		}
		options[prism.Slice(r.src, element.GetLocation())] = element
	}
	return options
}

func hashElements(node parser.Node) []parser.Node {
	switch n := node.(type) {
	case *parser.KeywordHashNode:
		return n.Elements
	case *parser.HashNode:
		return n.Elements
	}
	return nil
}

func (r *rubyReader) values(options map[string]parser.Node) map[string]Value {
	values := make(map[string]Value, len(options))
	for name, node := range options {
		values[name] = r.value(node)
	}
	return values
}

func (r *rubyReader) value(node parser.Node) Value {
	return Value{Source: prism.Slice(r.src, node.GetLocation()), normalized: r.normalize(node)}
}

// typeValue shows a column type without the colon or quotes, so that t.string and t.column with "string" read the same.
func (r *rubyReader) typeValue(node parser.Node) Value {
	value := r.value(node)
	if name, ok := rubyName(node); ok {
		value.Source = name
	}
	return value
}

func (r *rubyReader) definition(args []parser.Node, options map[string]parser.Node) Value {
	source := make([]string, 0, len(args)+len(options))
	normalized := make([]string, 0, len(args)+len(options))
	for _, arg := range args {
		value := r.value(arg)
		source = append(source, value.Source)
		normalized = append(normalized, value.normalized)
	}
	values := r.values(options)
	for _, name := range sortedKeys(values) {
		source = append(source, name+": "+values[name].Source)
		normalized = append(normalized, name+": "+values[name].normalized)
	}
	return Value{Source: strings.Join(source, ", "), normalized: strings.Join(normalized, ", ")}
}

// normalize renders node so that whitespace, quoting style, the order of options and symbols in place of strings make no difference. Node types that Rails does not dump keep their source text.
func (r *rubyReader) normalize(node parser.Node) string {
	if name, ok := rubyName(node); ok {
		return strconv.Quote(name)
	}
	switch n := node.(type) {
	case *parser.InterpolatedStringNode:
		// Adjacent literals and heredocs. The location of a heredoc does not cover its text.
		var text strings.Builder
		for _, part := range n.Parts {
			if s, ok := prism.StringValue(part); ok {
				text.WriteString(s)
			} else {
				text.WriteString(prism.Slice(r.src, part.GetLocation()))
			}
		}
		return strconv.Quote(text.String())
	case *parser.ArrayNode:
		return "[" + strings.Join(r.normalizeAll(n.Elements), ", ") + "]"
	case *parser.HashNode, *parser.KeywordHashNode:
		elements := r.normalizeAll(hashElements(n))
		sort.Strings(elements)
		return "{" + strings.Join(elements, ", ") + "}"
	case *parser.AssocNode:
		return r.normalize(n.Key) + " => " + r.normalize(n.Value)
	case *parser.LambdaNode:
		if body := prism.BlockStatements(n.Body); n.Parameters == nil && len(body) > 0 {
			return "-> {" + strings.Join(r.normalizeAll(body), "; ") + "}"
		}
	}
	return prism.Slice(r.src, node.GetLocation())
}

func (r *rubyReader) normalizeAll(nodes []parser.Node) []string {
	parts := make([]string, len(nodes))
	for i, node := range nodes {
		parts[i] = r.normalize(node)
	}
	return parts
}

// rubyName returns the text of a string or symbol literal.
func rubyName(node parser.Node) (string, bool) {
	if s, ok := prism.StringValue(node); ok {
		return s, true
	}
	return prism.SymbolValue(node)
}

// rubyNames returns the texts of a string or symbol literal, or of an array of them.
func rubyNames(node parser.Node) ([]string, bool) {
	nodes := []parser.Node{node}
	if array, ok := node.(*parser.ArrayNode); ok {
		nodes = array.Elements
	}
	names := make([]string, len(nodes))
	for i, n := range nodes {
		name, ok := rubyName(n)
		if !ok {
			return nil, false
		}
		names[i] = name
	}
	return names, len(names) > 0
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
