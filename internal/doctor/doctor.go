// Package doctor checks the inputs to rails-kit without running application code.
package doctor

import (
	"errors"
	"fmt"
	"os"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/schema"
)

type Check struct {
	Key          string `json:"key"`
	Status       string `json:"status"`
	Path         string `json:"path"`
	SelectedPath string `json:"selected_path,omitempty"`
	Detail       string `json:"detail,omitempty"`
}

type Report struct {
	Root   string  `json:"root"`
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`

	Models *ModelReport `json:"models,omitempty"` // set by InspectModels
}

type Diagnostics struct {
	SchemaPath   string
	Structure    *schema.Structure // nil if there is no readable schema
	Schema       []prism.Diagnostic
	SyntaxErrors []routes.StaticWarning
	Routes       []routes.StaticWarning
}

// Inspect expects a verified Rails root and the settings from config.LoadWithPaths.
func Inspect(root string, cfg config.Config, paths []config.Path) (Report, Diagnostics) {
	report := Report{Root: root, OK: true}
	var diagnostics Diagnostics
	for _, p := range append(paths, config.Path{Key: "routes", Value: "config/routes.rb"}) {
		check := Check{Key: p.Key, Path: config.ResolvePath(root, p.Value), Status: "ok"}
		err := diagnostics.inspect(&check, cfg, root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !p.Explicit {
				check.Status = "optional"
			} else {
				check.Status = "error"
				check.Detail = err.Error()
			}
		}
		if check.Status == "error" {
			report.OK = false
		}
		report.Checks = append(report.Checks, check)
	}
	return report, diagnostics
}

func (d *Diagnostics) inspect(check *Check, cfg config.Config, root string) error {
	path := check.Path
	info, err := os.Stat(path)
	if check.Key == "schema_path" && errors.Is(err, os.ErrNotExist) {
		if selected := config.ResolveSchemaPath(root, cfg); selected != path {
			check.SelectedPath = selected
			path = selected
			info, err = os.Stat(path)
		}
	}
	if err != nil {
		return err
	}
	switch check.Key {
	case "schema_path", "routes", "gemfile_lock_path":
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected a regular file")
		}
	default:
		if !info.IsDir() {
			return fmt.Errorf("expected a directory")
		}
	}

	switch check.Key {
	case "schema_path":
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		structure, err := schema.ParseStructure(path, src)
		if err != nil {
			return err
		}
		d.SchemaPath = path
		d.Structure = structure
		d.Schema = structure.Warnings
		if len(d.Schema) > 0 {
			check.Status = "warning"
		}
	case "routes":
		result, err := routes.ParseStaticDetailed(path, pluralize.New(cfg.Plurals))
		if err != nil {
			return err
		}
		d.SyntaxErrors = result.SyntaxErrors
		d.Routes = result.Warnings
		if len(d.SyntaxErrors)+len(d.Routes) > 0 {
			check.Status = "warning"
		}
	default:
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		return f.Close()
	}
	return nil
}
