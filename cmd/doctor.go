package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/doctor"
	"github.com/janstol/rails-kit/internal/term"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check project paths, schema and static routes without booting Rails",
	Args:  countArgs(cobra.NoArgs),
	RunE:  runDoctor,
}

func init() { rootCmd.AddCommand(doctorCmd) }

func runDoctor(cmd *cobra.Command, _ []string) error {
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
	report, d := doctor.Inspect(root, cfg, paths)
	warnings := schemaWarnings(root, d.SchemaPath, "", d.Schema)
	warnings = append(warnings, routeWarnings(root, d.SyntaxErrors, d.Routes)...)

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
	if report.OK {
		b.WriteString("No blocking errors.\n")
	}
	return b.String()
}
