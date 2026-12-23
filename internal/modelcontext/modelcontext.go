// Package modelcontext collects what the project files say about one model: its structure, table, routes and related files.
package modelcontext

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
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
	Name          string // model name derived from its path, such as "admin/order"
	ModelPath     string
	Model         *model.Summary // always set
	Schema        *Schema
	Routes        *Routes
	Related       []related.Category // without the model file itself
	RouteWarnings []routes.StaticWarning
	Unavailable   []Unavailable
}

// Schema is the model's table with its definition.
type Schema struct {
	Table
	Path       string // schema file
	Definition string
}

// Routes holds the routes of the controller named after the model.
type Routes struct {
	Controller string
	Entries    []routes.RouteEntry
}

// Unavailable names a selected section that could not be filled.
type Unavailable struct {
	Section string
	Reason  string
}

// ErrModelNotFound wraps errors about a model name that does not resolve to a file.
var ErrModelNotFound = errors.New("resolving model")

// Collect resolves input to a model and gathers the selected sections from files only. A section that can't be filled is listed in Unavailable; only a missing or unreadable model is an error.
func Collect(root string, cfg config.Config, input string, selected map[string]bool) (*Context, error) {
	p := pluralize.New(cfg.Plurals)
	modelPath, err := model.ResolveName(root, cfg.ModelsPath, input, p)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrModelNotFound, err)
	}
	name, err := modelName(config.ResolvePath(root, cfg.ModelsPath), modelPath)
	if err != nil {
		return nil, err
	}
	summary, err := model.Parse(modelPath, root, cfg.ModelsPath)
	if err != nil {
		return nil, fmt.Errorf("parsing model: %w", err)
	}

	c := &Context{Name: name, ModelPath: modelPath, Model: summary, Unavailable: []Unavailable{}}
	plural := p.Pluralize(path.Base(name))

	if selected[SectionSchema] {
		if c.Schema, err = collectSchema(root, cfg, p, name, summary); err != nil {
			c.unavailable(SectionSchema, err)
		}
	}
	if selected[SectionRoutes] {
		if err := c.collectRoutes(root, p, path.Join(path.Dir(name), plural)); err != nil {
			c.unavailable(SectionRoutes, err)
		}
	}
	if selected[SectionRelated] {
		if err := c.collectRelated(root, cfg, plural); err != nil {
			c.unavailable(SectionRelated, err)
		}
	}
	return c, nil
}

func (c *Context) unavailable(section string, err error) {
	c.Unavailable = append(c.Unavailable, Unavailable{Section: section, Reason: err.Error()})
}

// modelName returns the model's path below the models directory without the extension. Both paths are made absolute first, since either can be relative to the working directory.
func modelName(modelsDir, modelPath string) (string, error) {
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

func collectSchema(root string, cfg config.Config, p *pluralize.Pluralizer, name string, summary *model.Summary) (*Schema, error) {
	schemaPath := config.ResolveSchemaPath(root, cfg)
	if _, err := os.Stat(schemaPath); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no schema file found (%s)", cfg.SchemaPath)
	}
	s, err := schema.Parse(schemaPath)
	if err != nil {
		return nil, err
	}

	r := tableResolver{schema: s, pluralizer: p, parse: func(name string) (*model.Summary, error) {
		modelPath := filepath.Join(config.ResolvePath(root, cfg.ModelsPath), filepath.FromSlash(name)+".rb")
		if _, err := os.Stat(modelPath); err != nil {
			return nil, err
		}
		return model.Parse(modelPath, root, cfg.ModelsPath)
	}}
	table, err := r.resolve(name, summary)
	if err != nil {
		return nil, err
	}

	definitions, err := s.ExtractTableMap([]string{table.Name})
	if err != nil {
		return nil, err
	}
	result := &Schema{Table: table, Path: schemaPath}
	for listed, definition := range definitions { // exactly one
		result.Name, result.Definition = listed, definition
	}
	return result, nil
}

func (c *Context) collectRoutes(root string, p *pluralize.Pluralizer, controller string) error {
	routesPath := filepath.Join(root, "config", "routes.rb")
	if _, err := os.Stat(routesPath); errors.Is(err, fs.ErrNotExist) {
		return errors.New("config/routes.rb not found")
	}
	parsed, err := routes.ParseStaticDetailed(routesPath, p)
	if err != nil {
		return fmt.Errorf("parsing %s: %w", routesPath, err)
	}

	c.RouteWarnings = parsed.Warnings
	c.Routes = &Routes{Controller: controller, Entries: []routes.RouteEntry{}}
	for _, entry := range parsed.Entries {
		if target, _, ok := strings.Cut(entry.ControllerAction, "#"); ok && target == controller {
			c.Routes.Entries = append(c.Routes.Entries, entry)
		}
	}
	return nil
}

func (c *Context) collectRelated(root string, cfg config.Config, plural string) error {
	categories, err := related.Find(root, cfg, c.Name, plural)
	if err != nil {
		return err
	}
	c.Related = []related.Category{}
	for _, category := range categories {
		if category.Label != "Model" {
			c.Related = append(c.Related, category)
		}
	}
	return nil
}
