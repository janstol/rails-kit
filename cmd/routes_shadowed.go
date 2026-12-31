package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/routes"
)

// runRoutesShadowed lists the routes that earlier ones hide, without booting Rails.
func runRoutesShadowed(cmd *cobra.Command, root string, args []string) error {
	entries, warnings, err := parseStaticRoutes(root)
	if err != nil {
		return err
	}
	report, err := routes.FindShadowed(entries, args...)
	if err != nil {
		return withWarnings(routesFilterError(err), warnings)
	}

	var failure string
	if n := report.Definite(); n > 0 {
		failure = "found routes hidden by earlier ones: " + countRoutes(n)
	}
	return printReport(cmd, warnings, failure,
		func() routes.ShadowReport { return report },
		func() string { return formatShadowedRoutes(report) })
}

func formatShadowedRoutes(report routes.ShadowReport) string {
	if len(report.Shadowed) == 0 {
		return fmt.Sprintf("No hidden routes found (%s).\n", countRoutes(report.Checked))
	}
	describe := func(verb string, e routes.RouteEntry) string {
		text := strings.TrimSpace(verb+" "+e.URIPattern) + "  " + e.ControllerAction
		if e.Location != nil {
			text += fmt.Sprintf("  %s:%d", e.Location.Path, e.Location.StartLine)
		}
		return text
	}
	var sections []string
	addSection := func(title, relation string, definite bool, count int) {
		if count == 0 {
			return
		}
		var sb strings.Builder
		_, _ = fmt.Fprintf(&sb, "%s (%d):\n", title, count)
		for _, s := range report.Shadowed {
			if s.Definite != definite {
				continue
			}
			_, _ = fmt.Fprintf(&sb, "  %s\n    %s %s", describe(s.Verb, s.Later), relation, describe(s.Earlier.Verb, s.Earlier))
			if len(s.Reasons) > 0 {
				_, _ = fmt.Fprintf(&sb, " (%s)", strings.Join(s.Reasons, ", "))
			}
			sb.WriteByte('\n')
		}
		sections = append(sections, sb.String())
	}
	definite := report.Definite()
	addSection("Hidden routes", "hidden by", true, definite)
	addSection("Possibly hidden", "possibly hidden by", false, len(report.Shadowed)-definite)
	return strings.Join(sections, "\n")
}
