package locales

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const maxLeafLength = 120

// Load deep-merges all YAML files in the locales directory into a single map.
// Returns an error if any file cannot be read or parsed.
func Load(localesDir string) (map[string]interface{}, error) {
	info, err := os.Stat(localesDir)
	if err != nil {
		return nil, fmt.Errorf("locales path %s: %w", localesDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("locales path %s: not a directory", localesDir)
	}

	var allFiles []string
	if err := filepath.WalkDir(localesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(path, ".yml") || strings.HasSuffix(path, ".yaml")) {
			allFiles = append(allFiles, path)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("walking locales dir: %w", err)
	}
	sort.Strings(allFiles)

	parsed, err := loadAll(localesDir, allFiles)
	if err != nil {
		return nil, err
	}

	merged := make(map[string]interface{})
	for _, p := range parsed {
		merged = deepMerge(merged, p)
	}
	return merged, nil
}

// loadAll reads and unmarshals every file in allFiles concurrently, bounded
// by a worker semaphore, and returns results in the same order as allFiles.
// Merge order is semantically significant (later files override earlier
// ones), so callers must combine results serially in that order; only the
// read+parse phase, which is independent per file, is parallelized here.
func loadAll(localesDir string, allFiles []string) ([]map[string]interface{}, error) {
	workers := min(runtime.NumCPU(), len(allFiles))
	sem := make(chan struct{}, workers)

	parsed := make([]map[string]interface{}, len(allFiles))
	errs := make([]error, len(allFiles))

	var wg sync.WaitGroup
	for i, path := range allFiles {
		rel, relErr := filepath.Rel(localesDir, path)
		if relErr != nil {
			rel = filepath.Base(path)
		}
		rel = filepath.ToSlash(rel)

		sem <- struct{}{}
		wg.Add(1)
		go func(i int, path, rel string) {
			defer wg.Done()
			defer func() { <-sem }()

			data, err := os.ReadFile(path)
			if err != nil {
				errs[i] = fmt.Errorf("reading %s: %w", rel, err)
				return
			}
			var raw interface{}
			if err := yaml.Unmarshal(data, &raw); err != nil {
				errs[i] = fmt.Errorf("parsing %s: %w", rel, err)
				return
			}
			normalized := normalizeValue(raw)
			switch v := normalized.(type) {
			case nil:
				// Empty file, comments-only, bare "---", or explicit null:
				// leave parsed[i] nil, same as an all-zero-value entry today.
			case map[string]interface{}:
				parsed[i] = v
			default:
				errs[i] = fmt.Errorf("parsing %s: expected a mapping at the top level, got %T", rel, v)
			}
		}(i, path, rel)
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

// ListScopes prints nested scopes from the merged locale map (e.g., en.views.users, en.time.formats).
func ListScopes(merged map[string]interface{}) []string {
	var scopes []string
	collectScopes(merged, "", 1, &scopes)
	return scopes
}

// Navigate walks the merged map along the dot-separated scope path.
func Navigate(merged map[string]interface{}, scope string) (interface{}, error) {
	keys := strings.Split(scope, ".")
	node, depth, isMap := lookup(merged, keys)
	switch {
	case depth == len(keys):
		return node, nil
	case !isMap:
		return nil, fmt.Errorf("scope '%s' not found (key '%s' is not a map)", scope, keys[depth])
	case depth == 0:
		return nil, missingLocaleError(merged, scope, keys[0])
	default:
		return nil, fmt.Errorf("scope '%s' not found (missing key '%s')", scope, keys[depth])
	}
}

// lookup follows keys through nested maps and returns the last node reached with the number of keys resolved, which is len(keys) on success. On failure, isMap reports whether that node is a map without the next key, rather than a value that can't hold keys.
func lookup(merged map[string]interface{}, keys []string) (node interface{}, depth int, isMap bool) {
	node = merged
	for i, key := range keys {
		m, ok := node.(map[string]interface{})
		if !ok {
			return node, i, false
		}
		v, ok := m[key]
		if !ok {
			return node, i, true
		}
		node = v
	}
	return node, len(keys), true
}

// missingLocaleError explains a scope whose first segment is not a top-level
// locale key, which usually means the locale prefix was left off
// ("views.users" instead of "en.views.users"). It suggests the prefixed
// scopes that actually resolve, or lists the available locales.
func missingLocaleError(merged map[string]interface{}, scope, key string) error {
	locs := sortedKeys(merged)
	var matches []string
	for _, loc := range locs {
		// Not Navigate, which would call back here for a locale name with a dot, such as "en.us".
		prefixed := loc + "." + scope
		keys := strings.Split(prefixed, ".")
		if _, depth, _ := lookup(merged, keys); depth == len(keys) {
			matches = append(matches, "'"+prefixed+"'")
		}
	}
	if len(matches) > 0 {
		return fmt.Errorf("scope '%s' not found ('%s' is not a locale; scopes start with one); did you mean %s?", scope, key, strings.Join(matches, " or "))
	}
	return fmt.Errorf("scope '%s' not found ('%s' is not a locale; available: %s)", scope, key, strings.Join(locs, ", "))
}

// PrintTree writes the value tree to a strings.Builder with 2-space indentation.
func PrintTree(sb *strings.Builder, value interface{}, indent int) {
	printNode(sb, "", value, indent)
}

func printNode(sb *strings.Builder, key string, value interface{}, indent int) {
	prefix := strings.Repeat("  ", indent)
	switch v := value.(type) {
	case map[string]interface{}:
		if key != "" {
			sb.WriteString(prefix + key + ":\n")
			indent++
		}
		for _, childKey := range sortedKeys(v) {
			printNode(sb, childKey, v[childKey], indent)
		}
	case []interface{}:
		if key != "" {
			sb.WriteString(prefix + key + ":\n")
		}
		listIndent := indent
		if key != "" {
			listIndent++
		}
		listPrefix := strings.Repeat("  ", listIndent)
		for _, item := range v {
			switch child := item.(type) {
			case map[string]interface{}:
				sb.WriteString(listPrefix + "-\n")
				printNode(sb, "", child, listIndent+1)
			case []interface{}:
				sb.WriteString(listPrefix + "-\n")
				printNode(sb, "", child, listIndent+1)
			default:
				sb.WriteString(listPrefix + "- " + formatLeaf(child) + "\n")
			}
		}
	default:
		leaf := formatLeaf(v)
		if key != "" {
			sb.WriteString(prefix + key + ": " + leaf + "\n")
			return
		}
		sb.WriteString(prefix + leaf + "\n")
	}
}

func formatLeaf(value interface{}) string {
	leaf := fmt.Sprintf("%v", value)
	if runes := []rune(leaf); len(runes) > maxLeafLength {
		leaf = string(runes[:maxLeafLength]) + "..."
	}
	return leaf
}

func deepMerge(base, other map[string]interface{}) map[string]interface{} {
	if base == nil {
		base = make(map[string]interface{})
	}
	result := make(map[string]interface{}, len(base))
	for k, v := range base {
		result[k] = v
	}
	for k, v := range other {
		if bv, ok := result[k]; ok {
			bMap, bIsMap := bv.(map[string]interface{})
			vMap, vIsMap := v.(map[string]interface{})
			if bIsMap && vIsMap {
				result[k] = deepMerge(bMap, vMap)
				continue
			}
		}
		result[k] = v
	}
	return result
}

func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func collectScopes(node map[string]interface{}, prefix string, depth int, scopes *[]string) {
	for _, key := range sortedKeys(node) {
		child, ok := node[key].(map[string]interface{})
		if !ok {
			continue
		}
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if depth >= 2 {
			*scopes = append(*scopes, path)
		}
		collectScopes(child, path, depth+1, scopes)
	}
}
