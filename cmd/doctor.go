package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/doctor"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/term"
)

var doctorModels bool

var doctorCmd = &cobra.Command{
	Use:   "doctor [--models [model...]]",
	Short: "Check project paths, schema and static routes without booting Rails",
	Long: `Check project paths, the schema and static routes without booting Rails.

--models also compares belongs_to and enum declarations with the columns in the
schema. Name models to check only those. The names are the same as for
"rails-kit model".

Findings have one of three severities. An error is a contradiction, such as a
foreign key that the table doesn't have, and makes the command exit 1. A warning
is likely but not certain. Unresolved means that the check was not possible.`,
	Example: `  rails-kit doctor
  rails-kit doctor --models
  rails-kit doctor --models Order Admin::User --json`,
	Args: countArgs(func(_ *cobra.Command, args []string) error {
		if len(args) > 0 && !doctorModels {
			return fmt.Errorf("model names need --models, got %q", args[0])
		}
		return nil
	}),
	ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if !doctorModels {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		names, directive := completeModelNames(cmd, args, toComplete)
		return excludeArgs(names, args), directive
	},
	RunE: runDoctor,
}

func init() {
	registerCommand(rootCmd, doctorCmd, noArgs, commandSpec{
		argsFlag: "models",
		flags:    map[string]flagRules{"models": {Args: &anyArgs}},
		failures: []reportFailure{{Reason: "error_finding", Code: codeCheckFailed}},
		effects:  prismEffects(nil),
	})
	doctorCmd.Flags().BoolVar(&doctorModels, "models", false, "Also compare model declarations with the schema, for the named models or all")
}

func runDoctor(cmd *cobra.Command, args []string) error {
	root, err := resolveRailsRoot()
	if err != nil {
		return err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return err
	}
	marker := filepath.Join(root, "config", "application.rb")
	if info, err := os.Stat(marker); err != nil || !info.Mode().IsRegular() {
		return coded(codeNotARailsRoot, fmt.Errorf("%s must be a regular file", marker))
	}
	cfg, paths, err := config.LoadWithPaths(root)
	if err != nil {
		return coded(codeParseError, fmt.Errorf("loading .rails-kit.yml: %w", err))
	}
	var modelPaths []string // nil for all models
	for _, name := range args {
		path, err := model.ResolveName(root, cfg.ModelsPath, name, pluralize.New(cfg.Plurals))
		if err != nil {
			return coded(codeNotFound, fmt.Errorf("resolving model: %w", err))
		}
		modelPaths = append(modelPaths, path)
	}
	report, d := doctor.Inspect(root, cfg, paths)
	warnings := schemaWarnings(root, d.SchemaPath, "", d.Schema)
	warnings = append(warnings, routeWarnings(root, d.SyntaxErrors, d.Routes)...)
	if doctorModels {
		files, err := report.InspectModels(cfg, d, modelPaths)
		if err != nil {
			return err
		}
		for _, file := range files {
			warnings = append(warnings, syntaxWarnings(root, file.Path, file.ParseErrors)...)
		}
	}

	if !jsonFlag || report.OK {
		printWarnings(cmd, warnings)
	}
	if jsonFlag {
		err = printJSON(cmd, report, warnings...)
	} else {
		_, err = fmt.Fprint(cmd.OutOrStdout(), formatDoctor(report, stdoutStyler()))
	}
	if err != nil {
		return err
	}
	if !report.OK {
		return coded(codeCheckFailed, fmt.Errorf("project checks failed"))
	}
	return nil
}

func formatDoctor(report doctor.Report, st term.Styler) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", st.Bold("Rails root:"), report.Root)
	optional := 0
	for _, c := range report.Checks {
		if c.Status == "optional" {
			optional++
			continue
		}
		fmt.Fprintf(&b, "[%s] %s  %s", st.Bold(c.Status), c.Key, rootRelPath(report.Root, c.Path))
		if c.SelectedPath != "" {
			fmt.Fprintf(&b, " -> %s (fallback)", rootRelPath(report.Root, c.SelectedPath))
		}
		if c.Detail != "" {
			fmt.Fprintf(&b, "  %s", c.Detail)
		}
		b.WriteByte('\n')
	}
	if optional > 0 {
		fmt.Fprintf(&b, "Optional paths absent: %d (use --json for paths)\n", optional)
	}
	if report.Models != nil {
		formatDoctorModels(&b, report.Models, st)
	}
	if report.OK {
		b.WriteString("No blocking errors.\n")
	}
	return b.String()
}

func formatDoctorModels(b *strings.Builder, m *doctor.ModelReport, st term.Styler) {
	fmt.Fprintf(b, "\n%s %d checked, %d skipped, %d unresolved, %d declarations compared with the schema\n", st.Bold("Models:"), m.Checked, m.Skipped, m.Unresolved, m.Declarations)
	for _, f := range m.Findings {
		fmt.Fprintf(b, "[%s] %s", st.Bold(f.Severity), f.Code)
		if f.Location.Path != "" {
			fmt.Fprintf(b, "  %s:%d", f.Location.Path, f.Location.StartLine)
			if f.Location.EndLine > f.Location.StartLine {
				fmt.Fprintf(b, "-%d", f.Location.EndLine)
			}
		}
		if f.Model != "" {
			fmt.Fprintf(b, "  %s", f.Model)
		}
		if f.Declaration != "" {
			fmt.Fprintf(b, " %s", f.Declaration)
		}
		fmt.Fprintf(b, "\n  %s", f.Message)
		if f.SchemaPath != "" {
			fmt.Fprintf(b, " (%s)", f.SchemaPath)
		}
		b.WriteByte('\n')
	}
}
