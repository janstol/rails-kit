package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/janstol/rails-kit/internal/term"
	"github.com/janstol/rails-kit/internal/version"
)

type capabilitiesJSON struct {
	CLIVersion string              `json:"cli_version"`
	Commands   []commandCapability `json:"commands"`
}

type commandCapability struct {
	Path             string           `json:"path"`
	Usage            string           `json:"usage"`
	Aliases          []string         `json:"aliases"`
	Flags            []flagCapability `json:"flags"`
	OutputModes      []string         `json:"output_modes"`
	RepeatFlag       string           `json:"repeat_flag,omitempty"`
	ArgsFlag         string           `json:"args_flag,omitempty"` // positional arguments are accepted only with this flag
	Project          string           `json:"project"`
	RailsBoot        bootPolicy       `json:"rails_boot"`
	Args             argBounds        `json:"args"`
	Exit             exitPolicy       `json:"exit"`
	FileEffects      []fileEffect     `json:"file_effects"`
	BootedAppEffects string           `json:"booted_app_effects,omitempty"`
}

type flagCapability struct {
	Description string `json:"description"`
	Name        string `json:"name"`
	Shorthand   string `json:"shorthand"`
	Type        string `json:"type"`
	Default     string `json:"default"`
	Inherited   bool   `json:"inherited"`
	flagRules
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
	RunE:  runCapabilities,
}

func init() {
	registerCommand(rootCmd, capabilitiesCmd, noArgs, commandSpec{project: "none"})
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
			if err := c.setBehavior(cmd); err != nil {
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
		var rules flagRules
		switch f {
		case cmd.Root().PersistentFlags().Lookup("color"):
			rules.AcceptedValues = term.ModeNames()
		case cmd.Root().PersistentFlags().Lookup("compact"):
			rules.Requires = []string{"json"}
		}
		flags = append(flags, flagCapability{
			flagRules:   rules,
			Description: f.Usage, Name: f.Name, Shorthand: f.Shorthand, Type: f.Value.Type(), Default: f.DefValue,
			Inherited: inherited.Lookup(f.Name) != nil,
		})
	})
	slices.SortFunc(flags, func(a, b flagCapability) int { return strings.Compare(a.Name, b.Name) })
	return flags
}
