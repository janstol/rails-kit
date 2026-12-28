package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/janstol/rails-kit/internal/version"
)

type capabilitiesJSON struct {
	CLIVersion string              `json:"cli_version"`
	Commands   []commandCapability `json:"commands"`
}

type commandCapability struct {
	Path        string           `json:"path"`
	Usage       string           `json:"usage"`
	Aliases     []string         `json:"aliases"`
	Flags       []flagCapability `json:"flags"`
	OutputModes []string         `json:"output_modes"`
	RepeatFlag  string           `json:"repeat_flag,omitempty"`
	ArgsFlag    string           `json:"args_flag,omitempty"` // positional arguments are accepted only with this flag
	Project     string           `json:"project"`
	RailsBoot   bootPolicy       `json:"rails_boot"`
}

type flagCapability struct {
	Name      string `json:"name"`
	Shorthand string `json:"shorthand"`
	Type      string `json:"type"`
	Default   string `json:"default"`
	Inherited bool   `json:"inherited"`
}

type bootPolicy struct {
	Rules    []bootRule `json:"rules"`
	Fallback string     `json:"fallback"`
}

type bootRule struct {
	When map[string]bool `json:"when"`
	Boot string          `json:"boot"`
}

var capabilitiesCmd = &cobra.Command{
	Use:   "capabilities",
	Short: "List installed commands and output modes without a Rails project",
	Args:  countArgs(cobra.NoArgs),
	RunE:  runCapabilities,
}

func init() {
	rootCmd.AddCommand(capabilitiesCmd)
}

func runCapabilities(cmd *cobra.Command, _ []string) error {
	v, _, _ := version.Info()
	report := capabilitiesJSON{CLIVersion: v, Commands: []commandCapability{}}
	if err := report.collect(cmd.Root()); err != nil {
		return err
	}
	slices.SortFunc(report.Commands, func(a, b commandCapability) int { return strings.Compare(a.Path, b.Path) })
	if jsonFlag {
		return printJSON(cmd, report)
	}
	fmt.Printf("rails-kit %s (JSON schema %d)\n", v, jsonSchemaVersion)
	for _, c := range report.Commands {
		fmt.Printf("  %-24s %s\n", c.Path, strings.Join(c.OutputModes, ", "))
	}
	return nil
}

func (r *capabilitiesJSON) collect(parent *cobra.Command) error {
	for _, cmd := range parent.Commands() {
		if !cmd.IsAvailableCommand() || cmd.Name() == "help" {
			continue
		}
		if cmd.Runnable() {
			c := commandCapability{
				Path:    strings.TrimPrefix(cmd.CommandPath(), cmd.Root().CommandPath()+" "),
				Aliases: append([]string{}, cmd.Aliases...),
				Flags:   capabilityFlags(cmd),
			}
			// UseLine needs the inherited flags merged first to include [flags] on the first call.
			c.Usage = cmd.UseLine()
			slices.Sort(c.Aliases)
			if err := c.setBehavior(); err != nil {
				return err
			}
			r.Commands = append(r.Commands, c)
		}
		if err := r.collect(cmd); err != nil {
			return err
		}
	}
	return nil
}

func capabilityFlags(cmd *cobra.Command) []flagCapability {
	// InheritedFlags merges persistent flags into Flags, respecting local shadows.
	inherited := cmd.InheritedFlags()
	flags := []flagCapability{}
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		// Cobra adds these built-ins lazily during execution and help generation.
		if f.Hidden || f.Name == "help" || f.Name == "version" {
			return
		}
		flags = append(flags, flagCapability{
			Name: f.Name, Shorthand: f.Shorthand, Type: f.Value.Type(), Default: f.DefValue,
			Inherited: inherited.Lookup(f.Name) != nil,
		})
	})
	slices.SortFunc(flags, func(a, b flagCapability) int { return strings.Compare(a.Name, b.Name) })
	return flags
}

// Keep behavior explicit so a new command cannot silently advertise an incorrect boot policy.
func (c *commandCapability) setBehavior() error {
	c.Project = "required"
	c.OutputModes = []string{"json", "text"}
	c.RailsBoot = bootPolicy{Rules: []bootRule{}, Fallback: "never"}
	switch c.Path {
	case "capabilities", "version":
		c.Project = "none"
	case "completion bash", "completion fish", "completion zsh":
		c.Project = "none"
		c.OutputModes = []string{"script"}
	case "skill install", "skill uninstall":
		c.Project = "local_only"
		c.OutputModes = []string{"text"}
	case "doctor":
		c.ArgsFlag = "models"
	case "about":
		c.RailsBoot.Rules = []bootRule{{When: map[string]bool{"runtime": true}, Boot: "always"}}
	case "routes":
		c.RepeatFlag = "watch"
		c.RailsBoot = bootPolicy{
			Rules: []bootRule{
				{When: map[string]bool{"static": true, "check": true}, Boot: "always"},
				{When: map[string]bool{"static": true}, Boot: "never"},
				{When: map[string]bool{"refresh": true}, Boot: "always"},
				{When: map[string]bool{"no-cache": true}, Boot: "always"},
			},
			Fallback: "on_cache_miss",
		}
	case "concerns", "context", "controllers", "datagrids", "decorators", "fixtures", "formers", "gem", "helpers", "jobs", "locales", "mailers", "model", "presenters", "related", "schema", "services", "skeleton", "validators":
		// Project readers use the defaults.
	default:
		return fmt.Errorf("missing capability metadata for %q", c.Path)
	}
	return nil
}
