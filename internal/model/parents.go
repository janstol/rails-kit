package model

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/config"
)

// Parent is a parent class of a model.
type Parent struct {
	PathName string   // path below the autoload directory without the extension, such as "admin/order", plus the rest of the name for a class nested in the file's main class
	Summary  *Summary // what the class itself declares
}

// WalkParents calls visit for the parent class of a model, then for the parent of that class and so on, until visit returns false. It ends at ApplicationRecord, even if that is in the project. The files are all others that were read, in reading order, with their syntax errors. The unresolved parent is the one at which the chain ended, or nil if it has none, is a part of Rails or is not a constant.
func WalkParents(modelPath, railsRoot string, cfg config.Config, visit func(Parent) bool) ([]File, *Unresolved, error) {
	c, err := newConstants(railsRoot, cfg)
	if err != nil {
		return nil, nil, err
	}
	defer c.close()
	return c.walkParents(modelPath, railsRoot, cfg.ModelsPath, visit)
}

func (c *constants) walkParents(modelPath, railsRoot, modelsPath string, visit func(Parent) bool) ([]File, *Unresolved, error) {
	c.read = nil
	file := c.load(modelPath)
	if file.err != nil {
		return nil, nil, file.err
	}
	var unresolved *Unresolved
	if file.parsed.Program != nil {
		_, className := astutil.SummaryPath(modelPath, railsRoot, modelsPath)
		if main := mainDefinitions(file.parsed.Src, file.parsed.Program, className); len(main) > 0 {
			f := follower{constants: c, railsRoot: railsRoot, result: &Inherited{Model: &Summary{ClassName: className}}, model: constant{name: main[0].name, file: file, definitions: main}}
			unresolved = f.walkParents(visit)
		}
	}
	var files []File
	for _, read := range c.read {
		if read != file {
			files = append(files, File{Path: read.path, ParseErrors: read.parsed.Diagnostics})
		}
	}
	return files, unresolved, nil
}

// walkParents is WalkParents without the files. A parent that is assigned a value is visited too.
func (f *follower) walkParents(visit func(Parent) bool) *Unresolved {
	visited := []string{f.model.name}
	for class := f.model; ; {
		d := superclassDefinition(class.definitions)
		if d == nil {
			return nil
		}
		segments, _, isConstant := constantPath(d.superclass)
		if !isConstant || len(segments) == 1 && segments[0] == "ApplicationRecord" {
			return nil
		}
		ref, parent, reason := f.constants.superclass(class)
		if reason == ReasonDynamic && parent.file == nil {
			reason = ReasonNotFound // the constant is inside one that is assigned a value
		}
		if reason != "" && reason != ReasonDynamic {
			return f.unresolved(KindParent, *ref, class, reason)
		}
		if slices.Contains(visited, parent.name) {
			return nil
		}
		visited = append(visited, parent.name)

		if parent.file == class.file { // the class can be opened there although Rails loads it from its own file
			if path := f.constants.impliedPath(parent.name); path != "" {
				if implied := f.constants.load(path).constant(parent.name); implied != nil {
					parent = *implied
				}
			}
		}
		if !visit(Parent{PathName: f.constants.pathName(parent), Summary: f.parentSummary(parent)}) {
			return nil
		}
		class = parent
	}
}

// parentSummary is summary that also reads the block of a class assigned as in `Base = Class.new(ApplicationRecord) do`. If the file has no class statement, everything in it is read, as for a model.
func (f *follower) parentSummary(c constant) *Summary {
	s := f.summary(c)
	values := c.file.assigned[c.name]
	if c.isAssigned() && !slices.ContainsFunc(c.file.definitions, isClass) {
		values = []parser.Node{c.file.parsed.Program}
	}
	w := newModelWalker(c.file.parsed.Src, s)
	for _, value := range values {
		w.walk(value, c.name, nil, assignedClasses(c.file.parsed.Src, c.file.assigned, c.name))
	}
	return s
}

// pathName returns Parent.PathName for a class.
func (c *constants) pathName(class constant) string {
	name := astutil.Underscore(class.name)
	abs, err := filepath.Abs(class.file.path)
	if err != nil {
		return name
	}
	dir := c.autoloadDir(abs)
	if dir == "" {
		return name
	}
	rel, className := astutil.SummaryPath(abs, dir, dir)
	rel = strings.TrimSuffix(rel, ".rb")
	if strings.EqualFold(className, class.name) {
		return rel
	}
	main := mainDefinitions(class.file.parsed.Src, class.file.parsed.Program, className)
	if len(main) == 0 || main[0].name == class.name {
		return rel
	}
	if rest, nested := strings.CutPrefix(class.name, main[0].name+"::"); nested {
		return rel + "/" + astutil.Underscore(rest)
	}
	return name
}
