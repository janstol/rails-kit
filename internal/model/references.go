package model

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/astutil"
	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/reader"
	"github.com/janstol/rails-kit/internal/source"
	"github.com/janstol/rails-kit/internal/term"
)

// ErrNotClass is returned if the file of the model defines something else, such as a module.
var ErrNotClass = errors.New("associations can only point to a class")

// References are the associations in the project that point to a model.
type References struct {
	ClassName    string
	RelPath      string
	ReferencedBy []AssociationReference
	Unresolved   []AssociationReference // those that could point to the model, but the source does not tell
	Files        []File                 // every file that was read, the model first
}

// Certainty says how sure it is that an association points to the model.
type Certainty string

const (
	CertaintyDeclared   Certainty = "declared"   // the declaration names the class
	CertaintyInferred   Certainty = "inferred"   // the class follows from Rails conventions
	CertaintyAmbiguous  Certainty = "ambiguous"  // the model is one of several possible targets
	CertaintyUnresolved Certainty = "unresolved" // the target can't be read from the source
)

// TargetReason says why the target of an association is ambiguous or unresolved.
type TargetReason string

const (
	TargetPolymorphic     TargetReason = "polymorphic"
	TargetComputedName    TargetReason = "computed_name"
	TargetComputedOption  TargetReason = "computed_option"
	TargetHiddenOptions   TargetReason = "hidden_options"
	TargetClassNotFound   TargetReason = "class_not_found"
	TargetSeveralClasses  TargetReason = "several_classes"
	TargetSeveralSources  TargetReason = "several_sources"
	TargetThrough         TargetReason = "through_not_followed"
	TargetRejectedAlias   TargetReason = "rejected_alias"
	TargetDynamicConstant TargetReason = "dynamic_constant"
	TargetNotIncluded     TargetReason = "not_included"
)

var targetReasonTexts = map[TargetReason]string{
	TargetPolymorphic:     "any model can be the target",
	TargetComputedName:    "the name is computed",
	TargetComputedOption:  "an option that decides the target is computed",
	TargetHiddenOptions:   "options that are not visible here can change the target",
	TargetClassNotFound:   "no class was found for the name",
	TargetSeveralClasses:  "several classes fit the name",
	TargetSeveralSources:  "several source associations fit the name",
	TargetThrough:         "the through association or its source could not be followed",
	TargetRejectedAlias:   "the name is an alias of the class, which Rails accepts only with a leading ::",
	TargetDynamicConstant: "the constant is assigned a value that can't be followed",
	TargetNotIncluded:     "no class that includes the concern was found",
}

// AssociationReference is one association declaration that points, or can point, to the model.
type AssociationReference struct {
	Model      string       `json:"model"` // the class or concern with the declaration
	Certainty  Certainty    `json:"certainty"`
	Reason     TargetReason `json:"reason,omitempty"`
	IncludedBy []string     `json:"included_by,omitempty"` // the classes for which this holds if Model is a concern
	Association

	entry string
}

// ParseReferences finds the associations that point to the model at modelPath. It reads every file in the model and concern directories.
func ParseReferences(modelPath, railsRoot string, cfg config.Config) (*References, error) {
	c, err := newConstants(railsRoot, cfg)
	if err != nil {
		return nil, err
	}
	defer c.close()

	file := c.load(modelPath)
	if file.err != nil {
		return nil, file.err
	}
	result := &References{}
	result.RelPath, result.ClassName = astutil.SummaryPath(modelPath, railsRoot, cfg.ModelsPath)
	x := &referenceIndex{
		constants: c, railsRoot: railsRoot, pluralizer: pluralize.New(cfg.Plurals),
		classes: map[string]*modelClass{}, folded: map[string][]string{}, aliases: map[string]alias{}, foldedAliases: map[string][]string{},
		files: map[*sourceFile]*referenceFile{}, implied: map[string]bool{},
		names: map[ownedAssociation]targetNames{}, singularForms: map[string][]string{},
	}
	if err := x.scan(cfg); err != nil {
		return nil, err
	}
	if err := x.setModel(file, result); err != nil {
		return nil, err
	}
	x.collect(result)
	for _, read := range c.read {
		result.Files = append(result.Files, File{Path: read.path, ParseErrors: read.parsed.Diagnostics})
	}
	return result, nil
}

// referenceIndex holds the classes and modules in the model directories.
type referenceIndex struct {
	constants  *constants
	railsRoot  string
	pluralizer *pluralize.Pluralizer
	model      *modelClass
	classes    map[string]*modelClass // also modules, by full name
	folded     map[string][]string    // the names in classes by their lowercase form
	files      map[*sourceFile]*referenceFile
	implied    map[string]bool // names whose file in another app directory has been looked for

	aliases       map[string]alias // constants that are assigned anything but a new class
	foldedAliases map[string][]string

	names         map[ownedAssociation]targetNames // results of namesOf
	singularForms map[string][]string
}

type alias struct {
	file  *sourceFile
	value parser.Node
}

// modelClass is a class or module with everything that opens it.
type modelClass struct {
	name     string
	parts    []constant // one per file
	assigned []alias    // Class.new calls

	read      bool // whether steps is set
	steps     []step
	related   bool // whether the fields below are set
	parent    *modelClass
	concerns  []*modelClass       // the modules it includes, also through others, but without those that a parent includes too, because Rails applies them only there
	effective []*modelAssociation // its declarations and those of its concerns in the order in which Ruby runs them
}

func (m *modelClass) isModule() bool {
	return len(m.parts) > 0 && isModule(m.parts[0].definitions[0])
}

// step is one association or one included module in the body of a class or concern.
type step struct {
	association *modelAssociation
	module      *modelClass
	offset      int
}

// modelAssociation is an association declaration with what is needed to find its target.
type modelAssociation struct {
	associationDeclaration
	entry  string
	hidden bool // options that are not visible can set the target
	offset int
}

// setModel finds the class that the file is about. For an alias such as `Client = User`, that is the class it stands for, and the title and path change to that class.
func (x *referenceIndex) setModel(file *sourceFile, result *References) error {
	x.add(file)
	var main []definition
	if file.parsed.Program != nil {
		main = mainDefinitions(file.parsed.Src, file.parsed.Program, result.ClassName)
	}
	if len(main) == 0 || !strings.EqualFold(main[0].name, result.ClassName) {
		for _, name := range slices.Sorted(maps.Keys(file.assigned)) {
			if !strings.EqualFold(name, result.ClassName) {
				continue
			}
			if x.classes[name] != nil {
				x.model = x.classes[name]
				return nil
			}
			target := x.follow(name)
			if target == "" {
				return fmt.Errorf("%s is assigned a value that is not a class in the project: %w", name, ErrNotClass)
			}
			x.model = x.classes[target]
			result.ClassName, result.RelPath = target, source.RelPath(x.railsRoot, x.fileOf(x.model).path)
			return nil
		}
	}
	if len(main) == 0 {
		x.model = x.class(result.ClassName) // a syntax error can hide the class statement
		return nil
	}
	if isModule(main[0]) {
		return fmt.Errorf("%s is a module: %w", main[0].name, ErrNotClass)
	}
	x.model = x.class(main[0].name)
	return nil
}

// fileOf returns the file from which Rails loads a class, or the first one that opens it.
func (x *referenceIndex) fileOf(class *modelClass) *sourceFile {
	var files []*sourceFile
	for _, part := range class.parts {
		files = append(files, part.file)
	}
	for _, assigned := range class.assigned {
		files = append(files, assigned.file)
	}
	for _, file := range files {
		if x.constants.autoloads(file, class.name) {
			return file
		}
	}
	return files[0]
}

// scan adds all model and concern files.
func (x *referenceIndex) scan(cfg config.Config) error {
	for _, dir := range []string{cfg.ModelsPath, cfg.ModelConcernsPath} {
		names, err := ListNames(x.railsRoot, dir)
		if err != nil {
			return err
		}
		for _, name := range names {
			file := x.constants.load(filepath.Join(config.ResolvePath(x.railsRoot, dir), filepath.FromSlash(name)+".rb"))
			if file.err != nil {
				return file.err
			}
			x.add(file)
		}
	}
	return nil
}

// class returns the class or module called name, which is added if it is new.
func (x *referenceIndex) class(name string) *modelClass {
	m := x.classes[name]
	if m == nil {
		m = &modelClass{name: name}
		x.classes[name] = m
		key := strings.ToLower(name)
		x.folded[key] = append(x.folded[key], name)
	}
	return m
}

func (x *referenceIndex) add(file *sourceFile) {
	if x.files[file] != nil {
		return
	}
	x.files[file] = newReferenceFile(file, source.RelPath(x.railsRoot, file.path))
	added := map[string]bool{}
	for _, d := range file.definitions {
		if !added[d.name] {
			added[d.name] = true
			m := x.class(d.name)
			m.parts = append(m.parts, *file.constant(d.name))
		}
	}
	for name, values := range file.assigned {
		for _, value := range values {
			if class := newClass(file.parsed.Src, value); class != nil {
				m := x.class(name)
				m.assigned = append(m.assigned, alias{file, class})
			} else {
				x.aliases[name] = alias{file, value}
				key := strings.ToLower(name)
				x.foldedAliases[key] = append(x.foldedAliases[key], name)
			}
		}
	}
}

// collect fills in the result from all declarations.
func (x *referenceIndex) collect(result *References) {
	names := make([]string, 0, len(x.classes))
	for name := range x.classes {
		names = append(names, name)
	}
	slices.Sort(names)

	includers := map[*modelClass][]*modelClass{}
	for _, name := range names {
		m := x.classes[name]
		if m.isModule() {
			if _, ok := includers[m]; !ok {
				includers[m] = nil // a concern that nothing includes is reported too
			}
			continue
		}
		for _, d := range x.declarationsOf(m) {
			if found, ok := x.reference(m, d); ok {
				result.addReference(found, m, d, nil)
			}
		}
		for _, concern := range x.concernsOf(m) {
			includers[concern] = append(includers[concern], m)
		}
	}
	for concern, classes := range includers {
		for _, d := range x.declarationsOf(concern) {
			if len(classes) == 0 {
				// Without a class, only the top level is known to be searched.
				if _, ok := x.reference(&modelClass{related: true}, d); ok {
					result.addReference(target{certainty: CertaintyUnresolved, reason: TargetNotIncluded}, concern, d, nil)
				}
				continue
			}
			includedBy := map[target][]string{}
			var found []target
			for _, class := range classes {
				if t, ok := x.reference(class, d); ok {
					if includedBy[t] == nil {
						found = append(found, t)
					}
					includedBy[t] = append(includedBy[t], class.name)
				}
			}
			for _, t := range found {
				result.addReference(t, concern, d, includedBy[t])
			}
		}
	}
	for _, list := range [][]AssociationReference{result.ReferencedBy, result.Unresolved} {
		slices.SortStableFunc(list, func(a, b AssociationReference) int {
			return cmp.Or(
				strings.Compare(a.Location.Path, b.Location.Path), cmp.Compare(a.Location.StartLine, b.Location.StartLine),
				strings.Compare(a.Model, b.Model), strings.Compare(string(a.Certainty), string(b.Certainty)),
			)
		})
	}
}

// target is what is known about an association in relation to the model.
type target struct {
	certainty Certainty
	reason    TargetReason
}

func (t target) certain() bool {
	return t.certainty == CertaintyDeclared || t.certainty == CertaintyInferred
}

func (r *References) addReference(t target, declaredBy *modelClass, d *modelAssociation, includedBy []string) {
	reference := AssociationReference{Model: declaredBy.name, Certainty: t.certainty, Reason: t.reason, IncludedBy: includedBy, Association: d.Association, entry: d.entry}
	if t.certainty == CertaintyUnresolved {
		r.Unresolved = append(r.Unresolved, reference)
	} else {
		r.ReferencedBy = append(r.ReferencedBy, reference)
	}
}

// reference reports whether d, declared on owner, points to the model or could do so.
func (x *referenceIndex) reference(owner *modelClass, d *modelAssociation) (target, bool) {
	t := x.targetOf(owner, d)
	if t.reason == TargetPolymorphic && x.hasInverse(owner, d.Name) {
		if d.hidden {
			return target{CertaintyAmbiguous, TargetHiddenOptions}, true
		}
		return target{certainty: CertaintyInferred}, true
	}
	switch {
	case t.certainty == CertaintyUnresolved:
	case slices.Contains(t.classes, x.model.name):
		if len(t.classes) > 1 && t.reason == "" {
			t.certainty, t.reason = CertaintyAmbiguous, TargetSeveralClasses
		}
	case t.reason == TargetHiddenOptions:
		t.certainty = CertaintyUnresolved
	default:
		return target{}, false
	}
	return t.target, true
}

// hasInverse reports whether the model certainly has an association `as: name` to owner, or to a class that inherits from it.
func (x *referenceIndex) hasInverse(owner *modelClass, name string) bool {
	for _, class := range x.ancestry(x.model) {
		x.relate(class)
		for _, d := range class.effective {
			if as, ok := literalName(d.raw["as"]); !ok || as != name || d.overridable("as") {
				continue
			}
			if _, effective := x.find(x.model, d.Name); effective != d {
				continue // declared again without `as` or for another class
			}
			t := x.targetOf(class, d)
			if t.certain() && len(t.classes) == 1 && slices.Contains(x.ancestry(x.classes[t.classes[0]]), owner) {
				return true
			}
		}
	}
	return false
}

// targetNames are the possible values of class_name in Rails, before the class is looked up.
type targetNames struct {
	target
	names   []string
	literal bool // the names are from the source and not from the name of the association
}

// targetClasses are the classes that an association can point to. The list is empty if a declared class is not in the project.
type targetClasses struct {
	target
	classes []string
}

func unresolvedNames(reason TargetReason) targetNames {
	return targetNames{target: target{CertaintyUnresolved, reason}}
}

// targetOf resolves d for owner, the class on which it is declared. Every result is kept, because many through associations can use the same one. An association that depends on itself can't be followed.
func (x *referenceIndex) targetOf(owner *modelClass, d *modelAssociation) targetClasses {
	n := x.namesOf(owner, d)
	result := targetClasses{target: n.target}
	if n.certainty == CertaintyUnresolved {
		return result
	}
	var failure TargetReason
	for _, name := range n.names {
		class, reason := x.lookup(owner, name, n.literal)
		if class != "" && !slices.Contains(result.classes, class) {
			result.classes = append(result.classes, class)
		}
		failure = cmp.Or(failure, reason)
	}
	if len(result.classes) > 0 {
		return result
	}
	if failure == "" && !n.literal {
		failure = TargetClassNotFound
	}
	if failure != "" {
		result.target = target{CertaintyUnresolved, cmp.Or(n.reason, failure)}
	}
	return result
}

// ownedAssociation is a declaration on one class. A concern's declarations have one for each class that includes it.
type ownedAssociation struct {
	owner       *modelClass
	association *modelAssociation
}

// namesOf returns the class names for d. As in Rails, a through association takes the name from its source, but the class is then looked up from owner.
func (x *referenceIndex) namesOf(owner *modelClass, d *modelAssociation) targetNames {
	key := ownedAssociation{owner, d}
	if n, ok := x.names[key]; ok {
		return n
	}
	x.names[key] = unresolvedNames(TargetThrough) // the result if d depends on itself
	n := x.readNames(owner, d)
	x.names[key] = n
	return n
}

func (x *referenceIndex) readNames(owner *modelClass, d *modelAssociation) targetNames {
	computed := func(option string) bool { return slices.Contains(d.DynamicOptions, option) }
	text := func(option string) string { value, _ := d.Options[option].(string); return value }

	through := text("through")
	for _, option := range []string{"class_name", "source_type"} {
		if name := text(option); name != "" {
			n := targetNames{target: target{certainty: CertaintyDeclared}, names: []string{name}, literal: true}
			// A hidden class_name takes precedence over any source_type.
			if option == "class_name" && d.overridable(option) || option == "source_type" && d.hidden {
				n.target = target{CertaintyAmbiguous, TargetHiddenOptions}
			}
			return n
		}
		if computed(option) {
			return unresolvedNames(TargetComputedOption)
		}
	}
	if d.Name == "" {
		return unresolvedNames(TargetComputedName)
	}
	if computed("through") || computed("polymorphic") || computed("source") {
		return unresolvedNames(TargetComputedOption)
	}

	var n targetNames
	switch {
	case through != "":
		n = x.sourceNames(owner, d, through, text("source"))
	case d.Options["polymorphic"] == true:
		n = unresolvedNames(TargetPolymorphic)
	default:
		n = targetNames{target: target{certainty: CertaintyInferred}}
		forms := []string{d.Name}
		if d.Kind == "has_many" || d.Kind == "has_and_belongs_to_many" {
			forms = x.singulars(d.Name)
		}
		for _, form := range forms {
			n.names = append(n.names, camelize(form))
		}
	}
	if d.hidden && n.certainty != CertaintyUnresolved {
		n.target = target{CertaintyAmbiguous, TargetHiddenOptions}
	}
	return n
}

func (x *referenceIndex) singulars(name string) []string {
	forms, ok := x.singularForms[name]
	if !ok {
		forms = x.pluralizer.SingularCandidates(name)
		x.singularForms[name] = forms
	}
	return forms
}

// sourceNames follows a through association to its source.
func (x *referenceIndex) sourceNames(owner *modelClass, d *modelAssociation, through, sourceName string) targetNames {
	failed := unresolvedNames(TargetThrough)
	throughOwner, throughAssociation := x.find(owner, through)
	if throughAssociation == nil {
		return failed
	}
	middle := x.targetOf(throughOwner, throughAssociation)
	if len(middle.classes) != 1 || !middle.certain() {
		return failed
	}
	candidates := []string{sourceName}
	if sourceName == "" {
		candidates = x.singulars(d.Name)
		if !slices.Contains(candidates, d.Name) {
			candidates = append(slices.Clone(candidates), d.Name)
		}
	}
	var sources []targetNames
	for _, candidate := range candidates {
		if sourceOwner, association := x.find(x.classes[middle.classes[0]], candidate); association != nil {
			sources = append(sources, x.namesOf(sourceOwner, association))
		}
	}
	switch len(sources) {
	case 0:
		return failed
	case 1:
		n := sources[0]
		switch n.certainty {
		case CertaintyUnresolved:
			return failed
		case CertaintyDeclared:
			n.certainty = CertaintyInferred
		}
		return n
	}
	several := targetNames{target: target{CertaintyAmbiguous, TargetSeveralSources}, literal: true}
	for _, n := range sources {
		several.names = append(several.names, n.names...)
		several.literal = several.literal && n.literal
	}
	return several
}

// find returns the association called name on class and the class on which Rails defines it, which can be a parent. Of several declarations, the last one counts.
func (x *referenceIndex) find(class *modelClass, name string) (*modelClass, *modelAssociation) {
	for _, m := range x.ancestry(class) {
		for _, d := range slices.Backward(m.effective) {
			if d.Name == name {
				return m, d
			}
		}
	}
	return nil, nil
}

// lookup returns the class that Rails finds for a class name used by an association on owner. The class is empty if there is none, and the reason is set if a constant with that name exists but can't be used. Only a literal name has to match in case, because the name of an association doesn't show acronyms.
func (x *referenceIndex) lookup(owner *modelClass, name string, literal bool) (string, TargetReason) {
	if absolute, ok := strings.CutPrefix(name, "::"); ok {
		return x.absolute(absolute, literal)
	}
	last := lastSegment(owner.name)
	if last == name || !literal && strings.EqualFold(last, name) {
		// Rails tries the top level first here, so that User is found from Admin::User.
		if class, _ := x.absolute(name, literal); class != "" && !x.class(class).isModule() {
			return class, ""
		}
	}
	var aliased string
	for namespace := owner.name; ; namespace = namespaceOf(namespace) {
		candidate := name
		if namespace != "" {
			candidate = namespace + "::" + name
		}
		if class := x.exists(candidate, literal); class != "" {
			return class, ""
		}
		if aliased == "" {
			aliased = x.aliasNamed(candidate, literal)
		}
		if namespace == "" {
			break
		}
	}
	if aliased == "" {
		return "", ""
	}
	class := x.follow(aliased)
	switch class {
	case "":
		return "", TargetDynamicConstant
	case x.model.name:
		return "", TargetRejectedAlias
	}
	return class, "" // Rails rejects this too, but it can't be the model
}

// absolute looks up a full name, for which Rails also accepts an alias.
func (x *referenceIndex) absolute(name string, literal bool) (string, TargetReason) {
	if class := x.exists(name, literal); class != "" {
		return class, ""
	}
	if aliased := x.aliasNamed(name, literal); aliased != "" {
		if class := x.follow(aliased); class != "" {
			return class, ""
		}
		return "", TargetDynamicConstant
	}
	return "", ""
}

// exists returns the full name of a class or module if it is in the model directories or in the file in another app directory from which Rails would load it.
func (x *referenceIndex) exists(name string, literal bool) string {
	if x.classes[name] != nil {
		return name
	}
	if names := x.folded[strings.ToLower(name)]; !literal && len(names) > 0 {
		return slices.Min(names)
	}
	if !x.implied[name] {
		x.implied[name] = true
		if path := x.constants.impliedPath(name); path != "" {
			if file := x.constants.load(path); file.err == nil && x.files[file] == nil {
				x.add(file)
				return x.exists(name, literal)
			}
		}
	}
	return ""
}

func (x *referenceIndex) aliasNamed(name string, literal bool) string {
	if _, ok := x.aliases[name]; ok {
		return name
	}
	if names := x.foldedAliases[strings.ToLower(name)]; !literal && len(names) > 0 {
		return slices.Min(names)
	}
	return ""
}

// follow returns the class that an alias such as `Client = Customer` stands for, or "" if that is not a constant in the project.
func (x *referenceIndex) follow(name string) string {
	for visited := map[string]bool{}; !visited[name]; {
		visited[name] = true
		a, ok := x.aliases[name]
		if !ok {
			return ""
		}
		found, reason := x.constants.resolve(reference{node: a.value, file: a.file, nesting: enclosing(name)}, name, nil, isClass)
		if reason == "" {
			return x.known(found).name
		}
		if reason != ReasonDynamic || !found.isAssigned() {
			return ""
		}
		x.add(found.file)
		if m := x.classes[found.name]; m != nil {
			return m.name
		}
		name = found.name
	}
	return ""
}

// enclosing returns the names of the namespaces that name is in, outermost first.
func enclosing(name string) []string {
	var names []string
	for namespace := namespaceOf(name); namespace != ""; namespace = namespaceOf(namespace) {
		names = append(names, namespace)
	}
	slices.Reverse(names)
	return names
}

// known returns the class for a constant that was found by its name.
func (x *referenceIndex) known(c constant) *modelClass {
	if c.file != nil {
		x.add(c.file)
	}
	return x.class(c.name)
}

// ancestry returns the class and its parents that are in the project.
func (x *referenceIndex) ancestry(class *modelClass) []*modelClass {
	var chain []*modelClass
	for ; class != nil && !slices.Contains(chain, class); class = class.parent {
		x.relate(class)
		chain = append(chain, class)
	}
	return chain
}

// concernsOf returns the concerns that Rails applies to a class.
func (x *referenceIndex) concernsOf(class *modelClass) []*modelClass {
	x.relate(class)
	return class.concerns
}

// relate looks up the parent of a class, applies its concerns and puts its declarations in order.
func (x *referenceIndex) relate(class *modelClass) {
	if class.related {
		return
	}
	class.related = true
	for _, part := range class.parts {
		if class.parent != nil || !isClass(part.definitions[0]) {
			break
		}
		if ref, parent, reason := x.constants.superclass(part); ref != nil {
			class.parent = x.parentClass(parent, reason)
		}
	}
	for _, assigned := range class.assigned {
		if args := prism.ArgNodes(assigned.value.(*parser.CallNode)); class.parent == nil && len(args) > 0 {
			parent, reason := x.constants.resolve(reference{node: args[0], file: assigned.file, nesting: enclosing(class.name)}, class.name, nil, isClass)
			class.parent = x.parentClass(parent, reason)
		}
	}

	applied := map[*modelClass]bool{class: true}
	for _, parent := range x.ancestry(class)[1:] {
		for _, concern := range parent.concerns {
			applied[concern] = true
		}
	}
	var run func(m *modelClass)
	run = func(m *modelClass) {
		for _, s := range x.stepsOf(m) {
			switch {
			case s.association != nil:
				class.effective = append(class.effective, s.association)
			case !applied[s.module]:
				applied[s.module] = true
				class.concerns = append(class.concerns, s.module)
				run(s.module)
			}
		}
	}
	run(class)
}

func (x *referenceIndex) parentClass(parent constant, reason Reason) *modelClass {
	switch {
	case reason == "" && parent.file != nil:
		return x.known(parent)
	case reason == ReasonDynamic && parent.isAssigned():
		x.add(parent.file)
		if m := x.classes[parent.name]; m != nil {
			return m
		}
		if name := x.follow(parent.name); name != "" {
			return x.class(name)
		}
	}
	return nil
}

// declarationsOf returns the associations that a class declares in its body, or a concern on the classes that include it.
func (x *referenceIndex) declarationsOf(m *modelClass) []*modelAssociation {
	var declarations []*modelAssociation
	for _, s := range x.stepsOf(m) {
		if s.association != nil {
			declarations = append(declarations, s.association)
		}
	}
	return declarations
}

// stepsOf returns what a class or concern declares and includes in the order in which it takes effect.
func (x *referenceIndex) stepsOf(m *modelClass) []step {
	if !m.isModule() {
		x.relate(m) // reads the steps itself, with the parents known
	}
	if m.read {
		return m.steps
	}
	m.read = true
	var ancestors []string
	if !m.isModule() {
		for _, parent := range x.ancestry(m)[1:] {
			ancestors = append(ancestors, parent.name)
		}
	}
	add := func(associations []*modelAssociation, refs []reference, isDependency func(reference) bool) {
		var dependencies, steps []step
		for _, ref := range slices.Backward(refs) { // `include A, B` includes B first
			module, reason := x.constants.resolve(ref, "", ancestors, isModule)
			if reason != "" || module.file == nil {
				continue
			}
			s := step{module: x.known(module), offset: ref.offset}
			if isDependency(ref) {
				dependencies = append(dependencies, s)
			} else {
				steps = append(steps, s)
			}
		}
		for _, d := range associations {
			steps = append(steps, step{association: d, offset: d.offset})
		}
		for _, list := range [][]step{dependencies, steps} {
			slices.SortStableFunc(list, func(a, b step) int { return cmp.Compare(a.offset, b.offset) })
			m.steps = append(m.steps, list...)
		}
	}
	for _, part := range m.parts {
		var associations []*modelAssociation
		direct := map[int]bool{} // include calls in the body of a concern, which run before its included block
		for _, d := range part.definitions {
			associations = append(associations, x.files[part.file].associations(declarationNodes(part, d))...)
			if isModule(d) {
				walkModuleBody(d.body, func(node parser.Node) {
					if call, ok := node.(*parser.CallNode); ok && call.Name == "include" {
						direct[call.Location.StartOffset] = true
					}
				})
			}
		}
		add(associations, includes(part), func(ref reference) bool { return direct[ref.offset] })
	}
	for _, assigned := range m.assigned {
		file := x.files[assigned.file]
		add(file.associations(file.assignedNodes(m.name, assigned)), file.includes(m.name, assigned), func(reference) bool { return false })
	}
	return m.steps
}

// referenceFile reads the association calls of one file.
type referenceFile struct {
	file   *sourceFile
	walker modelWalker
	calls  map[*parser.CallNode]bool // see associationCalls
}

func newReferenceFile(file *sourceFile, relPath string) *referenceFile {
	f := &referenceFile{file: file, walker: newModelWalker(file.parsed, &Summary{RelPath: relPath})}
	if file.parsed.Program != nil {
		f.calls = associationCalls(file.parsed.Src, file.parsed.Program)
	}
	return f
}

// assignedNodes is declarationNodes for the block of `Order = Class.new(Base) do`.
func (f *referenceFile) assignedNodes(name string, assigned alias) []parser.Node {
	block, ok := assigned.value.(*parser.CallNode).Block.(*parser.BlockNode)
	if !ok {
		return nil
	}
	return classBodyNodes(f.file.parsed.Src, name, append(enclosing(name), name), "", block.Body)
}

func (f *referenceFile) includes(name string, assigned alias) []reference {
	var refs []reference
	for _, node := range f.assignedNodes(name, assigned) {
		if call, ok := node.(*parser.CallNode); ok && call.Name == "include" && call.Receiver == nil {
			for _, arg := range prism.ArgNodes(call) {
				refs = append(refs, reference{node: arg, file: f.file, nesting: enclosing(name), offset: call.Location.StartOffset})
			}
		}
	}
	return refs
}

func (f *referenceFile) associations(nodes []parser.Node) []*modelAssociation {
	var found []*modelAssociation
	for _, node := range nodes {
		call, ok := node.(*parser.CallNode)
		if !ok {
			continue
		}
		hidden, ok := f.calls[call]
		if !ok {
			continue
		}
		d, ok := f.walker.associationDeclaration(call)
		if !ok {
			continue
		}
		args := prism.ArgNodes(call)
		name := ":" + d.Name
		if d.Name == "" {
			name = f.walker.span(args[0], args[0])
		}
		entry := f.walker.associationEntry(call.Name, name, args[1:])
		if sourceType, ok := d.Options["source_type"].(string); ok {
			entry += ", source_type: " + sourceType
		}
		found = append(found, &modelAssociation{associationDeclaration: d, entry: entry, hidden: hidden || d.UnknownOptions, offset: call.Location.StartOffset})
	}
	return found
}

// associationCalls returns the association calls that run on a class: without a receiver, on self, on the variable of a with_options block or on that of an included hook. The value is true if a with_options block around the call can set its target.
func associationCalls(src []byte, program *parser.ProgramNode) map[*parser.CallNode]bool {
	calls := map[*parser.CallNode]bool{}
	var walk func(node parser.Node, hidden bool, variables map[string]bool)
	walk = func(node parser.Node, hidden bool, variables map[string]bool) {
		with := func(name string, hidden bool) map[string]bool {
			extended := map[string]bool{name: hidden}
			for other, value := range variables {
				if other != name {
					extended[other] = value
				}
			}
			return extended
		}
		switch n := node.(type) {
		case nil, *parser.LambdaNode:
			return
		case *parser.ClassNode, *parser.ModuleNode:
			hidden, variables = false, nil
		case *parser.DefNode:
			hidden, variables = false, nil
			if base := hookBase(n); base != "" {
				variables = with(base, false)
			}
		case *parser.CallNode:
			onClass, inherited := true, hidden
			switch receiver := n.Receiver.(type) {
			case nil, *parser.SelfNode:
			case *parser.LocalVariableReadNode:
				inherited, onClass = variables[receiver.Name]
			default:
				onClass = false
			}
			if onClass && associationNames[n.Name] {
				calls[n] = inherited
			}
			block, hasBlock := n.Block.(*parser.BlockNode)
			if !hasBlock {
				break
			}
			blockHidden, blockVariables := hidden, variables
			if base, ok := includedBlockBase(n); ok && base != "" {
				blockVariables = with(base, false)
			}
			if onClass && n.Name == "with_options" {
				inherited = inherited || setsTarget(src, prism.ArgNodes(n))
				if parameter := blockParameter(n); parameter != "" {
					blockVariables = with(parameter, inherited)
				} else {
					blockHidden = inherited
				}
			}
			for _, child := range n.CompactChildNodes() {
				if child == parser.Node(block) {
					walk(child, blockHidden, blockVariables)
				} else {
					walk(child, hidden, variables)
				}
			}
			return
		}
		for _, child := range node.CompactChildNodes() {
			walk(child, hidden, variables)
		}
	}
	walk(program, false, nil)
	return calls
}

// setsTarget reports whether the options passed to with_options can change the class that an association points to.
func setsTarget(src []byte, args []parser.Node) bool {
	options, unknown := associationOptions(src, args)
	for _, option := range []string{"class_name", "through", "source", "source_type", "polymorphic"} {
		if _, ok := options[option]; ok {
			return true
		}
	}
	return unknown
}

// camelize returns the class name for an association name, such as OrderItem for order_item.
func camelize(name string) string {
	var sb strings.Builder
	for i, segment := range strings.Split(name, "/") {
		if i > 0 {
			sb.WriteString("::")
		}
		for part := range strings.SplitSeq(segment, "_") {
			if part != "" {
				sb.WriteString(strings.ToUpper(part[:1]) + part[1:])
			}
		}
	}
	return sb.String()
}

// FormatReferences renders the references as text.
func FormatReferences(r *References, st term.Styler) string {
	var sb strings.Builder
	sb.WriteString(kind.Format(reader.Header{Title: r.ClassName, RelPath: r.RelPath}, nil, st))
	sb.WriteString(st.Bold("Referenced by:") + "\n")
	if len(r.ReferencedBy) == 0 {
		sb.WriteString("  none found\n")
	}
	for _, reference := range r.ReferencedBy {
		sb.WriteString(reference.format(st))
		if reference.Certainty != CertaintyDeclared {
			sb.WriteString(", " + string(reference.Certainty))
		}
		if reference.Reason != "" {
			sb.WriteString(": " + targetReasonTexts[reference.Reason])
		}
		sb.WriteString("\n")
	}
	if len(r.Unresolved) > 0 {
		sb.WriteString("\n" + st.Bold("Not resolved:") + "\n")
	}
	for _, reference := range r.Unresolved {
		sb.WriteString(reference.format(st) + ": " + targetReasonTexts[reference.Reason] + "\n")
	}
	sb.WriteString("\n")
	return sb.String()
}

func (r AssociationReference) format(st term.Styler) string {
	name := r.Model
	if len(r.IncludedBy) > 0 {
		name += ", included by " + strings.Join(r.IncludedBy, ", ")
	}
	return fmt.Sprintf("  %s: %s%s %s", name, st.Cyan(r.Kind), strings.TrimPrefix(r.entry, r.Kind), st.Dim(fmt.Sprintf("(%s:%d)", r.Location.Path, r.Location.StartLine)))
}
