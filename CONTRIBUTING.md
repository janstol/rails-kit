# Contributing to rails-kit

## Prerequisites

- [mise](https://mise.jdx.dev/) — manages Go and tool versions, and defines the build tasks

## Setup

```sh
mise install
```

This installs the pinned Go and golangci-lint versions from `mise.toml`.

## Development Commands

```sh
mise run build          # build ./rails-kit binary
mise run test           # run all tests
mise run test-verbose   # run tests with verbose output
mise run test-coverage  # run tests with coverage report
mise run bench          # benchmarks + the startup budget check
mise run lint           # run golangci-lint
mise run release-notes v0.8.0  # preview the GitHub release notes for a version
mise run fmt            # format code
mise run tidy           # go mod tidy
mise run install        # build and install to $GOBIN
```

These are mise tasks defined in `mise.toml`; `mise tasks` lists them all. The pinned Go and golangci-lint versions are on PATH inside a task, so no `mise exec --` prefix is needed. The bare shorthand (`mise test`) works for every task except `fmt` and `install`, which collide with mise's own subcommands.

The enabled linter set is pinned in `.golangci.yml`, so `mise run lint` and CI check the same thing.

CI installs Go and golangci-lint from `mise.toml` too (via `jdx/mise-action`), so that file is the only place to bump them. When bumping Go, update the `go` line in `go.mod` to match.

## Testing

- Tests live alongside source in each package (`*_test.go`)
- Integration tests are in `cmd/`, unit tests in `internal/`
- Use `t.TempDir()` for filesystem isolation
- Shared test helpers live in `cmd/config_paths_test.go`
- The `testdata/` directory contains a sample Rails project used by tests

## Changelog and release notes

The GitHub release notes are generated from `CHANGELOG.md`, so write entries for the people reading a release:

- Say what changed for the user, in one to three sentences. Implementation detail belongs in the commit message.
- Add new entries under `[Unreleased]`.

Before tagging a release:

1. Rename the `[Unreleased]` section to the new version and date, and add an empty `[Unreleased]` above it.
2. Write a summary of one or two sentences directly under the version heading, before the first `###` heading. Put any upgrade steps specific to this release in the section too; the standard upgrade commands are added automatically.
3. Add the version's compare link at the end of the file and update the `[Unreleased]` one.
4. Preview the result with `mise run release-notes vX.Y.Z`.

The release workflow runs the same check before publishing and stops if the section, the summary or the compare link is missing.

## Pull Requests

- Run `mise run test`, `MISE_OFFLINE=1 mise exec -- go test -race ./...`, and `mise run lint` before submitting
- CI also runs `govulncheck ./...` and blocks reachable known vulnerabilities
- CI also runs the startup budget check (`TestStartupBudget`) as a blocking job — see `mise run bench` to run it locally
- CI runs the test suite on Linux, macOS, and Windows; race detector, benchmarks, and lint run on Linux only
- Keep PRs focused — one concern per PR
- Add tests for new behavior
