package doctor

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/modelcontext"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/source"
)

// Severity of a Finding.
const (
	SeverityError      = "error"      // the declaration contradicts the schema
	SeverityWarning    = "warning"    // a likely problem that needs a look
	SeverityUnresolved = "unresolved" // the check was not possible, so nothing is known
)

// Codes of a Finding.
const (
	CodeMissingForeignKey     = "missing_foreign_key"
	CodeMissingForeignType    = "missing_foreign_type"
	CodeMissingEnumColumn     = "missing_enum_column"
	CodeOptionalNotNull       = "optional_not_null"
	CodeSchemaUnavailable     = "schema_unavailable"
	CodeModelsUnavailable     = "models_unavailable"
	CodeUnreadableFile        = "unreadable_file"
	CodeSyntaxError           = "syntax_error"
	CodeNotAModel             = "not_a_model"
	CodeUnclassifiedModel     = "unclassified_model"
	CodeUnresolvedTable       = "unresolved_table"
	CodeIncompleteTable       = "incomplete_table"
	CodeUnresolvedDeclaration = "unresolved_declaration"
	CodeVirtualAttribute      = "virtual_attribute"
)

// ModelReport compares model declarations with the schema. Every selected file is counted once as checked, skipped or unresolved.
type ModelReport struct {
	Selected     int       `json:"selected"`
	Checked      int       `json:"checked"`
	Skipped      int       `json:"skipped"`      // concerns, abstract classes and classes that are not Active Record models
	Unresolved   int       `json:"unresolved"`   // no declaration could be checked
	Declarations int       `json:"declarations"` // those compared with the columns of a table
	Findings     []Finding `json:"findings"`
}

// Finding is a problem with one declaration, or the reason why something was not checked.
type Finding struct {
	Severity    string          `json:"severity"`
	Code        string          `json:"code"`
	Model       string          `json:"model,omitempty"`
	Location    source.Location `json:"location,omitzero"`
	Declaration string          `json:"declaration,omitempty"`
	Table       string          `json:"table,omitempty"`
	Column      string          `json:"column,omitempty"`
	SchemaPath  string          `json:"schema_path,omitempty"`
	Message     string          `json:"message"`
}

type modelInspector struct {
	root       string
	cfg        config.Config
	schema     *schema.Structure
	schemaPath string // relative to the root
	pluralizer *pluralize.Pluralizer
	reader     *model.ColumnReader
	report     *ModelReport
	explicit   bool // the models were named, so skipped ones need an explanation
}

// InspectModels adds the model section to the report. The paths are model files, or nil for all of them. The schema is the one that Inspect has parsed. It returns the model files that have syntax errors.
func (r *Report) InspectModels(cfg config.Config, d Diagnostics, paths []string) ([]model.File, error) {
	report := &ModelReport{Findings: []Finding{}}
	r.Models = report
	explicit := paths != nil
	if !explicit {
		names, err := model.ListNames(r.Root, cfg.ModelsPath)
		if err != nil {
			report.Findings = append(report.Findings, Finding{Severity: SeverityUnresolved, Code: CodeModelsUnavailable, Message: err.Error()})
			return nil, nil
		}
		for _, name := range names {
			paths = append(paths, filepath.Join(config.ResolvePath(r.Root, cfg.ModelsPath), filepath.FromSlash(name)+".rb"))
		}
	}
	paths = uniquePaths(paths)
	report.Selected = len(paths)
	if !explicit {
		concerns := config.ResolvePath(r.Root, cfg.ModelConcernsPath) + string(filepath.Separator)
		paths = slices.DeleteFunc(paths, func(path string) bool { return strings.HasPrefix(path, concerns) })
		report.Skipped = report.Selected - len(paths)
	}
	if len(paths) == 0 {
		return nil, nil
	}
	if d.Structure == nil {
		report.Unresolved = len(paths)
		report.Findings = append(report.Findings, Finding{Severity: SeverityUnresolved, Code: CodeSchemaUnavailable, Message: "no model was checked because there is no readable schema"})
		return nil, nil
	}

	reader, err := model.NewColumnReader(r.Root, cfg)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	in := &modelInspector{
		root: r.Root, cfg: cfg, schema: d.Structure, schemaPath: source.RelPath(r.Root, d.SchemaPath),
		pluralizer: pluralize.New(cfg.Plurals), reader: reader, report: report, explicit: explicit,
	}
	var broken []model.File
	for _, path := range paths {
		for _, file := range in.inspect(path) {
			if len(file.ParseErrors) > 0 && !slices.ContainsFunc(broken, func(f model.File) bool { return f.Path == file.Path }) {
				broken = append(broken, file)
			}
		}
	}
	slices.SortStableFunc(report.Findings, func(a, b Finding) int {
		return cmp.Or(
			strings.Compare(a.Model, b.Model),
			strings.Compare(a.Location.Path, b.Location.Path),
			cmp.Compare(a.Location.StartLine, b.Location.StartLine),
			strings.Compare(a.Code, b.Code),
			strings.Compare(a.Declaration, b.Declaration),
			strings.Compare(a.Column, b.Column),
		)
	})
	if slices.ContainsFunc(report.Findings, func(f Finding) bool { return f.Severity == SeverityError }) {
		r.OK = false
	}
	return broken, nil
}

// uniquePaths drops paths to a file that is already in the list, also through a symbolic link.
func uniquePaths(paths []string) []string {
	var unique []string
	seen := map[string]bool{}
	for _, path := range paths {
		key := path
		if abs, err := filepath.Abs(path); err == nil {
			key = abs
		}
		if resolved, err := filepath.EvalSymlinks(key); err == nil {
			key = resolved
		}
		if !seen[key] {
			seen[key] = true
			unique = append(unique, path)
		}
	}
	return unique
}

func (in *modelInspector) add(f Finding) { in.report.Findings = append(in.report.Findings, f) }

// inspect checks one model file and returns the files that were read for it.
func (in *modelInspector) inspect(path string) []model.File {
	m, err := in.reader.Read(path)
	if err != nil {
		in.report.Unresolved++
		in.add(Finding{Severity: SeverityUnresolved, Code: CodeUnreadableFile, Location: source.Location{Path: source.RelPath(in.root, path), StartLine: 1}, Message: err.Error()})
		return nil
	}
	finding := Finding{Severity: SeverityUnresolved, Model: m.Summary.ClassName, Location: m.Location}
	unresolved := func(code, message string) []model.File {
		in.report.Unresolved++
		finding.Code, finding.Message = code, message
		in.add(finding)
		return m.Files
	}

	if len(m.Summary.ParseErrors) > 0 {
		first := m.Summary.ParseErrors[0]
		finding.Location.StartLine = first.Line
		return unresolved(CodeSyntaxError, "the model was not checked because of a Ruby syntax error: "+first.Message)
	}
	switch m.Kind {
	case model.ClassUnknown:
		return unresolved(CodeUnclassifiedModel, "not checked: "+m.Unknown)
	case model.ClassModule, model.ClassAbstract, model.ClassPlain:
		in.report.Skipped++
		if in.explicit {
			finding.Code, finding.Message = CodeNotAModel, "not checked: "+skipReasons[m.Kind]
			in.add(finding)
		}
		return m.Files
	}
	if len(m.Declarations) == 0 {
		in.report.Checked++
		return m.Files
	}

	table, doubts, err := in.table(path, m)
	if err != nil {
		return unresolved(CodeUnresolvedTable, fmt.Sprintf("%d declaration(s) not checked: %s", len(m.Declarations), err))
	}
	in.report.Checked++
	for _, d := range m.Declarations {
		c := declarationCheck{modelInspector: in, model: m, table: table, doubts: doubts}
		c.check(d)
	}
	return m.Files
}

var skipReasons = map[model.ClassKind]string{
	model.ClassModule:   "it is a module, not a class",
	model.ClassAbstract: "it is an abstract class without a table",
	model.ClassPlain:    "it is not an Active Record model",
}

// table finds the columns of the model's table, and the reasons why Rails could use another table or have other attributes. The error says why the table is not known.
func (in *modelInspector) table(path string, m *model.ColumnModel) (schema.TableColumns, []string, error) {
	var none schema.TableColumns
	if m.TableUnknown != "" {
		return none, nil, fmt.Errorf("%s", m.TableUnknown)
	}
	name, err := modelcontext.ModelName(config.ResolvePath(in.root, in.cfg.ModelsPath), path)
	if err != nil {
		return none, nil, err
	}
	table, err := modelcontext.ResolveTable(name, m.Summary, in.schema.HasTable, in.pluralizer, func(visit func(model.Parent) bool) (*model.Unresolved, error) {
		return in.reader.WalkParents(path, visit)
	})
	if err != nil {
		return none, nil, err
	}
	if len(table.OtherCandidates) > 0 {
		return none, nil, fmt.Errorf("the table can be %s or %s", table.Name, strings.Join(table.OtherCandidates, " or "))
	}
	doubts := slices.Clone(m.TableDoubts)
	switch table.Source {
	case modelcontext.SourceClassName:
		if m.ConcreteParent {
			return none, nil, fmt.Errorf("the schema has %s, but Rails uses the table of the parent class (single-table inheritance)", table.Name)
		}
		if strings.Contains(m.Class, "::") || strings.Contains(name, "/") {
			doubts = append(doubts, "the table of a namespaced class depends on the namespace")
		}
	case modelcontext.SourceParentModel:
		if m.AbstractParent {
			return none, nil, fmt.Errorf("the direct parent class is abstract, and no table matches the name of the model")
		}
		doubts = append(doubts, "the table is inferred from a parent class")
	}
	columns, err := in.schema.Columns(table.Name)
	if err != nil {
		return none, nil, err
	}
	if columns.OtherSchema {
		doubts = append(doubts, "the table is outside the public schema")
	}
	return columns, doubts, nil
}

type declarationCheck struct {
	*modelInspector
	model  *model.ColumnModel
	table  schema.TableColumns
	doubts []string
}

func (c declarationCheck) check(d model.ColumnDeclaration) {
	finding := Finding{Model: c.model.Summary.ClassName, Location: d.Location, Declaration: d.Macro, Table: c.table.Name, SchemaPath: c.schemaPath}
	if d.Name != "" {
		finding.Declaration += " :" + d.Name
	}
	unresolved := func(message string) {
		finding.Severity, finding.Code, finding.Message = SeverityUnresolved, CodeUnresolvedDeclaration, "not checked: "+message
		c.add(finding)
	}
	if d.Unknown != "" {
		unresolved(d.Unknown)
		return
	}
	if d.Macro == "enum" {
		if _, _, known := c.column(finding, d.Name, CodeMissingEnumColumn); known {
			c.report.Declarations++
		}
		return
	}

	keys, problem := foreignKeys(d.Association)
	if problem != "" {
		unresolved(problem)
		return
	}
	allKnown, allNotNull := true, true
	for _, key := range keys {
		notNull, found, known := c.column(finding, key, CodeMissingForeignKey)
		allKnown = allKnown && known
		allNotNull = allNotNull && found && notNull
	}
	polymorphic, given := d.Association.Options["polymorphic"]
	switch {
	case slices.Contains(d.Association.DynamicOptions, "polymorphic"):
		unresolved("polymorphic is computed, so it can need a type column")
		allKnown = false
	case !given || polymorphic == nil || polymorphic == false:
	case d.ForeignType == "":
		unresolved("foreign_type is computed")
		allKnown = false
	default:
		_, _, known := c.column(finding, d.ForeignType, CodeMissingForeignType)
		allKnown = allKnown && known
	}
	if allKnown {
		c.report.Declarations++
	}

	// The association is nil as soon as one part of a composite key is, so one nullable column is enough.
	if !allNotNull {
		return
	}
	finding.Column = strings.Join(keys, ", ")
	if d.Association.Options["optional"] == true {
		finding.Severity, finding.Code = SeverityWarning, CodeOptionalNotNull
		finding.Message = fmt.Sprintf("the association is optional, but %s.%s is NOT NULL", c.table.Name, finding.Column) + c.because()
		c.add(finding)
	} else if slices.Contains(d.Association.DynamicOptions, "optional") {
		unresolved("optional is computed, and " + c.table.Name + "." + finding.Column + " is NOT NULL")
	}
}

// column looks up a column and adds a finding with the code if it is missing. It is not known if that can't be decided.
func (c declarationCheck) column(finding Finding, name, code string) (notNull, found, known bool) {
	if notNull, found = c.table.Column(name); found {
		return notNull, true, true
	}
	finding.Column = name
	missing := c.table.Name + " has no column " + name
	switch {
	case c.model.Attributes[name]:
		finding.Severity, finding.Code = SeverityUnresolved, CodeVirtualAttribute
		finding.Message = missing + ", but the model, a parent or a concern defines " + name + " itself"
	case !c.table.Complete:
		finding.Severity, finding.Code = SeverityUnresolved, CodeIncompleteTable
		finding.Message = "no column " + name + " found, but " + c.table.Name + " can have columns that could not be read from the schema"
	case len(c.doubts) > 0:
		finding.Severity, finding.Code = SeverityWarning, code
		finding.Message = missing + c.because()
	case code == CodeMissingEnumColumn:
		finding.Severity, finding.Code = SeverityWarning, code
		finding.Message = missing + ". An enum can also use an attribute that is defined elsewhere"
	default:
		finding.Severity, finding.Code = SeverityError, code
		finding.Message = missing
	}
	c.add(finding)
	return false, false, finding.Severity != SeverityUnresolved
}

// because explains why a finding is not certain.
func (c declarationCheck) because() string {
	if len(c.doubts) == 0 {
		return ""
	}
	return ". Not certain: " + strings.Join(c.doubts, "; ")
}

// foreignKeys returns the key columns of a belongs_to, or the reason why they are not known.
func foreignKeys(a *model.Association) ([]string, string) {
	if slices.Contains(a.DynamicOptions, "foreign_key") {
		return nil, "foreign_key is computed"
	}
	switch value := a.Options["foreign_key"].(type) {
	case nil: // also for foreign_key: nil
		return []string{a.Name + "_id"}, ""
	case string:
		return []string{value}, ""
	case []any:
		keys := make([]string, 0, len(value))
		for _, element := range value {
			if key, ok := element.(string); ok {
				keys = append(keys, key)
			}
		}
		if len(keys) > 0 && len(keys) == len(value) {
			return keys, ""
		}
	}
	return nil, "foreign_key is not a column name or a list of them"
}
