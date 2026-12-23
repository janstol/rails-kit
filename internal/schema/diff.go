package schema

import (
	"slices"
	"strings"
)

// Diff lists the differences between two schema versions. Every list is sorted by name and never nil.
type Diff struct {
	Added   []DiffTable   `json:"added"`
	Dropped []DiffTable   `json:"dropped"`
	Changed []TableChange `json:"changed"`
}

// DiffTable is an added or dropped table.
type DiffTable struct {
	Name    string       `json:"name"`
	Columns []DiffColumn `json:"columns"`
}

// DiffColumn is an added or dropped column, or a column of an added or dropped table.
type DiffColumn struct {
	Name    string            `json:"name"`
	Type    string            `json:"type"`
	Null    bool              `json:"null"`
	Default string            `json:"default,omitempty"`
	Options map[string]string `json:"options,omitempty"`
}

// TableChange lists what changed in a table that exists in both versions.
type TableChange struct {
	Name               string           `json:"name"`
	AddedColumns       []DiffColumn     `json:"added_columns"`
	DroppedColumns     []DiffColumn     `json:"dropped_columns"`
	ChangedColumns     []ColumnChange   `json:"changed_columns"`
	ChangedOptions     []ValueChange    `json:"changed_options"`
	AddedDefinitions   []DiffDefinition `json:"added_definitions"`
	DroppedDefinitions []DiffDefinition `json:"dropped_definitions"`
}

// ColumnChange lists the changed attributes of a column.
type ColumnChange struct {
	Name    string        `json:"name"`
	Changes []ValueChange `json:"changes"`
}

// ValueChange is a changed attribute. From and To are source text, or nil if the attribute is not set.
type ValueChange struct {
	Attribute string  `json:"attribute"`
	From      *string `json:"from"`
	To        *string `json:"to"`
}

// DiffDefinition is an added or dropped index, key or constraint.
type DiffDefinition struct {
	Kind       string `json:"kind"`
	Definition string `json:"definition"`
}

// Empty reports whether there are no differences.
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Dropped) == 0 && len(d.Changed) == 0
}

// Compare returns the differences between two versions of a schema, limited to the named tables if there are any. Unknown and ambiguous names are returned as a *LookupError. A name is known if either version has it.
func Compare(old, current *Structure, names []string) (Diff, error) {
	index := newNameIndex()
	old.addNames(index)
	current.addNames(index)

	keys := sortedKeys(index.tables)
	if len(names) > 0 {
		var err error
		if keys, err = index.resolve(names); err != nil {
			return Diff{}, err
		}
		slices.Sort(keys)
	}

	diff := Diff{Added: []DiffTable{}, Dropped: []DiffTable{}, Changed: []TableChange{}}
	for _, key := range keys {
		name := index.displayName(key)
		before, after := old.tables[key], current.tables[key]
		switch {
		case before == nil:
			diff.Added = append(diff.Added, DiffTable{Name: name, Columns: diffColumns(after.Columns)})
		case after == nil:
			diff.Dropped = append(diff.Dropped, DiffTable{Name: name, Columns: diffColumns(before.Columns)})
		default:
			if change, changed := compareTables(before, after); changed {
				change.Name = name
				diff.Changed = append(diff.Changed, change)
			}
		}
	}
	return diff, nil
}

func compareTables(before, after *Table) (TableChange, bool) {
	var added, dropped []*Column
	changedColumns := []ColumnChange{}
	for _, column := range after.Columns {
		previous := before.column(column.Name)
		if previous == nil {
			added = append(added, column)
		} else if changes := compareValues(previous.attributes(), column.attributes()); len(changes) > 0 {
			changedColumns = append(changedColumns, ColumnChange{Name: column.Name, Changes: changes})
		}
	}
	for _, column := range before.Columns {
		if after.column(column.Name) == nil {
			dropped = append(dropped, column)
		}
	}
	slices.SortFunc(changedColumns, func(a, b ColumnChange) int { return strings.Compare(a.Name, b.Name) })

	change := TableChange{
		AddedColumns:       diffColumns(added),
		DroppedColumns:     diffColumns(dropped),
		ChangedColumns:     changedColumns,
		ChangedOptions:     compareValues(before.Options, after.Options),
		AddedDefinitions:   missingDefinitions(after.Definitions, before.Definitions),
		DroppedDefinitions: missingDefinitions(before.Definitions, after.Definitions),
	}
	changed := len(change.AddedColumns)+len(change.DroppedColumns)+len(change.ChangedColumns)+
		len(change.ChangedOptions)+len(change.AddedDefinitions)+len(change.DroppedDefinitions) > 0
	return change, changed
}

func (c *Column) attributes() map[string]Value {
	values := make(map[string]Value, len(c.Options)+3)
	for name, value := range c.Options {
		values[name] = value
	}
	values["type"] = c.Type
	null := "true"
	if c.NotNull {
		null = "false"
	}
	values["null"] = Value{Source: null, normalized: null}
	if c.Default.normalized != "" {
		values["default"] = c.Default
	}
	return values
}

func compareValues(before, after map[string]Value) []ValueChange {
	names := sortedKeys(before)
	for name := range after {
		if _, ok := before[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	source := func(values map[string]Value, name string) *string {
		if value, ok := values[name]; ok {
			return &value.Source
		}
		return nil
	}
	changes := []ValueChange{}
	for _, name := range names {
		from, to := source(before, name), source(after, name)
		if (from == nil) != (to == nil) || before[name].normalized != after[name].normalized {
			changes = append(changes, ValueChange{Attribute: name, From: from, To: to})
		}
	}
	return changes
}

// missingDefinitions returns the definitions in list that others lacks.
func missingDefinitions(list, others []Definition) []DiffDefinition {
	count := make(map[[2]string]int, len(others))
	for _, d := range others {
		count[[2]string{d.Kind, d.normalized}]++
	}
	missing := []DiffDefinition{}
	for _, d := range list {
		key := [2]string{d.Kind, d.normalized}
		if count[key] > 0 {
			count[key]--
			continue
		}
		missing = append(missing, DiffDefinition{Kind: d.Kind, Definition: d.Source})
	}
	slices.SortFunc(missing, func(a, b DiffDefinition) int {
		return strings.Compare(a.Kind+"\x00"+a.Definition, b.Kind+"\x00"+b.Definition)
	})
	return missing
}

func diffColumns(columns []*Column) []DiffColumn {
	result := make([]DiffColumn, len(columns))
	for i, c := range columns {
		result[i] = DiffColumn{Name: c.Name, Type: c.Type.Source, Null: !c.NotNull, Default: c.Default.Source}
		if len(c.Options) > 0 {
			result[i].Options = make(map[string]string, len(c.Options))
			for name, value := range c.Options {
				result[i].Options[name] = value.Source
			}
		}
	}
	slices.SortFunc(result, func(a, b DiffColumn) int { return strings.Compare(a.Name, b.Name) })
	return result
}
