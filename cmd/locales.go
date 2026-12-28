package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/locales"
)

var (
	localesMissing string
	localesAgainst string
	localesCheck   bool
)

type localesListJSON struct {
	Scopes []string `json:"scopes"`
}

type localesJSON struct {
	Scope string `json:"scope"`
	Value any    `json:"value"`
}

type localesCompareJSON struct {
	Locale         string                   `json:"locale"`
	Against        string                   `json:"against"`
	Missing        []string                 `json:"missing"`
	TypeMismatches []string                 `json:"type_mismatches"`
	Placeholders   []localesPlaceholderJSON `json:"placeholders"`
}

type localesPlaceholderJSON struct {
	Path       string   `json:"path"`
	Missing    []string `json:"missing"`
	Unexpected []string `json:"unexpected"`
}

var localesCmd = &cobra.Command{
	Use:   "locales [scope]",
	Short: "Extract locale keys by scope",
	Long: `Browse and extract locale keys from config/locales/*.yml.

With no arguments, lists nested scopes (e.g., en.views.users, en.time.formats).
With a scope like en.views.users, prints all keys under that scope.

With --missing cs --against en, lists the keys that en has and cs lacks, and
translations whose placeholders differ, such as %{name}. Languages use different
plural forms, so only the form "other" is required. Add --check to exit with
status 1 when something is found, for example in CI. Only YAML files in the
project are compared, not translations that come from gems.`,
	ValidArgsFunction: completeLocalesScope,
	RunE: func(cmd *cobra.Command, args []string) error {
		compare, err := localesCompareMode(cmd, args)
		if err != nil {
			return coded(codeInvalidArgument, err)
		}

		root, cfg, err := loadConfig()
		if err != nil {
			return err
		}
		localesDir := config.ResolvePath(root, cfg.LocalesPath)

		merged, err := locales.Load(localesDir)
		if err != nil {
			return fmt.Errorf("loading locales: %w", err)
		}

		if compare {
			return runLocalesCompare(cmd, merged)
		}

		if len(args) == 0 {
			scopes := locales.ListScopes(merged)
			if jsonFlag {
				if scopes == nil {
					scopes = []string{}
				}
				return printJSON(cmd, localesListJSON{Scopes: scopes})
			}
			for _, scope := range scopes {
				fmt.Println(scope)
			}
			return nil
		}

		scope := args[0]
		node, err := locales.Navigate(merged, scope)
		if err != nil {
			return coded(codeNotFound, err)
		}
		if jsonFlag {
			return printJSON(cmd, localesJSON{
				Scope: scope,
				Value: node,
			})
		}

		fmt.Println("# " + scope)
		var sb strings.Builder
		locales.PrintTree(&sb, node, 0)
		fmt.Print(sb.String())
		return nil
	},
}

// localesCompareMode validates the comparison flags and reports whether they were given.
func localesCompareMode(cmd *cobra.Command, args []string) (bool, error) {
	missing, against := cmd.Flags().Changed("missing"), cmd.Flags().Changed("against")
	switch {
	case !missing && !against:
		if localesCheck {
			return false, fmt.Errorf("--check requires --missing and --against")
		}
		return false, nil
	case localesMissing == "" || localesAgainst == "":
		return false, fmt.Errorf("--missing and --against must both name a locale, for example --missing cs --against en")
	case localesMissing == localesAgainst:
		return false, fmt.Errorf("--missing and --against must name different locales")
	case len(args) > 0:
		return false, fmt.Errorf("a scope cannot be combined with --missing and --against")
	}
	return true, nil
}

func runLocalesCompare(cmd *cobra.Command, merged map[string]interface{}) error {
	result, err := locales.Compare(merged, localesMissing, localesAgainst)
	if err != nil {
		return coded(codeNotFound, err)
	}

	if jsonFlag {
		out := localesCompareJSON{
			Locale:         localesMissing,
			Against:        localesAgainst,
			Missing:        result.Missing,
			TypeMismatches: result.TypeMismatches,
			Placeholders:   make([]localesPlaceholderJSON, len(result.Placeholders)),
		}
		for i, diff := range result.Placeholders {
			out.Placeholders[i] = localesPlaceholderJSON(diff)
		}
		if err := printJSON(cmd, out); err != nil {
			return err
		}
	} else {
		fmt.Print(formatLocalesComparison(result, localesMissing, localesAgainst))
	}

	if localesCheck && !result.Empty() {
		return coded(codeCheckFailed, fmt.Errorf("%s has %s", localesMissing, summarizeLocalesComparison(result)))
	}
	return nil
}

func formatLocalesComparison(result locales.Comparison, locale, against string) string {
	if result.Empty() {
		return fmt.Sprintf("%s has all keys from %s.\n", locale, against)
	}

	var sections []string
	addPaths := func(title string, paths []string) {
		if len(paths) > 0 {
			sections = append(sections, fmt.Sprintf("%s in %s (%d):\n  %s\n", title, locale, len(paths), strings.Join(paths, "\n  ")))
		}
	}
	addPaths("Missing", result.Missing)
	addPaths("Different structure", result.TypeMismatches)

	if len(result.Placeholders) > 0 {
		var sb strings.Builder
		_, _ = fmt.Fprintf(&sb, "Different placeholders in %s (%d):\n", locale, len(result.Placeholders))
		for _, diff := range result.Placeholders {
			_, _ = fmt.Fprintf(&sb, "  %s\n", diff.Path)
			if len(diff.Missing) > 0 {
				_, _ = fmt.Fprintf(&sb, "    missing: %s\n", strings.Join(diff.Missing, ", "))
			}
			if len(diff.Unexpected) > 0 {
				_, _ = fmt.Fprintf(&sb, "    unexpected: %s\n", strings.Join(diff.Unexpected, ", "))
			}
		}
		sections = append(sections, sb.String())
	}
	return strings.Join(sections, "\n")
}

// summarizeLocalesComparison describes the problems in one phrase, such as "2 missing keys and 1 placeholder difference".
func summarizeLocalesComparison(result locales.Comparison) string {
	var parts []string
	add := func(n int, singular, plural string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+singular)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, plural))
		}
	}
	add(len(result.Missing), "missing key", "missing keys")
	add(len(result.TypeMismatches), "key with a different structure", "keys with a different structure")
	add(len(result.Placeholders), "placeholder difference", "placeholder differences")
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func init() {
	registerCommand(rootCmd, localesCmd, optionalArg, commandSpec{
		flags: map[string]flagRules{
			"missing": {NonEmpty: true, Requires: []string{"against"}, DistinctFrom: "against", Args: &noArgs},
			"against": {NonEmpty: true, Requires: []string{"missing"}, Args: &noArgs},
			"check":   {Requires: []string{"missing", "against"}},
		},
		failures: []reportFailure{{Flag: "check", Reason: "translation_difference", Code: codeCheckFailed}},
	})
	localesCmd.Flags().StringVar(&localesMissing, "missing", "", "Locale to check for missing translations (requires --against)")
	localesCmd.Flags().StringVar(&localesAgainst, "against", "", "Reference locale for --missing")
	localesCmd.Flags().BoolVar(&localesCheck, "check", false, "Exit with status 1 if --missing finds a problem")
	for _, name := range []string{"missing", "against"} {
		if err := localesCmd.RegisterFlagCompletionFunc(name, completeLocaleNames); err != nil {
			panic(err)
		}
	}
}
