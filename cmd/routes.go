package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/term"
)

var (
	routesRefresh       bool
	routesNoCache       bool
	routesStatic        bool
	routesLocations     bool
	routesCheck         bool
	routesShadowed      bool
	routesWatch         bool
	routesWatchInterval time.Duration
)

type routesJSON struct {
	Routes []routes.RouteEntry `json:"routes"`
}

var routesCmd = &cobra.Command{
	Use:   "routes [pattern...]",
	Short: "Cached, filtered rails routes output",
	Long: `Show rails routes output with optional filtering.

With no arguments, prints all routes (using cache if available).
With patterns, prints only routes matching any pattern (case-insensitive).

Routes are cached separately in tmp/ for each Rails environment (first nonempty RAILS_ENV, then RACK_ENV, then development).
Changes to config/routes.rb, Ruby files under config/routes/, or Gemfile.lock invalidate cached routes.
If these inputs change during a run, the output is printed without updating the cache.
Use --refresh for other app-specific settings or --no-cache to bypass reads and writes.

--static parses config/routes.rb directly in pure Go, without booting
Rails or shelling out to bundler (except with --check, see below). It's
fast and works even when the app can't boot, but it's an approximation: it understands resources/resource,
resource path/controller/helper/parameter options, namespaces, static
path/module/helper/controller scopes, standard or parenthesized namespaces,
static controller blocks, root, recursively drawn route files,
member/collection blocks, single-declaration inline namespace/member/collection
blocks, action filters, static block-defined route concerns, single-line or
comma-continued verb and match routes, and literal string redirects with
optional numeric status codes. Static engine, Rack, and constant-qualified
receiver mount points are represented, but their internal routes are not
expanded. Generated resource helpers follow Rails inspector output: only the
first enabled route sharing a helper displays its prefix. Conditional mounts are
included without evaluating their conditions and produce warnings. Callable or
parameterized concerns, executable inline blocks, dynamic redirects, and routes
drawn by gems are not modeled. Inline regex constraints for named path
parameters are included in endpoint text; other constraints remain approximate
and produce warnings. Use it for a quick answer, not as a replacement for
"rails routes".

--locations, only with --static, adds the file and line that declares each
route. A route from a drawn file or a concern shows the line in that file or
in the concern. Patterns do not search the location.

--check, only with --static, compares the result with "rails routes" and
exits with status 1 if they differ. Unlike the rest of --static, it needs an
app that can boot, because it runs "bundle exec rails routes". It neither
reads nor writes the cache. Verbs, paths, targets and helper names are
compared, but not the order of routes, constraints, defaults or the routes
inside mounted engines. Patterns limit the report.

--shadowed, only with --static, lists routes that Rails never reaches because
an earlier route matches the same requests, such as GET /users/new after
GET /users/:id. It shows both locations and compares routes in the order in
which Rails registers them, which differs from the order of the table. Cases
that depend on conditions, constraints or mounted apps are listed as possibly
hidden. It exits with status 1 only if a route is certainly hidden. A pattern
can match either route.

--strict keeps the static report and exits 1 on parsing warnings, even outside the filter. With --check, skipped Rails output lines also count and the comparison still runs.

--watch keeps rails-kit running and reprints whenever config/routes.rb or any
.rb file under config/routes/ changes, checking contents at --watch-interval
(default 1s). It composes with --static, patterns, and --json. With --json
--compact and piped output, each render is one line. On a TTY the screen
clears before each reprint; otherwise output is appended with a timestamped
header. A render error (e.g. a syntax error while editing) is
reported but does not stop watching. Exit with Ctrl-C.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if routesRefresh && routesNoCache {
			return coded(codeInvalidArgument, fmt.Errorf("--refresh and --no-cache are mutually exclusive"))
		}
		if routesStatic && (routesRefresh || routesNoCache) {
			return coded(codeInvalidArgument, fmt.Errorf("--static cannot be combined with --refresh or --no-cache"))
		}
		if routesLocations && !routesStatic {
			return coded(codeInvalidArgument, fmt.Errorf("--locations requires --static"))
		}
		strict, err := cmd.Flags().GetBool("strict")
		if err != nil {
			return err
		}
		if strict && !routesStatic {
			return coded(codeInvalidArgument, errors.New("--strict requires --static"))
		}
		if strict && routesWatch {
			return coded(codeInvalidArgument, errors.New("--strict cannot be combined with --watch"))
		}
		if routesCheck {
			switch {
			case !routesStatic:
				return coded(codeInvalidArgument, fmt.Errorf("--check requires --static"))
			case routesWatch:
				return coded(codeInvalidArgument, fmt.Errorf("--check cannot be combined with --watch, it would boot Rails on every change"))
			case routesLocations:
				return coded(codeInvalidArgument, fmt.Errorf("--check cannot be combined with --locations"))
			}
		}
		if routesShadowed {
			switch {
			case !routesStatic:
				return coded(codeInvalidArgument, errors.New("--shadowed requires --static"))
			case routesCheck:
				return coded(codeInvalidArgument, errors.New("--shadowed cannot be combined with --check"))
			case routesWatch:
				return coded(codeInvalidArgument, errors.New("--shadowed cannot be combined with --watch"))
			case routesLocations:
				return coded(codeInvalidArgument, errors.New("--shadowed cannot be combined with --locations, it always shows them"))
			}
		}
		if routesWatchInterval < minWatchInterval {
			return coded(codeInvalidArgument, fmt.Errorf("--watch-interval must be at least 100ms"))
		}

		root, err := resolveRailsRoot()
		if err != nil {
			return err
		}

		if !routesWatch {
			return runRoutes(cmd.Context(), cmd, root, args)
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runRoutesWatch(ctx, cmd, root, args)
	},
}

func runRoutes(ctx context.Context, cmd *cobra.Command, root string, args []string) error {
	if routesCheck {
		return runRoutesCheck(ctx, cmd, root, args)
	}
	if routesShadowed {
		return runRoutesShadowed(cmd, root, args)
	}
	if routesStatic {
		entries, warnings, err := parseStaticRoutes(root)
		if err != nil {
			return err
		}
		if len(args) > 0 {
			entries, err = routes.FilterEntries(entries, args)
			if err != nil {
				return withWarnings(routesFilterError(err), warnings)
			}
		}
		return printReport(cmd, warnings, "",
			func() routesJSON {
				if entries == nil {
					entries = []routes.RouteEntry{}
				}
				return routesJSON{Routes: entries}
			},
			func() string {
				if routesLocations {
					return routes.FormatTableWithLocations(entries)
				}
				return routes.FormatTable(entries)
			})
	}

	progress := routesProgressWriter()
	var output string
	var err error
	switch {
	case routesNoCache:
		output, err = routes.Run(ctx, root, progress)
	case routesRefresh:
		output, err = routes.Refresh(ctx, root, progress)
	default:
		output, err = routes.Cache(ctx, root, progress)
	}
	if err != nil {
		return fmt.Errorf("fetching routes: %w (hint: try --static for an offline, pure-Go approximation)", err)
	}

	if len(args) == 0 {
		if jsonFlag {
			entries, err := routes.ParseTable(output)
			if err != nil {
				return coded(codeParseError, err)
			}
			return printJSON(cmd, routesJSON{Routes: entries})
		}
		fmt.Print(output)
		return nil
	}

	filtered, err := routes.Filter(output, args)
	if err != nil {
		return routesFilterError(err)
	}
	if jsonFlag {
		entries, err := routes.ParseTable(filtered)
		if err != nil {
			return coded(codeParseError, err)
		}
		return printJSON(cmd, routesJSON{Routes: entries})
	}
	fmt.Print(filtered)
	return nil
}

// Keep stderr available for a single JSON error envelope, even if a cache write fails.
func routesProgressWriter() io.Writer {
	if jsonFlag {
		return io.Discard
	}
	return os.Stderr
}

// parseStaticRoutes reads the route files for `routes --static`.
func parseStaticRoutes(root string) ([]routes.RouteEntry, []jsonWarning, error) {
	routesPath := filepath.Join(root, "config", "routes.rb")
	cfg, err := config.Load(root)
	if err != nil {
		return nil, nil, fmt.Errorf("loading config: %w", err)
	}
	var result routes.StaticResult
	switch {
	case routesShadowed:
		result, err = routes.ParseStaticForShadowing(routesPath, root, pluralize.New(cfg.Plurals))
	case routesLocations:
		result, err = routes.ParseStaticWithLocations(routesPath, root, pluralize.New(cfg.Plurals))
	default:
		result, err = routes.ParseStaticDetailed(routesPath, pluralize.New(cfg.Plurals))
	}
	if err != nil {
		return nil, nil, coded(codeParseError, fmt.Errorf("parsing %s: %w", routesPath, err))
	}
	return result.Entries, routeWarnings(root, result.SyntaxErrors, result.Warnings), nil
}

// routeWarnings converts what `routes --static` reports. Syntax errors come first.
func routeWarnings(root string, syntaxErrors, unsupported []routes.StaticWarning) []jsonWarning {
	var warnings []jsonWarning
	for _, w := range syntaxErrors {
		warnings = append(warnings, newWarning(root, warningSyntaxError, w.Path, w.Line, w.Message))
	}
	for _, w := range unsupported {
		warnings = append(warnings, newWarning(root, warningUnsupportedRoute, w.Path, w.Line, w.Message))
	}
	return warnings
}

// routesFilterError adds context and the matching JSON error code to an error from filtering routes.
func routesFilterError(err error) error {
	wrapped := fmt.Errorf("filtering routes: %w", err)
	switch {
	case errors.Is(err, routes.ErrNoMatch):
		return coded(codeNotFound, wrapped)
	case errors.Is(err, routes.ErrNotTabular):
		return coded(codeParseError, wrapped)
	default:
		return wrapped
	}
}

// runRoutesWatch renders routes once, then keeps polling config/routes.rb and
// config/routes/ for changes until ctx is canceled. The caller is
// responsible for wiring ctx to cancel on an interrupt/terminate signal.
func runRoutesWatch(ctx context.Context, cmd *cobra.Command, root string, args []string) error {
	routesRb := filepath.Join(root, "config", "routes.rb")
	routesDir := filepath.Join(root, "config", "routes")

	first := true
	render := func() error {
		tty := term.IsTTY(os.Stdout)
		if tty {
			term.Clear(os.Stdout)
		} else if !first {
			_, _ = fmt.Fprintf(os.Stderr, "-- %s routes changed --\n", time.Now().Format(time.RFC3339))
		}
		err := runRoutes(ctx, cmd, root, args)
		if tty {
			_, _ = fmt.Fprintln(os.Stderr, "-- watching config/routes.rb, config/routes/ · Ctrl-C to stop --")
		}
		first = false
		return err
	}

	onErr := func(err error) {
		_, _ = fmt.Fprintf(os.Stderr, "%s%v\n", formatWarnings(errorWarnings(err)), err)
	}

	baseline := routes.Fingerprint(routesRb, routesDir)
	if err := render(); err != nil {
		onErr(err)
	}

	return routes.Watch(ctx, routesRb, routesDir, baseline, routesWatchInterval, render, onErr)
}

const minWatchInterval = 100 * time.Millisecond

func init() {
	const routeCache = "<root>/tmp/routes_cache_v1_<digest>.json"
	cached := map[string]bool{"static": false, "refresh": false, "no-cache": false}
	registerCommand(rootCmd, routesCmd, anyArgs, commandSpec{
		repeatFlag: "watch",
		flags: map[string]flagRules{
			"check":          {Requires: []string{"static"}, Conflicts: []string{"watch", "locations"}},
			"locations":      {Requires: []string{"static"}},
			"shadowed":       {Requires: []string{"static"}, Conflicts: []string{"check", "watch", "locations"}},
			"strict":         {Requires: []string{"static"}, Conflicts: []string{"watch"}},
			"static":         {Conflicts: []string{"refresh", "no-cache"}},
			"refresh":        {Conflicts: []string{"no-cache"}},
			"watch-interval": {Minimum: minWatchInterval.String()},
		},
		failures: []reportFailure{
			{Flag: "check", Reason: "route_difference", Code: codeCheckFailed},
			{Flag: "shadowed", Reason: "route_shadowing", Code: codeCheckFailed},
			{Flag: "strict", Reason: "parsing_warning", Code: codeCheckFailed},
		},
		effects: append(prismEffects(map[string]bool{"static": true}),
			fileEffect{Operation: "read", Destination: routeCache, When: cached},
			fileEffect{Operation: "write", Destination: routeCache, When: cached, Condition: "cache_miss"},
			fileEffect{Operation: "write", Destination: routeCache, When: map[string]bool{"refresh": true}},
		),
		boot: bootPolicy{
			Rules: []bootRule{
				{When: map[string]bool{"static": true, "check": true}, Boot: "always"},
				{When: map[string]bool{"static": true}, Boot: "never"},
				{When: map[string]bool{"refresh": true}, Boot: "always"},
				{When: map[string]bool{"no-cache": true}, Boot: "always"},
			},
			Fallback: "on_cache_miss",
		},
	})
	routesCmd.Flags().Bool("strict", false, "Exit 1 after reporting parsing warnings (requires --static, incompatible with --watch)")
	routesCmd.Flags().BoolVar(&routesRefresh, "refresh", false, "Force cache regeneration")
	routesCmd.Flags().BoolVar(&routesNoCache, "no-cache", false, "Skip cache entirely (don't read or write)")
	routesCmd.Flags().BoolVar(&routesStatic, "static", false, "Parse config/routes.rb directly (offline, pure Go, approximate)")
	routesCmd.Flags().BoolVar(&routesLocations, "locations", false, "Show the file and line of each route (requires --static)")
	routesCmd.Flags().BoolVar(&routesCheck, "check", false, "Compare with rails routes and exit with status 1 on differences (requires --static, boots Rails)")
	routesCmd.Flags().BoolVar(&routesShadowed, "shadowed", false, "List routes hidden by earlier ones and exit with status 1 if a case is certain (requires --static)")
	routesCmd.Flags().BoolVar(&routesWatch, "watch", false, "Watch config/routes.rb and config/routes/, reprinting on change")
	routesCmd.Flags().DurationVar(&routesWatchInterval, "watch-interval", time.Second, "Poll interval for --watch (minimum 100ms)")
}
