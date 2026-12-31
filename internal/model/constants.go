package model

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/prism"
)

// Reason says why a parent class or an included module was not followed.
type Reason string

const (
	ReasonNotFound   Reason = "not_found"  // not in the project, or not where Rails would load it from
	ReasonDynamic    Reason = "dynamic"    // not a constant, or a constant that is assigned a value
	ReasonCycle      Reason = "cycle"      // the class is its own ancestor
	ReasonUnreadable Reason = "unreadable" // the file can't be read
)

// constants finds the source of constants by the naming conventions of Rails. Every file is read once.
type constants struct {
	parser *prism.Parser
	dirs   []string // autoload directories in search order
	files  map[string]*sourceFile
	read   []*sourceFile // the files used for the current model in the order they were first needed
}

// sourceFile is a parsed file and the constants it defines.
type sourceFile struct {
	path        string
	parsed      *astutil.Parsed
	err         error // set if the file can't be read; the other fields are empty then
	definitions []definition
	assigned    map[string][]parser.Node // values of the constants set with `Base = ...`, by full name
}

// constant is the result of a lookup. A namespace that exists only as a directory has no file. A constant that is assigned a value has a file, but no definitions.
type constant struct {
	name        string
	file        *sourceFile
	definitions []definition // all statements in file that open it
}

// reference is the use of a constant as a superclass or in an include.
type reference struct {
	node    parser.Node
	file    *sourceFile
	nesting []string // see definition.nesting
	offset  int      // position of the include call, only set by includes
}

func newConstants(railsRoot string, cfg config.Config) (*constants, error) {
	p, err := prism.NewParser(context.Background())
	if err != nil {
		return nil, err
	}
	return &constants{parser: p, dirs: autoloadDirs(railsRoot, cfg), files: map[string]*sourceFile{}}, nil
}

func (c *constants) close() {
	_ = c.parser.Close(context.Background()) // nothing left to do with an error
}

// autoloadDirs returns the configured model directories and then every other app/* and app/*/concerns, like Rails.
func autoloadDirs(railsRoot string, cfg config.Config) []string {
	dirs := []string{config.ResolvePath(railsRoot, cfg.ModelsPath), config.ResolvePath(railsRoot, cfg.ModelConcernsPath)}
	add := func(dir string) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	app := filepath.Join(railsRoot, "app")
	entries, _ := os.ReadDir(app) // sorted; without app/ there is nothing to add
	for _, entry := range entries {
		switch entry.Name() {
		case "assets", "javascript", "views": // not autoloaded
			continue
		}
		add(filepath.Join(app, entry.Name()))
		add(filepath.Join(app, entry.Name(), "concerns"))
	}
	return dirs
}

// load reads and parses the file at path, or returns it from the cache.
func (c *constants) load(path string) *sourceFile {
	key := path
	if abs, err := filepath.Abs(path); err == nil {
		key = abs
	}
	if file := c.files[key]; file != nil {
		if !slices.Contains(c.read, file) { // read for an earlier model
			c.read = append(c.read, file)
		}
		return file
	}
	file := &sourceFile{path: path, parsed: &astutil.Parsed{}}
	c.files[key] = file
	c.read = append(c.read, file)

	result, src, err := c.parser.Parse(context.Background(), path)
	if err != nil {
		file.err = err
		return file
	}
	file.parsed = &astutil.Parsed{Src: src, Program: result.Value, Comments: result.Comments, Diagnostics: prism.Diagnostics(src, result.Errors)}
	if result.Value != nil {
		file.definitions = definitions(src, result.Value)
		file.assigned = assignedConstants(src, result.Value)
	}
	return file
}

// assignedConstants returns the values of the constants set with `Base = ...` or `Base ||= ...`, by full name.
func assignedConstants(src []byte, program *parser.ProgramNode) map[string][]parser.Node {
	assigned := map[string][]parser.Node{}
	add := func(nesting []string, name string, value parser.Node) {
		name = nestedName(nesting, name)
		assigned[name] = append(assigned[name], value)
	}
	var collect func(node parser.Node, nesting []string)
	collect = func(node parser.Node, nesting []string) {
		if node == nil {
			return
		}
		switch n := node.(type) {
		case *parser.ClassNode:
			nesting = append(nesting[:len(nesting):len(nesting)], nestedName(nesting, prism.Slice(src, n.ConstantPath.GetLocation())))
		case *parser.ModuleNode:
			nesting = append(nesting[:len(nesting):len(nesting)], nestedName(nesting, prism.Slice(src, n.ConstantPath.GetLocation())))
		case *parser.ConstantWriteNode:
			add(nesting, n.Name, n.Value)
		case *parser.ConstantOrWriteNode:
			add(nesting, n.Name, n.Value)
		case *parser.ConstantPathWriteNode:
			add(nesting, prism.Slice(src, n.Target.GetLocation()), n.Value)
		case *parser.ConstantPathOrWriteNode:
			add(nesting, prism.Slice(src, n.Target.GetLocation()), n.Value)
		}
		for _, child := range node.CompactChildNodes() {
			collect(child, nesting)
		}
	}
	collect(program, nil)
	return assigned
}

// constant returns the constant with exactly this full name, or nil if the file doesn't define it.
func (f *sourceFile) constant(name string) *constant {
	found := &constant{name: name, file: f}
	for _, d := range f.definitions {
		if d.name == name {
			found.definitions = append(found.definitions, d)
		}
	}
	if len(found.definitions) == 0 && len(f.assigned[name]) == 0 {
		return nil
	}
	return found
}

// superclass looks up the parent class of a class. The reference is nil if it has none. If the reason is ReasonDynamic because the parent is assigned a value, the constant says in which file.
func (c *constants) superclass(class constant) (*reference, constant, Reason) {
	d := superclassDefinition(class.definitions)
	if d == nil {
		return nil, constant{}, ""
	}
	if _, missing := d.superclass.(*parser.MissingNode); missing { // syntax error
		return nil, constant{}, ""
	}
	ref := &reference{node: d.superclass, file: class.file, nesting: d.nesting}
	parent, reason := c.resolve(*ref, class.name, nil, isClass)
	return ref, parent, reason
}

func isClass(d definition) bool {
	_, ok := d.node.(*parser.ClassNode)
	return ok
}

func isModule(d definition) bool { return !isClass(d) }

// resolve finds the constant that Ruby would use for ref: the first one in the enclosing statements from the inside out, then in the namespaces of ancestors, and then at the top level. For A::B only A is searched like that, and B must be inside it. The constant called self is skipped, because a class doesn't exist yet when its superclass is evaluated. If Rails is autoloading self from the file of ref, Ruby doesn't search the namespaces further out either. The found constant must have a definition that is accepted. The constant is valid if the reason is empty.
func (c *constants) resolve(ref reference, self string, ancestors []string, accept func(definition) bool) (constant, Reason) {
	segments, topLevel, ok := constantPath(ref.node)
	if !ok {
		return constant{}, ReasonDynamic
	}
	var namespaces []string
	if !topLevel {
		namespaces = slices.Clone(ref.nesting)
		slices.Reverse(namespaces)
		namespaces = append(namespaces, ancestors...)
	}
	autoloading := false
	for _, namespace := range append(namespaces, "") {
		if autoloading && namespace != "" {
			continue
		}
		first := segments[0]
		if namespace != "" {
			first = namespace + "::" + first
		}
		if first == self {
			autoloading = c.autoloads(ref.file, self)
			continue
		}
		name := first
		found, reason := c.find(name, segments[:1], ref)
		for i := 1; i < len(segments) && found != nil && !found.isAssigned(); i++ {
			name += "::" + segments[i]
			if name == self {
				return constant{}, ReasonNotFound
			}
			found, reason = c.find(name, segments[:i+1], ref)
		}
		if reason != "" {
			return constant{}, reason
		}
		// A namespace can be missing or assigned a value although a file defines the constant inside it.
		if full := strings.Join(append([]string{first}, segments[1:]...), "::"); name != full {
			var near *constant
			if full != self {
				near = c.findNearby(full, segments, ref)
			}
			if near == nil && found != nil {
				return constant{}, ReasonDynamic
			}
			found = near
		}
		if found == nil {
			if name == first {
				continue
			}
			return constant{}, ReasonNotFound
		}
		if found.isAssigned() {
			return *found, ReasonDynamic
		}
		if !slices.ContainsFunc(found.definitions, accept) {
			return constant{}, ReasonNotFound
		}
		return *found, ""
	}
	return constant{}, ReasonNotFound
}

func (c *constant) isAssigned() bool { return c.file != nil && len(c.definitions) == 0 }

// constantPath returns the names in a constant such as ::Admin::Order. It is not ok if the node is anything else, such as a call.
func constantPath(node parser.Node) (segments []string, topLevel, ok bool) {
	switch n := node.(type) {
	case *parser.ConstantReadNode:
		return []string{n.Name}, false, true
	case *parser.ConstantPathNode:
		if n.Name == nil {
			return nil, false, false
		}
		if n.Parent == nil {
			return []string{*n.Name}, true, true
		}
		segments, topLevel, ok = constantPath(n.Parent)
		return append(segments, *n.Name), topLevel, ok
	}
	return nil, false, false
}

// find looks for the constant with exactly this full name: in the file of the reference, then in the file that its name implies, then near the file of the reference, and then in the files of its namespaces. It returns nil if there is none. The constant is written in ref with the names in written. A reason means that the search must not go on with other names, because the constant belongs in a file that doesn't define it or can't be read.
func (c *constants) find(name string, written []string, ref reference) (*constant, Reason) {
	own := ref.file.constant(name)
	// An enclosing statement can be there only to open the namespace, as in `class User; class Vip < User`.
	if own != nil && !slices.Contains(ref.nesting, name) {
		return own, ""
	}
	if path := c.impliedPath(name); path != "" {
		file := c.load(path)
		if found := file.constant(name); found != nil {
			return found, ""
		}
		if own == nil {
			if file.err != nil {
				return nil, ReasonUnreadable
			}
			return nil, ReasonNotFound
		}
	} else if found := c.findNearby(name, written, ref); found != nil {
		return found, ""
	}
	if own != nil {
		return own, ""
	}
	for namespace := namespaceOf(name); namespace != ""; namespace = namespaceOf(namespace) {
		path := c.impliedPath(namespace)
		if path == "" {
			continue
		}
		file := c.load(path)
		if file.err != nil {
			return nil, ReasonUnreadable
		}
		if found := file.constant(name); found != nil {
			return found, ""
		}
	}
	if c.isDirectory(name) {
		return &constant{name: name}, ""
	}
	return nil, ""
}

// findNearby looks for the constant in files called like it is written in ref, in the directory of ref's file and then in those above it up to the autoload directory. This finds constants whose path doesn't follow from the full name, because of a custom inflection such as OAuth or a collapsed directory. It returns nil if there is none.
func (c *constants) findNearby(name string, written []string, ref reference) *constant {
	own, err := filepath.Abs(ref.file.path)
	if err != nil {
		return nil
	}
	top := c.autoloadDir(own)
	file := filepath.FromSlash(astutil.Underscore(strings.Join(written, "::"))) + ".rb"
	for dir := filepath.Dir(own); ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, file)
		if info, err := os.Stat(path); err == nil && !info.IsDir() && path != own {
			if found := c.load(path).constant(name); found != nil {
				return found
			}
		}
		if dir == top || top == "" { // not in an autoload directory
			return nil
		}
	}
}

// autoloadDir returns the innermost autoload directory that path is in, or "". The path must be absolute.
func (c *constants) autoloadDir(path string) string {
	innermost := ""
	for _, dir := range c.dirs {
		if abs, err := filepath.Abs(dir); err == nil && len(abs) > len(innermost) && isBelow(abs, path) {
			innermost = abs
		}
	}
	return innermost
}

func isBelow(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func namespaceOf(name string) string {
	return name[:max(strings.LastIndex(name, "::"), 0)]
}

// impliedPath returns the existing file that Rails would load the constant from, or "".
func (c *constants) impliedPath(name string) string {
	for _, dir := range c.dirs {
		path := filepath.Join(dir, filepath.FromSlash(astutil.Underscore(name))+".rb")
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() || errors.Is(err, fs.ErrPermission) {
			return path
		}
	}
	return ""
}

// autoloads reports whether file is the one that Rails loads the class or module called name from, and not that of another constant, such as user.rb for User::Base. If the path doesn't follow from the full name, because of a custom inflection or a collapsed directory, the file name decides.
func (c *constants) autoloads(file *sourceFile, name string) bool {
	if path := c.impliedPath(name); path != "" {
		return samePath(path, file.path)
	}
	namespace := namespaceOf(name)
	if namespace != "" && samePath(c.impliedPath(namespace), file.path) {
		return false
	}
	base := strings.TrimSuffix(filepath.Base(file.path), ".rb")
	return strings.EqualFold(strings.ReplaceAll(base, "_", ""), strings.TrimPrefix(name[len(namespace):], "::"))
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && absA == absB
}

var errFound = errors.New("found")

// isDirectory reports whether Rails creates a module with this name for a directory with Ruby files. An autoload directory such as app/models/concerns is not a namespace.
func (c *constants) isDirectory(name string) bool {
	for _, dir := range c.dirs {
		path := filepath.Join(dir, filepath.FromSlash(astutil.Underscore(name)))
		if slices.Contains(c.dirs, path) {
			continue
		}
		err := filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".rb") {
				return errFound
			}
			return nil
		})
		if errors.Is(err, errFound) {
			return true
		}
	}
	return false
}
