package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/gem"
	"github.com/janstol/rails-kit/internal/suggest"
)

type gemListEntry struct {
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Variants []string `json:"variants,omitempty"`
}

type gemListJSON struct {
	Gems []gemListEntry `json:"gems"`
}

var gemWhy bool

var gemCmd = &cobra.Command{
	Use:   "gem [name]",
	Short: "Inspect gems from Gemfile.lock",
	Long: `Parse Gemfile.lock and display gem information.

With no arguments, lists all gem names with their versions.
With a gem name, shows detailed information including source,
source URL, git metadata, and dependencies.

--why explains why a gem is in the lockfile. Each path starts at a direct
dependency from the Gemfile and ends at the gem, with the version constraint
set by the previous gem in the path. It shows a shortest path for each direct
dependency that leads to the gem and for each gem that requires it, and says
when more paths exist.`,
	ValidArgsFunction: completeGemNames,
	RunE: func(cmd *cobra.Command, args []string) error {
		if gemWhy && len(args) == 0 {
			return coded(codeInvalidArgument, fmt.Errorf("--why needs a gem name"))
		}
		root, cfg, err := loadConfig()
		if err != nil {
			return err
		}
		lockPath := config.ResolvePath(root, cfg.GemfileLockPath)

		lockfile, err := gem.Parse(lockPath)
		if err != nil {
			return coded(codeParseError, fmt.Errorf("parsing Gemfile.lock: %w", err))
		}

		if len(args) == 0 {
			gems := lockfile.List()
			if jsonFlag {
				entries := make([]gemListEntry, len(gems))
				for i, g := range gems {
					entries[i] = gemListEntry{Name: g.Name, Version: g.Version, Variants: g.VariantVersions()}
				}
				return printJSON(cmd, gemListJSON{Gems: entries})
			}
			for _, g := range gems {
				fmt.Printf("%s (%s)\n", g.Name, formatGemVersions(g.Version, g.VariantVersions()))
			}
			return nil
		}

		name := args[0]
		if gemWhy {
			return printGemWhy(cmd, lockfile, name)
		}
		g := lockfile.Find(name)
		if g == nil {
			var names []string
			for _, g := range lockfile.List() {
				names = append(names, g.Name)
			}
			return gemNotFound(name, names)
		}
		if jsonFlag {
			return printJSON(cmd, g)
		}
		if len(g.Variants) == 0 {
			printGemVariant(g.Name, g.Variant)
		} else {
			for _, v := range g.Variants {
				printGemVariant(g.Name, v)
			}
		}
		return nil
	},
}

func formatGemVersions(version string, variants []string) string {
	if len(variants) == 0 {
		return version
	}
	return strings.Join(variants, ", ")
}

func printGemVariant(name string, g gem.Variant) {
	fmt.Printf("%s (%s)\n", name, g.Version)
	fmt.Printf("  source: %s\n", g.Source)
	fmt.Printf("  url: %s\n", g.SourceURL)
	if g.Revision != "" {
		fmt.Printf("  revision: %s\n", g.Revision)
	}
	if g.Branch != "" {
		fmt.Printf("  branch: %s\n", g.Branch)
	}
	if g.Tag != "" {
		fmt.Printf("  tag: %s\n", g.Tag)
	}
	if g.Ref != "" {
		fmt.Printf("  ref: %s\n", g.Ref)
	}
	if len(g.Dependencies) > 0 {
		fmt.Println("  dependencies:")
		for _, d := range g.Dependencies {
			fmt.Printf("    %s\n", formatGemDependency(d))
		}
	}
}

func printGemWhy(cmd *cobra.Command, lockfile *gem.Lockfile, name string) error {
	why := lockfile.Why(name)
	if why == nil {
		return gemNotFound(name, lockfile.KnownNames())
	}
	if jsonFlag {
		return printJSON(cmd, why)
	}

	if why.Version != "" {
		fmt.Printf("%s (%s)\n", why.Name, formatGemVersions(why.Version, why.Variants))
	} else {
		fmt.Printf("%s (no locked version)\n", why.Name)
	}
	if why.Direct {
		fmt.Println("  direct dependency: yes")
	} else {
		fmt.Println("  direct dependency: no")
	}
	if len(why.Paths) == 0 {
		fmt.Println("  no direct dependency requires this gem")
		return nil
	}
	fmt.Println("  paths:")
	for _, path := range why.Paths {
		steps := make([]string, len(path))
		for i, d := range path {
			steps[i] = formatGemDependency(d)
		}
		fmt.Printf("    %s\n", strings.Join(steps, " -> "))
	}
	if why.OtherPaths {
		fmt.Printf("  more paths exist; shown is a shortest one for each direct dependency and each gem that requires %s\n", why.Name)
	}
	return nil
}

func gemNotFound(name string, known []string) error {
	return coded(codeNotFound, fmt.Errorf("gem %q not found in Gemfile.lock%s", name, suggest.Hint(suggest.Closest(name, known))))
}

func formatGemDependency(d gem.Dependency) string {
	if d.Constraint == "" {
		return d.Name
	}
	return fmt.Sprintf("%s (%s)", d.Name, d.Constraint)
}

func init() {
	gemCmd.Flags().BoolVar(&gemWhy, "why", false, "Show which direct dependencies bring the gem into the lockfile")
	registerCommand(rootCmd, gemCmd, optionalArg, commandSpec{flags: map[string]flagRules{"why": {Args: &oneArg}}})
}
