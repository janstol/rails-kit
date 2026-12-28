package modelcontext

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
)

// TableSource says how a table name was found.
type TableSource string

const (
	SourceDeclared    TableSource = "declared"     // self.table_name in the model
	SourceClassName   TableSource = "class_name"   // Rails naming convention
	SourceParentModel TableSource = "parent_model" // table of the parent model (single-table inheritance)
)

// Table is the table a model is assumed to use.
type Table struct {
	Name            string
	Source          TableSource
	OtherCandidates []string // further tables that fit the naming convention, never nil
}

// Inferred reports whether the table name is a guess and not declared in the model.
func (t Table) Inferred() bool { return t.Source != SourceDeclared }

type tableResolver struct {
	hasTable   func(string) bool
	pluralizer *pluralize.Pluralizer
}

// WalkParents calls visit for the parent classes of the model, like model.WalkParents.
type WalkParents func(visit func(model.Parent) bool) (*model.Unresolved, error)

// ResolveTable finds the table of a model. The name is the one returned by ModelName, and hasTable reports whether the schema has a table. The error says why there is no table.
func ResolveTable(name string, summary *model.Summary, hasTable func(string) bool, p *pluralize.Pluralizer, walk WalkParents) (Table, error) {
	return tableResolver{hasTable: hasTable, pluralizer: p}.resolve(name, summary, walk)
}

// resolve finds the table of a model. A declared name is returned even if the schema doesn't have it, so that it is never replaced by a guess. Otherwise the naming convention is tried against the schema, first for the model and then for its parent models.
func (r tableResolver) resolve(name string, summary *model.Summary, walk WalkParents) (Table, error) {
	var tried []string
	table, err := r.find(name, summary, &tried)
	if err != nil {
		return Table{}, err
	}
	if table != nil {
		return *table, nil
	}
	unresolved, walkErr := walk(func(parent model.Parent) bool {
		table, err = r.find(parent.PathName, parent.Summary, &tried)
		return table == nil && err == nil
	})
	if err = errors.Join(err, walkErr); err != nil {
		return Table{}, err
	}
	if table != nil {
		table.Source = SourceParentModel
		return *table, nil
	}

	reason := fmt.Sprintf("no matching table in the schema (tried %s)", strings.Join(tried, ", "))
	if unresolved != nil {
		switch unresolved.Reason {
		case model.ReasonNotFound:
			reason += "; parent class " + unresolved.Name + " was not found in the project"
		case model.ReasonUnreadable:
			reason += "; the file of parent class " + unresolved.Name + " can't be read"
		}
	}
	return Table{}, errors.New(reason)
}

// find returns the table of one class, without its parents. It is nil if there is none. The conventional names are added to tried.
func (r tableResolver) find(name string, summary *model.Summary, tried *[]string) (*Table, error) {
	if summary.TableNameDynamic {
		return nil, fmt.Errorf("%s sets table_name to something other than a plain string", summary.RelPath)
	}
	if summary.TableName != "" {
		return &Table{Name: summary.TableName, Source: SourceDeclared, OtherCandidates: []string{}}, nil
	}
	matches := []string{}
	for _, candidate := range r.candidates(name) {
		if r.hasTable(candidate) {
			matches = append(matches, candidate)
		}
		*tried = append(*tried, candidate)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	return &Table{Name: matches[0], Source: SourceClassName, OtherCandidates: matches[1:]}, nil
}

// candidates returns the conventional table names. Whether Rails uses the namespace depends on table_name_prefix, which is not evaluated.
func (r tableResolver) candidates(name string) []string {
	table := r.pluralizer.Pluralize(path.Base(name))
	if namespace := path.Dir(name); namespace != "." {
		return []string{strings.ReplaceAll(namespace, "/", "_") + "_" + table, table}
	}
	return []string{table}
}
