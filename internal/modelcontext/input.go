package modelcontext

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/controllers"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/related"
)

var (
	ErrInvalidAction = errors.New("expected controller#action")
	ErrInputNotFound = errors.New("context target not found")
	actionPattern    = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(/[a-zA-Z_][a-zA-Z0-9_]*)*#[a-zA-Z_][a-zA-Z0-9_]*[!?]?$`)
)

// Input describes a non-model lookup and whether it identified a unique model.
type Input struct {
	Kind          string `json:"kind"`
	Target        string `json:"target"`
	ModelInferred bool   `json:"model_inferred"`
}

type resolvedInput struct {
	*Input                      // nil for direct model lookups
	subject, controller, action string
	name, modelPath             string
	modelErr                    error
}

func resolveInput(root string, cfg config.Config, raw string, p *pluralize.Pluralizer) (resolvedInput, error) {
	var in resolvedInput
	var candidates []string
	if strings.Contains(raw, "#") {
		if !actionPattern.MatchString(raw) {
			return in, fmt.Errorf("%w: %q", ErrInvalidAction, raw)
		}
		in.Input = &Input{Kind: "action", Target: raw}
		in.subject = raw
		in.controller, in.action, _ = strings.Cut(raw, "#")
		candidates = related.ResourceCandidates(in.controller, "", p)
	} else if strings.HasSuffix(raw, ".rb") {
		var err error
		candidates, err = in.resolveFile(root, cfg, raw, p)
		if err != nil {
			return in, err
		}
	}
	if in.Input == nil {
		file, err := model.ResolveName(root, cfg.ModelsPath, raw, p)
		if err != nil {
			return in, fmt.Errorf("%w: %w", ErrModelNotFound, err)
		}
		in.modelPath = file
		in.name, err = ModelName(config.ResolvePath(root, cfg.ModelsPath), file)
		if err != nil {
			return in, err
		}
	} else {
		in.name, in.modelErr = inferModel(root, cfg.ModelsPath, candidates)
		if in.modelErr == nil {
			in.ModelInferred = true
			in.modelPath = filepath.Join(config.ResolvePath(root, cfg.ModelsPath), in.name+".rb")
		}
	}
	if in.controller == "" && in.name != "" {
		in.controller = path.Join(path.Dir(in.name), p.Pluralize(path.Base(in.name)))
	}
	return in, nil
}

// A file outside the controller and service roots goes through the existing model path resolver.
func (in *resolvedInput) resolveFile(root string, cfg config.Config, raw string, p *pluralize.Pluralizer) ([]string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var candidates []string
	file := config.ResolvePath(root, related.NormalizeInput(raw))
	dirs := []struct{ kind, base, suffix string }{
		{"controller", cfg.ControllersPath, "_controller.rb"},
		{"service", cfg.ServicesPath, ".rb"},
	}
	for _, dir := range dirs {
		rel, err := filepath.Rel(config.ResolvePath(root, dir.base), file)
		if err != nil || !filepath.IsLocal(rel) || !strings.HasSuffix(rel, dir.suffix) {
			continue
		}
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", ErrInputNotFound, raw)
		}
		in.Input = &Input{Kind: dir.kind, Target: raw}
		subject, err := filepath.Rel(root, file)
		if err != nil || !filepath.IsLocal(subject) {
			subject = file
		}
		in.subject = filepath.ToSlash(subject)
		if dir.kind == "controller" {
			in.controller = strings.TrimSuffix(filepath.ToSlash(rel), dir.suffix)
			candidates = related.ResourceCandidates(rel, dir.suffix, p)
		} else {
			candidates = related.ServiceCandidates(rel, p)
		}
		return candidates, nil
	}
	return nil, nil
}

// ambiguousModelError lists the models that fit a lookup equally well, sorted by name.
type ambiguousModelError struct{ candidates []string }

func (e *ambiguousModelError) Error() string {
	return "ambiguous model: " + strings.Join(e.candidates, ", ")
}

// ListNames is sorted. Keep all matches at the best rank so traversal order cannot decide an ambiguous lookup.
func inferModel(root, dir string, candidates []string) (string, error) {
	names, err := model.ListNames(root, dir)
	if err != nil {
		return "", err
	}
	var exact, fallback []string
	for _, name := range names {
		if slices.Contains(candidates, name) {
			exact = append(exact, name)
		} else if slices.ContainsFunc(candidates, func(candidate string) bool { return path.Base(name) == path.Base(candidate) }) {
			fallback = append(fallback, name)
		}
	}
	if len(exact) == 0 {
		exact = fallback
	}
	switch len(exact) {
	case 0:
		return "", errors.New("no matching model found")
	case 1:
		return exact[0], nil
	default:
		return "", &ambiguousModelError{candidates: exact}
	}
}

func (in resolvedInput) hasAction(root string, cfg config.Config) bool {
	file := filepath.Join(config.ResolvePath(root, cfg.ControllersPath), in.controller+"_controller.rb")
	summary, err := controllers.Parse(file, root, cfg.ControllersPath)
	return err == nil && slices.ContainsFunc(summary.Actions, func(action string) bool { return strings.TrimSpace(action) == in.action })
}
