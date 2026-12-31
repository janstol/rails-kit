// Package modelcontext collects model, schema, route and related file information from offline project files.
package modelcontext

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/related"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/schema"
)

// Section names, as accepted by Collect.
const (
	SectionModel   = "model"
	SectionSchema  = "schema"
	SectionRoutes  = "routes"
	SectionRelated = "related"
)

// Sections lists all section names in output order.
var Sections = []string{SectionModel, SectionSchema, SectionRoutes, SectionRelated}

// Context is the collected information. Schema and Routes are nil when the section was not selected or is unavailable. Unavailable is never nil.
type Context struct {
	Input             *Input
	Name              string // resolved model or normalized subject
	ModelPath         string
	Model             *model.Summary
	Parents           []model.File // other files read to find the table of a parent model
	Schema            *Schema
	Routes            *Routes
	Related           []related.Category // without the model file itself
	RouteSyntaxErrors []routes.StaticWarning
	RouteWarnings     []routes.StaticWarning
	Unavailable       []Unavailable
}

// Schema is the model's table with its definition.
type Schema struct {
	Table
	Path       string // schema file
	Definition string
}

// Routes holds static routes for the selected controller or action.
type Routes struct {
	Controller string
	Inferred   bool
	Entries    []routes.RouteEntry
}

// Unavailable names a selected section that could not be filled. Candidates holds the sorted model names when several fit.
type Unavailable struct {
	Section    string   `json:"section"`
	Reason     string   `json:"reason"`
	Candidates []string `json:"candidates,omitempty"`
}

// ErrModelNotFound wraps errors about a model name that does not resolve to a file.
var ErrModelNotFound = errors.New("resolving model")

// Collect gathers only selected sections, plus the evidence needed to validate the input.
func Collect(root string, cfg config.Config, input string, selected map[string]bool) (*Context, error) {
	p := pluralize.New(cfg.Plurals)
	in, err := resolveInput(root, cfg, input, p)
	if err != nil {
		return nil, err
	}
	c := &Context{Input: in.Input, Name: in.name, ModelPath: in.modelPath, Unavailable: []Unavailable{}}
	if c.Name == "" {
		c.Name = in.subject
	}
	if in.modelErr == nil && (in.Input == nil || selected[SectionModel] || selected[SectionSchema]) {
		c.Model, err = model.Parse(in.modelPath, root, cfg.ModelsPath)
		if err != nil {
			if in.Input == nil {
				return nil, fmt.Errorf("parsing model: %w", err)
			}
			in.modelErr = fmt.Errorf("parsing model: %w", err)
		}
	}
	for _, section := range Sections {
		if !selected[section] {
			continue
		}
		needsModel := section != SectionRoutes || in.controller == ""
		if needsModel && in.modelErr != nil {
			c.unavailable(section, in.modelErr)
			continue
		}
		var sectionErr error
		switch section {
		case SectionSchema:
			sectionErr = c.collectSchema(root, cfg, p)
		case SectionRoutes:
			sectionErr = c.collectRoutes(root, p, in)
		case SectionRelated:
			sectionErr = c.collectRelated(root, cfg, p.Pluralize(path.Base(in.name)), in)
		}
		if sectionErr != nil {
			c.unavailable(section, sectionErr)
		}
	}
	if in.action != "" && !c.matchesAction(root, cfg, p, in, selected[SectionRoutes]) {
		return nil, fmt.Errorf("%w: %s", ErrInputNotFound, input)
	}
	return c, nil
}

func (c *Context) matchesAction(root string, cfg config.Config, p *pluralize.Pluralizer, in resolvedInput, routesSelected bool) bool {
	if c.Routes != nil && len(c.Routes.Entries) > 0 {
		return true
	}
	if in.hasAction(root, cfg) {
		return true
	}
	if routesSelected {
		return false
	}
	// A route alone can establish the action. Keep validation-only diagnostics out of the report.
	var evidence Context
	return evidence.collectRoutes(root, p, in) == nil && len(evidence.Routes.Entries) > 0
}

func (c *Context) unavailable(section string, err error) {
	u := Unavailable{Section: section, Reason: err.Error()}
	var ambiguous *ambiguousModelError
	if errors.As(err, &ambiguous) {
		u.Candidates = ambiguous.candidates
	}
	c.Unavailable = append(c.Unavailable, u)
}

// ModelName returns the model's path below the models directory without the extension. Both paths are made absolute first, since either can be relative to the working directory.
func ModelName(modelsDir, modelPath string) (string, error) {
	absDir, err := filepath.Abs(modelsDir)
	if err != nil {
		return "", err
	}
	absPath, err := filepath.Abs(modelPath)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(filepath.ToSlash(rel), ".rb"), nil
}

func (c *Context) collectSchema(root string, cfg config.Config, p *pluralize.Pluralizer) error {
	schemaPath := config.ResolveSchemaPath(root, cfg)
	if _, err := os.Stat(schemaPath); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no schema file found (%s)", cfg.SchemaPath)
	}
	s, err := schema.Parse(schemaPath)
	if err != nil {
		return err
	}

	table, err := ResolveTable(c.Name, c.Model, s.HasTable, p, func(visit func(model.Parent) bool) (*model.Unresolved, error) {
		files, unresolved, err := model.WalkParents(c.ModelPath, root, cfg, visit)
		c.Parents = files
		return unresolved, err
	})
	if err != nil {
		return err
	}

	definitions, err := s.ExtractTableMap([]string{table.Name})
	if err != nil {
		return err
	}
	c.Schema = &Schema{Table: table, Path: schemaPath}
	for listed, definition := range definitions { // exactly one
		c.Schema.Name, c.Schema.Definition = listed, definition
	}
	return nil
}

func (c *Context) collectRoutes(root string, p *pluralize.Pluralizer, in resolvedInput) error {
	routesPath := filepath.Join(root, "config", "routes.rb")
	if _, err := os.Stat(routesPath); errors.Is(err, fs.ErrNotExist) {
		return errors.New("config/routes.rb not found")
	}
	parsed, err := routes.ParseStaticDetailed(routesPath, p)
	if err != nil {
		return fmt.Errorf("parsing %s: %w", routesPath, err)
	}

	c.RouteSyntaxErrors, c.RouteWarnings = parsed.SyntaxErrors, parsed.Warnings
	c.Routes = &Routes{Controller: in.controller, Inferred: in.Input == nil || in.Kind == "service", Entries: []routes.RouteEntry{}}
	for _, entry := range parsed.Entries {
		// Rails inspector appends constraints to the displayed target.
		endpoint, _, _ := strings.Cut(entry.ControllerAction, " {")
		target, action, ok := strings.Cut(endpoint, "#")
		if ok && target == in.controller && (in.action == "" || action == in.action) {
			c.Routes.Entries = append(c.Routes.Entries, entry)
		}
	}
	return nil
}

func (c *Context) collectRelated(root string, cfg config.Config, plural string, in resolvedInput) error {
	categories, err := related.FindForController(root, cfg, c.Name, plural, in.controller)
	if err != nil {
		return err
	}
	c.Related = []related.Category{}
	for _, category := range categories {
		category.Files = slices.DeleteFunc(category.Files, func(file string) bool { return file == in.subject })
		if category.Label != "Model" && len(category.Files) > 0 {
			c.Related = append(c.Related, category)
		}
	}
	return nil
}
