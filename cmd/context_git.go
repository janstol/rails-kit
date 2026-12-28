package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/gitfile"
	"github.com/janstol/rails-kit/internal/modelcontext"
)

func gitContext(cmd *cobra.Command) bool {
	staged, _ := cmd.Flags().GetBool("staged")
	return staged || cmd.Flags().Changed("diff")
}

func runGitContext(cmd *cobra.Command, selected map[string]bool) error {
	staged, _ := cmd.Flags().GetBool("staged")
	revision, _ := cmd.Flags().GetString("diff")
	if cmd.Flags().Changed("diff") {
		if staged {
			return coded(codeInvalidArgument, errors.New("--diff and --staged cannot be used together"))
		}
		if strings.TrimSpace(revision) == "" {
			return coded(codeInvalidArgument, errors.New("--diff requires a Git revision"))
		}
	}
	root, err := resolveRailsRoot()
	if err != nil {
		return err
	}
	b, err := modelcontext.CollectChanges(root, revision, staged, selected)
	if errors.Is(err, gitfile.ErrRevision) {
		return coded(codeInvalidArgument, err)
	}
	if err != nil {
		return err
	}
	warnings := routeWarnings(".", b.Syntax, b.Unsupported)
	for _, w := range b.SchemaWarnings {
		warnings = append(warnings, newWarning(".", warningUnsupportedSchema, w.Path, w.Line, w.Message))
	}
	return printReport(cmd, uniqueWarnings(warnings), "", func() *modelcontext.Batch { return b }, func() string { return formatGitContext(b) })
}

func formatGitContext(b *modelcontext.Batch) string {
	var out strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&out, format+"\n", args...) }
	base := b.Base
	if base == "" {
		base = "empty tree"
	}
	line("Git %s against %s", b.Mode, base)
	if len(b.Changes) == 0 {
		line("No relevant changes.")
	}
	for _, c := range b.Changes {
		name := c.New
		if name == "" {
			name = c.Old
		}
		if c.Status == "R" {
			name = c.Old + " -> " + c.New
		}
		line("  %s  %s", c.Status, name)
	}
	evidence := func(label string, entries []modelcontext.Evidence) {
		for _, e := range entries {
			name := e.Path
			if e.Line > 0 {
				name += fmt.Sprintf(":%d", e.Line)
			}
			line("  %s %s %s (%s, %s)", label, e.Side, name, e.Match, e.Reason)
		}
	}
	for _, m := range b.Models {
		line("\nModel %s", m.Path)
		for _, d := range m.Definitions {
			line("  %s %s at line %d", d.Side, d.Class, d.Line)
		}
		evidence("Source", m.Evidence)
		evidence("Related", m.Related)
	}
	if b.Schema != nil && !b.Schema.Empty() {
		line("\nSchema %s -> %s", b.Schema.Before, b.Schema.After)
		out.WriteString(formatSchemaDiff(b.Schema.Diff, stdoutStyler()))
	}
	if b.Routes != nil && len(*b.Routes) > 0 {
		line("\nStatic routes")
		for _, r := range *b.Routes {
			loc := ""
			if r.Location != nil {
				loc = fmt.Sprintf(" %s:%d", r.Location.Path, r.Location.StartLine)
			}
			line("  %s %s %s %s %s %s%s", r.Status, r.Side, r.Verb, r.URIPattern, r.ControllerAction, r.Prefix, loc)
		}
	}
	for _, u := range b.Unavailable {
		line("  %s unavailable: %s", u.Section, u.Reason)
	}
	return out.String()
}
