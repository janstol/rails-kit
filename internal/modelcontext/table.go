package modelcontext

import (
	"fmt"
	"path"
	"strings"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/schema"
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
	schema     *schema.Schema
	pluralizer *pluralize.Pluralizer
	parse      func(name string) (*model.Summary, error) // parses the model with exactly this name
}

// resolve finds the table of a model. A declared name is returned even if the schema doesn't have it, so that it is never replaced by a guess. Otherwise the naming convention is tried against the schema, first for the model and then for its parent models.
func (r tableResolver) resolve(name string, summary *model.Summary) (Table, error) {
	var tried []string
	visited := map[string]bool{}
	source, declaredSource := SourceClassName, SourceDeclared

	for {
		visited[name] = true
		if summary.TableNameDynamic {
			return Table{}, fmt.Errorf("%s sets table_name to something other than a plain string", summary.RelPath)
		}
		if summary.TableName != "" {
			return Table{Name: summary.TableName, Source: declaredSource, OtherCandidates: []string{}}, nil
		}

		matches := []string{}
		for _, candidate := range r.candidates(name) {
			if r.schema.HasTable(candidate) {
				matches = append(matches, candidate)
			}
			tried = append(tried, candidate)
		}
		if len(matches) > 0 {
			return Table{Name: matches[0], Source: source, OtherCandidates: matches[1:]}, nil
		}

		parentName, parent := r.parent(name, summary.ParentClass, visited)
		if parent == nil {
			return Table{}, fmt.Errorf("no matching table in the schema (tried %s)", strings.Join(tried, ", "))
		}
		name, summary = parentName, parent
		source, declaredSource = SourceParentModel, SourceParentModel
	}
}

// candidates returns the conventional table names. Whether Rails uses the namespace depends on table_name_prefix, which is not evaluated.
func (r tableResolver) candidates(name string) []string {
	table := r.pluralizer.Pluralize(path.Base(name))
	if namespace := path.Dir(name); namespace != "." {
		return []string{strings.ReplaceAll(namespace, "/", "_") + "_" + table, table}
	}
	return []string{table}
}

// parent finds the model file of a parent class. Like Ruby, it looks in the model's own namespace first and then outwards, or only at the top level for a name such as ::User. It returns nil if there is none, as for ApplicationRecord, or if the class was already visited.
func (r tableResolver) parent(name, parentClass string, visited map[string]bool) (string, *model.Summary) {
	constant, topLevel := strings.CutPrefix(parentClass, "::")
	if constant == "" || constant == "ApplicationRecord" {
		return "", nil
	}
	constant = astutil.Underscore(constant)
	namespace := path.Dir(name)
	if topLevel {
		namespace = "."
	}
	for {
		candidate := path.Join(namespace, constant)
		if !visited[candidate] {
			if summary, err := r.parse(candidate); err == nil {
				return candidate, summary
			}
		}
		if namespace == "." {
			return "", nil
		}
		namespace = path.Dir(namespace)
	}
}
