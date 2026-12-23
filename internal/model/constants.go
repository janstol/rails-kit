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
	read   []*sourceFile // the files in the order they were read
}

// sourceFile is a parsed file and the constants it defines.
type sourceFile struct {
	path        string
	parsed      *astutil.Parsed
	err         error // set if the file can't be read; the other fields are empty then
	definitions []definition
	assigned    map[string]bool // full names of constants set with `Base = ...`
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
	file.parsed = &astutil.Parsed{Src: src, Program: result.Value, Diagnostics: prism.Diagnostics(src, result.Errors)}
	if result.Value != nil {
		file.definitions = definitions(src, result.Value)
		file.assigned = assignedConstants(src, result.Value)
	}
	return file
}

// assignedConstants returns the full names of the constants set with `Base = ...` or `Base ||= ...`.
func assignedConstants(src []byte, program *parser.ProgramNode) map[string]bool {
	assigned := map[string]bool{}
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
			assigned[nestedName(nesting, n.Name)] = true
		case *parser.ConstantOrWriteNode:
			assigned[nestedName(nesting, n.Name)] = true
		case *parser.ConstantPathWriteNode:
			assigned[nestedName(nesting, prism.Slice(src, n.Target.GetLocation()))] = true
		case *parser.ConstantPathOrWriteNode:
			assigned[nestedName(nesting, prism.Slice(src, n.Target.GetLocation()))] = true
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
	if len(found.definitions) == 0 && !f.assigned[name] {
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

// resolve finds the constant that Ruby would use for ref: the first one in the enclosing statements from the inside out, then in the namespaces of ancestors, and then at the top level. For A::B only A is searched like that, and B must be inside it. The constant called self is skipped, because a class doesn't exist yet when its superclass is evaluated. The found constant must have a definition that is accepted. The constant is valid if the reason is empty.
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
	for _, namespace := range append(namespaces, "") {
		name := segments[0]
		if namespace != "" {
			name = namespace + "::" + name
		}
		if name == self {
			continue
		}
		found, reason := c.find(name, ref)
		if reason != "" {
			return constant{}, reason
		}
		if found == nil {
			continue
		}
		for _, segment := range segments[1:] {
			if found.isAssigned() {
				break
			}
			name += "::" + segment
			if name == self {
				return constant{}, ReasonNotFound
			}
			if found, reason = c.find(name, ref); reason != "" {
				return constant{}, reason
			}
			if found == nil {
				return constant{}, ReasonNotFound
			}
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

// find looks for the constant with exactly this full name: in the file of the reference, then in the file that its name implies, and then in the files of its namespaces. It returns nil if there is none. A reason means that the search must not go on with other names, because the constant belongs in a file that doesn't define it or can't be read.
func (c *constants) find(name string, ref reference) (*constant, Reason) {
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
