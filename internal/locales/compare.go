package locales

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Comparison lists what a locale lacks compared to a reference locale. Paths leave out the locale, and all lists are sorted and never nil.
type Comparison struct {
	Missing        []string
	TypeMismatches []string
	Placeholders   []PlaceholderDiff
}

// PlaceholderDiff describes a translation whose interpolation names differ from the reference.
type PlaceholderDiff struct {
	Path       string
	Missing    []string
	Unexpected []string
}

// Empty reports whether the comparison found no problems.
func (c Comparison) Empty() bool {
	return len(c.Missing) == 0 && len(c.TypeMismatches) == 0 && len(c.Placeholders) == 0
}

// rePlaceholder is the default pattern of the i18n gem. "%%" comes first so that it uses up an escaped percent sign: "%%{name}" is text.
var rePlaceholder = regexp.MustCompile(`%%|%\{([\w|]+)\}|%<(\w+)>([^\d]*?\d*\.?\d*[bBdiouxXeEfgGcps])`)

// reLink matches a YAML symbol such as ":other.key", which I18n follows to another key. The YAML decoder returns it as a plain string.
var reLink = regexp.MustCompile(`^:[^\s:%]+$`)

var pluralForms = map[string]bool{"zero": true, "one": true, "two": true, "few": true, "many": true, "other": true}

// Compare checks locale against the reference locale in the merged map from Load. Keys that exist only in locale are not reported. It returns an error if either name is not a locale.
func Compare(merged map[string]interface{}, locale, reference string) (Comparison, error) {
	c := Comparison{Missing: []string{}, TypeMismatches: []string{}, Placeholders: []PlaceholderDiff{}}
	target, err := localeTree(merged, locale)
	if err != nil {
		return c, err
	}
	ref, err := localeTree(merged, reference)
	if err != nil {
		return c, err
	}

	c.compareMaps(ref, target, "")
	sort.Strings(c.Missing)
	sort.Strings(c.TypeMismatches)
	sort.Slice(c.Placeholders, func(i, j int) bool { return c.Placeholders[i].Path < c.Placeholders[j].Path })
	return c, nil
}

// localeTree looks the locale up directly and not with Navigate, which can't reach names with a dot. A locale without content is an empty map.
func localeTree(merged map[string]interface{}, locale string) (map[string]interface{}, error) {
	node, ok := merged[locale]
	if !ok {
		available := strings.Join(sortedKeys(merged), ", ")
		if available == "" {
			available = "none"
		}
		return nil, fmt.Errorf("locale '%s' not found (available: %s)", locale, available)
	}
	switch tree := node.(type) {
	case nil:
		return map[string]interface{}{}, nil
	case map[string]interface{}:
		return tree, nil
	default:
		return nil, fmt.Errorf("locale '%s' not found (the top-level key '%s' has a value instead of translations)", locale, locale)
	}
}

func (c *Comparison) compareMaps(ref, target map[string]interface{}, prefix string) {
	for key, refValue := range ref {
		c.compareNode(refValue, target[key], prefix+key)
	}
}

func (c *Comparison) compareNode(ref, target interface{}, path string) {
	if ref == nil {
		return
	}
	refMap, refIsMap := ref.(map[string]interface{})
	targetMap, targetIsMap := target.(map[string]interface{})

	switch {
	case refIsMap && isPluralGroup(refMap):
		if target != nil && !targetIsMap {
			c.TypeMismatches = append(c.TypeMismatches, path)
			return
		}
		c.comparePlurals(refMap, targetMap, path)
	case refIsMap:
		if target != nil && !targetIsMap {
			if hasLeaf(refMap) {
				c.TypeMismatches = append(c.TypeMismatches, path)
			}
			return
		}
		c.compareMaps(refMap, targetMap, path+".")
	case target == nil:
		c.Missing = append(c.Missing, path)
	case targetIsMap || isList(ref) != isList(target):
		c.TypeMismatches = append(c.TypeMismatches, path)
	case !isLink(ref) && !isLink(target):
		refNames, targetNames := placeholders(ref), placeholders(target)
		c.addPlaceholders(path, subtract(refNames, targetNames), subtract(targetNames, refNames))
	}
}

// comparePlurals compares two plural groups. Languages use different forms, so only "other" is required. The name "count" is ignored because I18n always receives it for plurals and a form such as "One item" may leave it out.
func (c *Comparison) comparePlurals(ref, target map[string]interface{}, path string) {
	if target["other"] == nil {
		c.Missing = append(c.Missing, path+".other")
	}

	anyForm := map[string]bool{"count": true}
	var everyForm map[string]bool
	hasLink := false
	for _, value := range ref {
		if isLink(value) {
			hasLink = true
			break
		}
		names := placeholders(value)
		for name := range names {
			anyForm[name] = true
		}
		if everyForm == nil {
			everyForm = names
			continue
		}
		for name := range everyForm {
			if !names[name] {
				delete(everyForm, name)
			}
		}
	}
	delete(everyForm, "count")

	for form, value := range target {
		if !pluralForms[form] || value == nil {
			continue
		}
		formPath := path + "." + form
		if _, isMap := value.(map[string]interface{}); isMap || isList(value) {
			c.TypeMismatches = append(c.TypeMismatches, formPath)
			continue
		}
		if hasLink || isLink(value) {
			continue
		}
		names := placeholders(value)
		c.addPlaceholders(formPath, subtract(everyForm, names), subtract(names, anyForm))
	}
}

func (c *Comparison) addPlaceholders(path string, missing, unexpected []string) {
	if len(missing) == 0 && len(unexpected) == 0 {
		return
	}
	c.Placeholders = append(c.Placeholders, PlaceholderDiff{Path: path, Missing: missing, Unexpected: unexpected})
}

// isPluralGroup reports whether m holds the plural forms of one translation: "other", optionally further forms, nothing else, and only text.
func isPluralGroup(m map[string]interface{}) bool {
	if _, ok := m["other"]; !ok {
		return false
	}
	for key, value := range m {
		if _, isText := value.(string); !isText || !pluralForms[key] {
			return false
		}
	}
	return true
}

// hasLeaf reports whether m contains any translated value.
func hasLeaf(m map[string]interface{}) bool {
	for _, value := range m {
		if child, isMap := value.(map[string]interface{}); isMap {
			if hasLeaf(child) {
				return true
			}
		} else if value != nil {
			return true
		}
	}
	return false
}

func isList(value interface{}) bool {
	_, ok := value.([]interface{})
	return ok
}

func isLink(value interface{}) bool {
	s, ok := value.(string)
	return ok && reLink.MatchString(s)
}

// placeholders returns the interpolation names in a text, or in all items of a list.
func placeholders(value interface{}) map[string]bool {
	names := make(map[string]bool)
	collectPlaceholders(value, names)
	return names
}

func collectPlaceholders(value interface{}, names map[string]bool) {
	switch v := value.(type) {
	case string:
		for _, m := range rePlaceholder.FindAllStringSubmatch(v, -1) {
			if name := m[1] + m[2]; name != "" {
				names[name] = true
			}
		}
	case []interface{}:
		for _, item := range v {
			collectPlaceholders(item, names)
		}
	}
}

// subtract returns the sorted names of a that are not in b, never nil.
func subtract(a, b map[string]bool) []string {
	names := []string{}
	for name := range a {
		if !b[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}
