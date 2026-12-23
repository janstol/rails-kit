package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/routes"
)

// runRoutesCheck compares `routes --static` with a fresh run of `rails routes`.
func runRoutesCheck(ctx context.Context, cmd *cobra.Command, root string, args []string) error {
	routesRb, routesDir := filepath.Join(root, "config", "routes.rb"), filepath.Join(root, "config", "routes")
	before := routes.Fingerprint(routesRb, routesDir)

	static, warnings, err := parseStaticRoutes(root)
	if err != nil {
		return err
	}

	bootError := func(err error) error {
		return fmt.Errorf("--check needs to boot Rails and run \"bundle exec rails routes\": %w", err)
	}
	progress := io.Writer(os.Stderr)
	if jsonFlag {
		progress = io.Discard // so that stderr holds one JSON object if the check fails
	}
	output, err := routes.Run(ctx, root, progress)
	if err != nil {
		return withWarnings(bootError(err), warnings)
	}
	if routes.Fingerprint(routesRb, routesDir) != before {
		return withWarnings(errors.New("the route files changed while Rails was running, run the check again"), warnings)
	}
	rails, skipped, err := routes.ParseAppTable(output)
	if err != nil {
		return withWarnings(coded(codeParseError, bootError(err)), warnings)
	}
	if len(skipped) > 0 {
		warnings = append(warnings, jsonWarning{
			Code:    warningUnreadableOutput,
			Message: fmt.Sprintf("skipped lines in the output of \"rails routes\" (%d), starting with: %s", len(skipped), skipped[0]),
		})
	}

	result, err := routes.Compare(static, rails, args...)
	if err != nil {
		return withWarnings(routesFilterError(err), warnings)
	}

	// With --json, a failed check has its warnings only in the report, since stderr holds the JSON error.
	if !jsonFlag || result.Empty() {
		printWarnings(cmd, warnings)
	}
	if jsonFlag {
		if err := printJSON(cmd, result, warnings...); err != nil {
			return err
		}
	} else {
		fmt.Print(formatRoutesComparison(result))
	}
	if !result.Empty() {
		return coded(codeCheckFailed, fmt.Errorf("static routes differ from Rails: %s", summarizeRoutesComparison(result)))
	}
	return nil
}

func formatRoutesComparison(result routes.Comparison) string {
	var sections []string
	if result.Empty() {
		sections = append(sections, fmt.Sprintf("Static routes match Rails (%s).\n", countRoutes(result.Matching)))
	}
	addRoutes := func(title string, entries []routes.RouteEntry) {
		if len(entries) > 0 {
			sections = append(sections, fmt.Sprintf("%s (%d):\n%s", title, len(entries), formatCheckRoutes(entries)))
		}
	}
	addRoutes("Only in Rails, missing from --static", result.OnlyInRails)
	addRoutes("Only in --static, not in Rails", result.OnlyInStatic)

	if len(result.TargetDifferences) > 0 {
		var sb strings.Builder
		_, _ = fmt.Fprintf(&sb, "Different targets (%d):\n", len(result.TargetDifferences))
		for _, d := range result.TargetDifferences {
			_, _ = fmt.Fprintf(&sb, "  %s\n    static: %s\n    rails:  %s\n", strings.TrimSpace(d.Verb+" "+d.URIPattern), d.Static, d.Rails)
		}
		sections = append(sections, sb.String())
	}
	if len(result.HelperDifferences) > 0 {
		names := func(helpers []string) string {
			if len(helpers) == 0 {
				return "(none)"
			}
			return strings.Join(helpers, ", ")
		}
		var sb strings.Builder
		_, _ = fmt.Fprintf(&sb, "Different helpers (%d):\n", len(result.HelperDifferences))
		for _, d := range result.HelperDifferences {
			_, _ = fmt.Fprintf(&sb, "  %s\n    static: %s\n    rails:  %s\n", d.URIPattern, names(d.Static), names(d.Rails))
		}
		sections = append(sections, sb.String())
	}
	if n := len(result.FrameworkRoutes); n > 0 {
		sections = append(sections, fmt.Sprintf("Not compared: %s added by Rails itself (%s).\n", countRoutes(n), strings.Join(result.FrameworkNames(), ", ")))
	}
	return strings.Join(sections, "\n")
}

func formatCheckRoutes(entries []routes.RouteEntry) string {
	var buf strings.Builder
	w := tabwriter.NewWriter(&buf, 0, 2, 2, ' ', 0)
	for _, e := range entries {
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", e.Verb, e.URIPattern, e.ControllerAction, e.Prefix)
	}
	_ = w.Flush()

	// A route without a helper would end in padding.
	lines := strings.Split(buf.String(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

// summarizeRoutesComparison counts the differences, such as "2 only in Rails, 1 only in --static".
func summarizeRoutesComparison(result routes.Comparison) string {
	var parts []string
	add := func(n int, singular, plural string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+singular)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, plural))
		}
	}
	add(len(result.OnlyInRails), "only in Rails", "only in Rails")
	add(len(result.OnlyInStatic), "only in --static", "only in --static")
	add(len(result.TargetDifferences), "different target", "different targets")
	add(len(result.HelperDifferences), "different helper", "different helpers")
	return strings.Join(parts, ", ")
}

func countRoutes(n int) string {
	if n == 1 {
		return "1 route"
	}
	return fmt.Sprintf("%d routes", n)
}
