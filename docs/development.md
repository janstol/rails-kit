# Development

## Build and test

The development environment uses [mise](https://mise.jdx.dev/), which pins the Go and golangci-lint versions and defines the build tasks. `mise install` is the only setup step.

```sh
mise install            # install the pinned toolchain
mise run build
mise run install
mise run test
mise run test-coverage
mise run bench
mise run lint
```

`mise tasks` lists every task. Tasks run with the pinned toolchain on PATH, so no `mise exec --` prefix is needed. The bare shorthand (`mise test`) works for every task except `fmt` and `install`, which collide with mise's own subcommands — spell those `mise run fmt` / `mise run install`.

CI runs the same startup budget check (`TestStartupBudget`) on every push and PR, in its own
`startup-budget` job. Since 2026-09-13 it is a blocking job — it fails the run if a budget is
exceeded, and logs the median and delta-over-floor for every case either way. `mise run bench`
locally is where you would act on a regression it flags.

## Parser fuzz tests

`mise run test` runs the seed cases and any saved regressions offline. For a bounded local run, pick one target per invocation. Each command skips ordinary tests and runs two fuzz workers for 30 seconds with a two-minute test timeout.

```sh
mise exec -- go test ./internal/schema -run '^$' -fuzz '^FuzzRubySchema$' -fuzztime=30s -parallel=2 -timeout=2m
mise exec -- go test ./internal/schema -run '^$' -fuzz '^FuzzSQLSchema$' -fuzztime=30s -parallel=2 -timeout=2m
mise exec -- go test ./internal/locales -run '^$' -fuzz '^FuzzNavigate$' -fuzztime=30s -parallel=2 -timeout=2m
mise exec -- go test ./internal/fixtures -run '^$' -fuzz '^FuzzFixtureERB$' -fuzztime=30s -parallel=2 -timeout=2m
mise exec -- go test ./internal/routes -run '^$' -fuzz '^FuzzParseStaticDetailed$' -fuzztime=30s -parallel=2 -timeout=2m
mise exec -- go test ./internal/routes -run '^$' -fuzz '^FuzzParseTable$' -fuzztime=30s -parallel=2 -timeout=2m
```

Malformed input can produce a parse error. Repeated calls should agree on results, warnings and errors. If Go finds a failure, replay the minimized case with the package and case name from its output, for example `mise exec -- go test ./internal/locales -run '^FuzzNavigate$/^HASH$'` with `HASH` replaced by the saved filename. Fix the cause, replay the case and commit the minimized input under the package's `testdata/fuzz/<target>/` directory with the fix.

## Rails parser references

The offline reference tests compare routes, schema, inflections, lockfile variants, translations and models with checked-in data from Rails and its dependencies. They check controller visibility, singleton table overrides, same-line associations, namespaced STI, custom keys, plural value shapes and route precedence. A monthly or manually triggered workflow regenerates the fixtures against the latest Rails 8.1 patch and reports differences without committing them. See [Rails parser references](../testdata/rails_reference/README.md) for regeneration, version pins and review of known differences.

## Golden files

`cmd/golden_test.go` pins the whole stdout (and, when non-empty, stderr) of `schema`,
`model`, `routes --static`, `concerns`, `locales`, and `skeleton` against files under
`cmd/testdata/golden/`. They exist to catch output-shape regressions — reordering, dropped
fields, reworded text — that fragment-based `strings.Contains` assertions would miss.

Run `go test ./cmd/ -run TestGolden -update` to regenerate them. A diff means the output
shape changed; review it like any other behavioral change before committing, rather than
reflexively re-running `-update` to make the test pass.

## Releases

Tagged releases publish prebuilt archives for:

- macOS `amd64` and `arm64`
- Linux `amd64` and `arm64`
- Windows `amd64`

Project history is maintained in the [changelog](../CHANGELOG.md). Release notes should call out static-parsing limitations and Rails runtime requirements where relevant.

## Behavioral differences

rails-kit originated as a replacement for several Ruby inspection scripts. Relevant differences include:

| Area | Behavior |
|------|----------|
| Key ordering | Locale and fixture keys are sorted alphabetically |
| ERB in fixtures | Scalar ERB becomes `__ERB__`; structural ERB is rejected; Rails metadata is hidden |
| Rails root detection | rails-kit walks up from the current working directory |
| Pluralization | The Go implementation includes suffix rules in addition to irregular mappings |
