package cmd

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/prism"
)

var prismRunner = prism.Runner{}
var skeletonExcludes []string

const maxSkeletonFiles = 500

type skeletonInput struct {
	path    string
	relPath string
}

// skeletonJSON is always an array under "files", regardless of how many
// files were resolved — the specific single-vs-many shape switch this item
// exists to remove.
type skeletonJSON struct {
	Files []prism.File `json:"files"`
}

var skeletonCmd = &cobra.Command{
	Use:   "skeleton <path-or-model> [path-or-model...]",
	Short: "Compact Ruby AST skeleton via Prism",
	Long: `Show compact structural skeletons for Ruby files using Prism.

Inputs can be Rails-root-relative .rb paths, absolute .rb paths under the
Rails root, model names, directories, or glob patterns. Plural model names
fall back to the singular model. Directories are searched recursively. Quote
globs to have rails-kit expand them from the Rails root. Use repeatable
--exclude patterns to prune directory discovery; at most 500 unique files may
be inspected at once.`,
	ValidArgsFunction: completeSkeletonArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		root, cfg, err := loadConfig()
		if err != nil {
			return err
		}

		inputs, err := resolveSkeletonPathsWithExcludes(root, cfg, args, skeletonExcludes)
		if err != nil {
			return err
		}

		parentCtx := cmd.Context()
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		ctx, cancel := context.WithTimeout(parentCtx, skeletonTimeout(len(inputs)))
		defer cancel()

		paths := make([]string, len(inputs))
		for i, input := range inputs {
			paths[i] = input.path
		}
		files, err := prismRunner.ParseFiles(ctx, paths)
		if err != nil {
			return coded(codeParseError, err)
		}
		var warnings []jsonWarning // not printed to stderr, since the output itself lists syntax errors
		for i := range files {
			files[i].RelPath = inputs[i].relPath
			warnings = append(warnings, syntaxWarnings(root, inputs[i].path, files[i].Diagnostics)...)
		}

		if jsonFlag {
			return printJSON(cmd, skeletonJSON{Files: files}, warnings...)
		}
		for _, file := range files {
			fmt.Print(prism.Format(file))
		}
		return nil
	},
}

func init() {
	registerCommand(rootCmd, skeletonCmd, someArgs, commandSpec{
		flags:   map[string]flagRules{"exclude": {PerItem: true, NonEmpty: true, Format: "rails_root_relative_glob"}},
		effects: prismEffects(nil),
	})
	skeletonCmd.Flags().StringArrayVar(&skeletonExcludes, "exclude", nil, "Exclude a Rails-root-relative glob from directory discovery (repeatable)")
}

func skeletonTimeout(fileCount int) time.Duration {
	// prismRunner shares one pooled Parser (pool size min(NumCPU, len(paths)))
	// across the whole batch: at most `workers` cold starts (~150-160ms each,
	// paid concurrently), then warm parses for every other file. See
	// internal/prism.Runner.ParseFiles's doc comment for the authoritative
	// explanation. base covers one cold start plus process start and file
	// I/O, with wide margin for a cold/loaded CI box; perExtra is a warm-parse
	// margin, not a per-file cold-start estimate.
	//
	// maxTimeout is unreachable today: resolveSkeletonPathsWithExcludes caps
	// fileCount at maxSkeletonFiles (500) before this function ever runs, and
	// base+perExtra*(500-1) stays under maxTimeout. It's kept as
	// defense-in-depth should that cap ever be raised.
	const (
		base       = 5 * time.Second
		perExtra   = 20 * time.Millisecond
		maxTimeout = 20 * time.Second
	)
	if fileCount <= 1 {
		return base
	}
	timeout := base + time.Duration(fileCount-1)*perExtra
	if timeout > maxTimeout {
		return maxTimeout
	}
	return timeout
}

func resolveSkeletonPaths(root string, cfg config.Config, inputs []string) ([]skeletonInput, error) {
	return resolveSkeletonPathsWithExcludes(root, cfg, inputs, nil)
}

func resolveSkeletonPathsWithExcludes(root string, cfg config.Config, inputs, excludes []string) ([]skeletonInput, error) {
	// Model lookup and filepath.Glob return paths that include root, and resolveRubyPath would join a relative root onto them a second time.
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolving Rails root: %w", err)
	}
	normalizedExcludes, err := validateSkeletonExcludes(excludes)
	if err != nil {
		return nil, err
	}
	var resolved []skeletonInput
	seen := make(map[string]bool)
	for _, input := range inputs {
		expanded, err := expandSkeletonInput(root, cfg, input, normalizedExcludes)
		if err != nil {
			return nil, err
		}
		for _, item := range expanded {
			canonical, err := filepath.EvalSymlinks(item.path)
			if err != nil {
				return nil, fmt.Errorf("resolving Ruby file: %w", err)
			}
			canonical, err = filepath.Abs(canonical)
			if err != nil {
				return nil, fmt.Errorf("resolving Ruby file: %w", err)
			}
			if seen[canonical] {
				continue
			}
			seen[canonical] = true
			resolved = append(resolved, item)
			if len(resolved) > maxSkeletonFiles {
				return nil, fmt.Errorf("skeleton resolved more than %d unique files; narrow the inputs or add --exclude", maxSkeletonFiles)
			}
		}
	}
	return resolved, nil
}

func expandSkeletonInput(root string, cfg config.Config, input string, excludes []string) ([]skeletonInput, error) {
	if !strings.ContainsAny(input, "*?[") {
		if directory, isDirectory, err := skeletonDirectoryCandidate(root, input); err != nil {
			return nil, err
		} else if isDirectory {
			return expandSkeletonDirectory(root, input, directory, excludes)
		}
		path, relPath, err := resolveSkeletonPath(root, cfg, input)
		if err != nil {
			return nil, err
		}
		return []skeletonInput{{path: path, relPath: relPath}}, nil
	}

	pattern := input
	if !filepath.IsAbs(pattern) {
		pattern = filepath.Join(root, pattern)
	}
	var matches []string
	var err error
	if strings.Contains(pattern, "**") {
		matches, err = expandRecursiveGlob(root, input, pattern)
	} else {
		matches, err = filepath.Glob(pattern)
	}
	if err != nil {
		return nil, fmt.Errorf("invalid skeleton glob %q: %w", input, err)
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("skeleton glob %q matched no files", input)
	}
	resolved := make([]skeletonInput, 0, len(matches))
	for _, match := range matches {
		path, relPath, err := resolveRubyPath(root, match)
		if err != nil {
			return nil, fmt.Errorf("resolving match for glob %q: %w", input, err)
		}
		resolved = append(resolved, skeletonInput{path: path, relPath: relPath})
	}
	return resolved, nil
}

// expandRecursiveGlob matches a pattern containing a `**` segment, which
// filepath.Glob would treat as a single-level `*`. It walks from the pattern's
// literal prefix and matches each file with matchSkeletonPath, the same
// matcher --exclude uses. Matches come back in WalkDir's lexical order.
func expandRecursiveGlob(root, input, pattern string) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolving Rails root: %w", err)
	}
	absPattern, err := filepath.Abs(pattern)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(absRoot, absPattern)
	if err != nil || pathOutsideRoot(rel) {
		return nil, fmt.Errorf("pattern is outside Rails root: %s", input)
	}
	relPattern := filepath.ToSlash(rel)

	segments := strings.Split(relPattern, "/")
	for _, segment := range segments {
		if segment == "**" {
			continue
		}
		if _, err := path.Match(segment, ""); err != nil {
			return nil, err
		}
	}
	literal := 0
	for literal < len(segments) && !strings.ContainsAny(segments[literal], "*?[") {
		literal++
	}
	start := filepath.Join(absRoot, filepath.FromSlash(strings.Join(segments[:literal], "/")))

	var matches []string
	err = filepath.WalkDir(start, func(candidate string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if candidate == start && os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if targetInfo, statErr := os.Stat(candidate); statErr == nil && targetInfo.IsDir() {
				return nil
			}
		}
		candidateRel, relErr := filepath.Rel(absRoot, candidate)
		if relErr != nil {
			return relErr
		}
		if matchSkeletonPath(relPattern, candidateRel) {
			matches = append(matches, candidate)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return matches, nil
}

func skeletonDirectoryCandidate(root, input string) (string, bool, error) {
	// A namespaced class name is never a directory, and Windows rejects the colons with an error other than "not exist".
	if strings.Contains(input, "::") {
		return "", false, nil
	}
	candidate := input
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	absPath, err := filepath.Abs(candidate)
	if err != nil {
		return "", false, fmt.Errorf("resolving directory: %w", err)
	}
	info, err := os.Lstat(absPath)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("checking skeleton input %s: %w", input, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		targetInfo, statErr := os.Stat(absPath)
		if statErr == nil && targetInfo.IsDir() {
			return "", false, fmt.Errorf("skeleton does not follow directory symlinks: %s", input)
		}
		return "", false, nil
	}
	return absPath, info.IsDir(), nil
}

func expandSkeletonDirectory(root, original, directory string, excludes []string) ([]skeletonInput, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolving Rails root: %w", err)
	}
	rel, err := filepath.Rel(absRoot, directory)
	if err != nil || pathOutsideRoot(rel) {
		return nil, fmt.Errorf("directory is outside Rails root: %s", original)
	}
	actualRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("resolving Rails root: %w", err)
	}
	actualDirectory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, fmt.Errorf("resolving directory: %w", err)
	}
	actualRel, err := filepath.Rel(actualRoot, actualDirectory)
	if err != nil || pathOutsideRoot(actualRel) {
		return nil, fmt.Errorf("directory is outside Rails root: %s", original)
	}

	var resolved []skeletonInput
	err = filepath.WalkDir(directory, func(candidate string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		candidateRel, relErr := filepath.Rel(absRoot, candidate)
		if relErr != nil {
			return relErr
		}
		normalizedRel := filepath.ToSlash(candidateRel)
		if candidate != directory && entry.IsDir() && matchesAnySkeletonExclude(normalizedRel, excludes) {
			return filepath.SkipDir
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if targetInfo, statErr := os.Stat(candidate); statErr == nil && targetInfo.IsDir() {
				return nil
			}
		}
		if entry.IsDir() || filepath.Ext(candidate) != ".rb" {
			return nil
		}
		if matchesAnySkeletonExclude(normalizedRel, excludes) {
			return nil
		}
		filePath, relPath, resolveErr := resolveRubyPath(root, candidate)
		if resolveErr != nil {
			return resolveErr
		}
		resolved = append(resolved, skeletonInput{path: filePath, relPath: relPath})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking skeleton directory %s: %w", original, err)
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("skeleton directory %q contains no Ruby files after exclusions", original)
	}
	return resolved, nil
}

func validateSkeletonExcludes(patterns []string) ([]string, error) {
	normalized := make([]string, len(patterns))
	for i, pattern := range patterns {
		pattern = filepath.ToSlash(strings.TrimSpace(pattern))
		if pattern == "" {
			return nil, fmt.Errorf("skeleton exclude pattern cannot be empty")
		}
		if filepath.IsAbs(patterns[i]) || path.IsAbs(pattern) {
			return nil, fmt.Errorf("skeleton exclude pattern must be Rails-root-relative: %q", patterns[i])
		}
		segments := strings.Split(pattern, "/")
		for _, segment := range segments {
			if segment == ".." {
				return nil, fmt.Errorf("skeleton exclude pattern cannot traverse outside the Rails root: %q", patterns[i])
			}
			if segment == "**" {
				continue
			}
			if _, err := path.Match(segment, ""); err != nil {
				return nil, fmt.Errorf("invalid skeleton exclude pattern %q: %w", patterns[i], err)
			}
		}
		normalized[i] = strings.TrimPrefix(path.Clean(pattern), "./")
	}
	return normalized, nil
}

func matchesAnySkeletonExclude(rel string, patterns []string) bool {
	for _, pattern := range patterns {
		if matchSkeletonPath(pattern, rel) {
			return true
		}
	}
	return false
}

func matchSkeletonPath(pattern, rel string) bool {
	patternSegments := strings.Split(pattern, "/")
	valueSegments := strings.Split(filepath.ToSlash(rel), "/")
	type state struct{ pattern, value int }
	memo := make(map[state]bool)
	visited := make(map[state]bool)
	var match func(int, int) bool
	match = func(patternIndex, valueIndex int) bool {
		key := state{pattern: patternIndex, value: valueIndex}
		if visited[key] {
			return memo[key]
		}
		visited[key] = true

		var result bool
		switch {
		case patternIndex == len(patternSegments):
			result = valueIndex == len(valueSegments)
		case patternSegments[patternIndex] == "**":
			result = match(patternIndex+1, valueIndex) ||
				(valueIndex < len(valueSegments) && match(patternIndex, valueIndex+1))
		case valueIndex < len(valueSegments):
			segmentMatch, err := path.Match(patternSegments[patternIndex], valueSegments[valueIndex])
			result = err == nil && segmentMatch && match(patternIndex+1, valueIndex+1)
		}
		memo[key] = result
		return result
	}
	return match(0, 0)
}

func pathOutsideRoot(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveSkeletonPath(root string, cfg config.Config, input string) (string, string, error) {
	if filepath.Ext(input) != "" || strings.Contains(input, string(filepath.Separator)) || strings.Contains(input, "/") {
		return resolveRubyPath(root, input)
	}

	path, err := model.ResolveName(root, cfg.ModelsPath, input, pluralize.New(cfg.Plurals))
	if err != nil {
		return "", "", fmt.Errorf("resolving model or Ruby path: %w", err)
	}
	return resolveRubyPath(root, path)
}

func resolveRubyPath(root, input string) (string, string, error) {
	path := input
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, input)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", "", fmt.Errorf("resolving path: %w", err)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", fmt.Errorf("resolving Rails root: %w", err)
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("ruby file is outside Rails root: %s", input)
	}
	// Existence is checked before the extension so a mistyped directory
	// (app/modelz) reports "not found" rather than a misleading .rb error.
	info, err := os.Stat(absPath)
	if err != nil {
		return "", "", fmt.Errorf("file or directory not found: %s", input)
	}
	if filepath.Ext(absPath) != ".rb" {
		return "", "", fmt.Errorf("skeleton only supports Ruby files ending in .rb: %s", input)
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("skeleton only supports regular Ruby files: %s", input)
	}
	actualRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", "", fmt.Errorf("resolving Rails root: %w", err)
	}
	actualPath, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", "", fmt.Errorf("resolving Ruby file: %w", err)
	}
	actualRel, err := filepath.Rel(actualRoot, actualPath)
	if err != nil || actualRel == ".." || strings.HasPrefix(actualRel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("ruby file is outside Rails root: %s", input)
	}
	return absPath, filepath.ToSlash(rel), nil
}
