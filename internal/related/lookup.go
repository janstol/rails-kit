package related

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
)

// ResolveLookup maps an arbitrary user input (model name, file path) to the
// canonical model name and its plural form used for category discovery.
func ResolveLookup(root string, cfg config.Config, input string, p *pluralize.Pluralizer) (string, string, error) {
	input = NormalizeInput(input)
	if strings.HasSuffix(input, ".rb") {
		if name, plural, err := resolveModel(root, cfg.ModelsPath, input, p); err == nil {
			return name, plural, nil
		}
	}

	if IsPathInput(cfg, input) {
		return ResolvePath(root, cfg, input, p)
	}

	name := NormalizeNameWithPrefixes(input, PathPrefixes(cfg))
	resolved, err := model.ResolveName(root, cfg.ModelsPath, name, p)
	if err != nil {
		return "", "", err
	}
	rel, relErr := filepath.Rel(config.ResolvePath(root, cfg.ModelsPath), resolved)
	if relErr == nil {
		name = strings.TrimSuffix(filepath.ToSlash(rel), ".rb")
	}

	return name, p.Pluralize(filepath.Base(name)), nil
}

// IsPathInput reports whether the input looks like a file path rather than a
// bare model name (e.g. it starts with a known configured directory prefix,
// ends with a known file extension, or is absolute).
func IsPathInput(cfg config.Config, input string) bool {
	if strings.HasSuffix(input, ".rb") || strings.HasSuffix(input, ".yml") || strings.HasSuffix(input, ".yaml") {
		return true
	}
	normalized := filepath.ToSlash(input)
	for _, prefix := range PathPrefixes(cfg) {
		if strings.HasPrefix(normalized, prefix) {
			return true
		}
	}
	return filepath.IsAbs(input)
}

// ResolvePath maps a related-file path (controller, view, fixture, etc.) back
// to its canonical model name before category discovery runs.
func ResolvePath(root string, cfg config.Config, input string, p *pluralize.Pluralizer) (string, string, error) {
	name, err := resolvePathModelName(root, cfg, input, p)
	if err != nil {
		return "", "", err
	}
	resolved, err := model.Resolve(root, cfg.ModelsPath, name)
	if err != nil {
		return "", "", err
	}
	rel, relErr := filepath.Rel(config.ResolvePath(root, cfg.ModelsPath), resolved)
	if relErr != nil {
		return "", "", fmt.Errorf("model not under models path: %s", input)
	}
	name = strings.TrimSuffix(filepath.ToSlash(rel), ".rb")
	return name, p.Pluralize(filepath.Base(name)), nil
}

// resolvePathModelName maps a supported related-file path back to its
// canonical model name before category discovery runs.
func resolvePathModelName(root string, cfg config.Config, input string, p *pluralize.Pluralizer) (string, error) {
	if rel, ok := trimInputPrefix(root, input, cfg.ModelsPath); ok && strings.HasSuffix(rel, ".rb") {
		return strings.TrimSuffix(filepath.ToSlash(rel), ".rb"), nil
	}
	if rel, ok := trimInputPrefix(root, input, cfg.FixturesPath); ok && (strings.HasSuffix(rel, ".yml") || strings.HasSuffix(rel, ".yaml")) {
		return resolveFixtureModel(root, cfg.ModelsPath, filepath.ToSlash(rel), p), nil
	}
	if rel, ok := trimInputPrefix(root, input, cfg.SpecFixturesPath); ok && (strings.HasSuffix(rel, ".yml") || strings.HasSuffix(rel, ".yaml")) {
		return resolveFixtureModel(root, cfg.ModelsPath, filepath.ToSlash(rel), p), nil
	}

	cleaned := NormalizeInput(input)
	cleanedSlash := filepath.ToSlash(cleaned)
	if filepath.IsAbs(cleaned) {
		if rel, err := filepath.Rel(root, cleaned); err == nil && !strings.HasPrefix(rel, "..") {
			cleanedSlash = filepath.ToSlash(rel)
		}
	}

	if (strings.HasSuffix(cleanedSlash, ".yml") || strings.HasSuffix(cleanedSlash, ".yaml")) && !strings.Contains(cleanedSlash, "/") {
		return resolveFixtureModel(root, cfg.ModelsPath, cleanedSlash, p), nil
	}

	return resolveExistingCandidate(root, cfg.ModelsPath, input, PathCandidates(cfg, cleanedSlash, p))
}

// PathCandidates returns all possible model names before lookup for a root-relative related path.
func PathCandidates(cfg config.Config, cleanedSlash string, p *pluralize.Pluralizer) []string {
	type pathRule struct {
		prefix  string
		resolve func(rel string) []string
	}

	rules := []pathRule{
		{prefix: cfg.ControllersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_controller.rb", p)
		}},
		{prefix: cfg.TestControllersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_controller_test.rb", p)
		}},
		{prefix: cfg.SpecControllersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_controller_spec.rb", p)
		}},
		{prefix: cfg.HelpersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_helper.rb", p)
		}},
		{prefix: cfg.DecoratorsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_decorator.rb", p)
		}},
		{prefix: cfg.PresentersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_presenter.rb", p)
		}},
		{prefix: cfg.JobsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_job.rb", p)
		}},
		{prefix: cfg.MailersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_mailer.rb", p)
		}},
		{prefix: cfg.FormersPath, resolve: func(rel string) []string {
			return StemCandidates(rel, "_former.rb", p)
		}},
		{prefix: cfg.ServicesPath, resolve: func(rel string) []string {
			return ServiceCandidates(rel, p)
		}},
		{prefix: cfg.DatagridsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_datagrid.rb", p)
		}},
		{prefix: cfg.TestModelsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_test.rb", p)
		}},
		{prefix: cfg.SpecModelsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_spec.rb", p)
		}},
		{prefix: cfg.SpecRequestsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_spec.rb", p)
		}},
		{prefix: cfg.SpecSystemPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_spec.rb", p)
		}},
		{prefix: cfg.TestSystemPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_test.rb", p)
		}},
		{prefix: cfg.SpecHelpersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_helper_spec.rb", p)
		}},
		{prefix: cfg.TestHelpersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_helper_test.rb", p)
		}},
		{prefix: cfg.SpecJobsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_job_spec.rb", p)
		}},
		{prefix: cfg.TestJobsPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_job_test.rb", p)
		}},
		{prefix: cfg.SpecMailersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_mailer_spec.rb", p)
		}},
		{prefix: cfg.TestMailersPath, resolve: func(rel string) []string {
			return ResourceCandidates(rel, "_mailer_test.rb", p)
		}},
		{prefix: cfg.SpecServicesPath, resolve: func(rel string) []string {
			return StemCandidates(rel, "_service_spec.rb", p)
		}},
		{prefix: cfg.TestServicesPath, resolve: func(rel string) []string {
			return StemCandidates(rel, "_service_test.rb", p)
		}},
		{prefix: cfg.FixturesPath, resolve: func(rel string) []string {
			return FixtureCandidates(rel, p)
		}},
		{prefix: cfg.SpecFixturesPath, resolve: func(rel string) []string {
			return FixtureCandidates(rel, p)
		}},
		{prefix: cfg.ViewsPath, resolve: func(rel string) []string {
			return ViewCandidates(rel, p)
		}},
	}

	for _, rule := range rules {
		if rel, ok := trimStaticPrefix(cleanedSlash, filepath.Clean(rule.prefix)); ok {
			return rule.resolve(rel)
		}
	}

	return nil
}

func trimInputPrefix(root, input, configuredPath string) (string, bool) {
	cleaned := NormalizeInput(input)
	cleanedSlash := filepath.ToSlash(cleaned)
	if filepath.IsAbs(cleaned) {
		if rel, err := filepath.Rel(root, cleaned); err == nil && !strings.HasPrefix(rel, "..") {
			cleanedSlash = filepath.ToSlash(rel)
		}
	}

	if rel, ok := trimStaticPrefix(cleanedSlash, filepath.ToSlash(filepath.Clean(configuredPath))); ok {
		return rel, true
	}
	if rel, ok := trimStaticPrefix(cleanedSlash, filepath.ToSlash(config.ResolvePath(root, configuredPath))); ok {
		return rel, true
	}
	return "", false
}

func trimStaticPrefix(inputSlash, prefix string) (string, bool) {
	prefix = strings.TrimSuffix(filepath.ToSlash(prefix), "/")
	if inputSlash == prefix {
		return "", true
	}
	if strings.HasPrefix(inputSlash, prefix+"/") {
		return strings.TrimPrefix(inputSlash, prefix+"/"), true
	}
	return "", false
}

func resolveExistingCandidate(root, modelsPath, input string, candidates []string) (string, error) {
	var tried []string
	for _, candidate := range candidates {
		if candidate == "" || slices.Contains(tried, candidate) {
			continue
		}
		tried = append(tried, candidate)
		if _, err := model.Find(root, modelsPath, candidate); err == nil {
			return candidate, nil
		}
	}
	if len(tried) == 0 {
		return "", fmt.Errorf("unsupported related path: %s", input)
	}
	return "", fmt.Errorf("model file not found for '%s' (tried: %s)", input, strings.Join(tried, ", "))
}

// ResourceCandidates returns model name candidates from a controller/decorator/test path.
func ResourceCandidates(rel, suffix string, p *pluralize.Pluralizer) []string {
	if !strings.HasSuffix(rel, suffix) {
		return nil
	}
	trimmed := strings.TrimSuffix(filepath.ToSlash(rel), suffix)
	return singularPaths(filepath.Dir(trimmed), filepath.Base(trimmed), p)
}

// singularPaths returns dir joined with each possible singular of base, the preferred one first.
func singularPaths(dir, base string, p *pluralize.Pluralizer) []string {
	var paths []string
	for _, singular := range p.SingularCandidates(base) {
		paths = append(paths, filepath.ToSlash(filepath.Join(dir, singular)))
	}
	return paths
}

// StemCandidates returns model name candidates from a service/former path by
// progressively trimming underscore-delimited suffixes.
func StemCandidates(rel, suffix string, p *pluralize.Pluralizer) []string {
	if !strings.HasSuffix(rel, suffix) {
		return nil
	}
	trimmed := strings.TrimSuffix(filepath.ToSlash(rel), suffix)
	dir := filepath.Dir(trimmed)
	stem := filepath.Base(trimmed)
	parts := strings.Split(stem, "_")
	var candidates []string
	for i := len(parts); i >= 1; i-- {
		candidates = append(candidates, singularPaths(dir, strings.Join(parts[:i], "_"), p)...)
	}
	return candidates
}

// ServiceCandidates includes the enclosing resource for operations such as users/create.rb.
func ServiceCandidates(rel string, p *pluralize.Pluralizer) []string {
	if !strings.HasSuffix(rel, ".rb") {
		return nil
	}
	candidates := StemCandidates(rel, "_service.rb", p)
	if dir := filepath.Dir(rel); dir != "." {
		candidates = append(candidates, singularPaths(filepath.Dir(dir), filepath.Base(dir), p)...)
	} else if len(candidates) == 0 {
		candidates = StemCandidates(rel, ".rb", p)
	}
	return candidates
}

// ViewCandidates returns model name candidates from a view path by
// singularizing each directory segment.
func ViewCandidates(rel string, p *pluralize.Pluralizer) []string {
	parts := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
	if len(parts) == 1 && parts[0] == "." {
		return nil
	}
	var candidates []string
	for i := len(parts) - 1; i >= 0; i-- {
		candidates = append(candidates, singularPaths(filepath.Join(parts[:i]...), parts[i], p)...)
	}
	return candidates
}

// resolveFixtureModel returns the first candidate for a fixture path that names a model. An ambiguous candidate ends the search, and if there is no model, the preferred candidate is returned, so that the caller reports the error for it.
func resolveFixtureModel(root, modelsPath, rel string, p *pluralize.Pluralizer) string {
	candidates := FixtureCandidates(rel, p)
	for _, candidate := range candidates {
		if _, err := model.Find(root, modelsPath, candidate); err == nil || model.IsAmbiguousError(err) {
			return candidate
		}
	}
	if len(candidates) == 0 { // a word configured with an empty singular
		return ""
	}
	return candidates[0]
}

// FixtureCandidates returns model name candidates from a fixture file path (relative).
func FixtureCandidates(rel string, p *pluralize.Pluralizer) []string {
	slashed := filepath.ToSlash(rel)
	slashed = strings.TrimSuffix(slashed, ".yml")
	trimmed := strings.TrimSuffix(slashed, ".yaml")
	return singularPaths(filepath.Dir(trimmed), filepath.Base(trimmed), p)
}

// NormalizeInput cleans a user-provided path string.
func NormalizeInput(input string) string {
	input = strings.ReplaceAll(input, "\\", string(filepath.Separator))
	input = strings.ReplaceAll(input, "/", string(filepath.Separator))
	return filepath.Clean(input)
}

// PathPrefixes returns normalized directory prefixes from config for path detection.
func PathPrefixes(cfg config.Config) []string {
	paths := []string{
		cfg.ModelsPath,
		cfg.ControllersPath,
		cfg.ViewsPath,
		cfg.HelpersPath,
		cfg.DecoratorsPath,
		cfg.PresentersPath,
		cfg.JobsPath,
		cfg.MailersPath,
		cfg.FormersPath,
		cfg.ServicesPath,
		cfg.DatagridsPath,
		cfg.TestModelsPath,
		cfg.TestControllersPath,
		cfg.TestSystemPath,
		cfg.TestHelpersPath,
		cfg.TestJobsPath,
		cfg.TestMailersPath,
		cfg.TestServicesPath,
		cfg.FixturesPath,
		cfg.SpecModelsPath,
		cfg.SpecControllersPath,
		cfg.SpecFixturesPath,
		cfg.SpecRequestsPath,
		cfg.SpecSystemPath,
		cfg.SpecHelpersPath,
		cfg.SpecJobsPath,
		cfg.SpecMailersPath,
		cfg.SpecServicesPath,
	}
	var prefixes []string
	for _, path := range paths {
		normalized := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(path)), "/")
		if normalized == "." || normalized == "" {
			continue
		}
		prefixes = append(prefixes, normalized+"/")
	}
	return prefixes
}

// resolveModel maps a .rb file path back to the canonical model name.
func resolveModel(root, modelsPath, input string, p *pluralize.Pluralizer) (string, string, error) {
	resolved, err := model.Resolve(root, modelsPath, input)
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(config.ResolvePath(root, modelsPath), resolved)
	if err != nil {
		return "", "", fmt.Errorf("model not under models path: %s", input)
	}
	name := strings.TrimSuffix(filepath.ToSlash(rel), ".rb")
	return name, p.Pluralize(filepath.Base(name)), nil
}
