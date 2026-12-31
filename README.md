# rails-kit

A fast, compiled CLI for inspecting Rails projects. Most commands read project files directly without loading Rails, making them useful for developers, scripts, editors, and AI agents.

## Installation

```sh
brew install --cask janstol/tap/rails-kit
```

Homebrew is macOS/Linux only. On Windows, download the `windows_amd64.zip` asset from the
[releases page](https://github.com/janstol/rails-kit/releases) (works well with Rails-on-WSL2
setups too).

Or install with Go:

```sh
go install github.com/janstol/rails-kit@latest
```

## Quick start

Run [`rails-kit capabilities --json`](docs/json.md#capabilities) anywhere to discover installed commands, flags, output modes and when Rails boots. Omit `--json` for a compact listing.

Run `rails-kit` anywhere inside a Rails project. It finds the Rails root automatically; use `--root` to override it.

```sh
rails-kit about
rails-kit schema users
rails-kit routes users
rails-kit related user
rails-kit model user
rails-kit context user
rails-kit context app/controllers/admin/users_controller.rb
rails-kit context 'users#update' --only routes
rails-kit context app/services/users/create.rb
rails-kit skeleton app/services
```

Most inspection commands accept `--json` for structured output:

```sh
rails-kit model user --json
rails-kit --root /path/to/app schema users --json
```

The JSON is indented. Add `--compact` to print it on one line.

`schema`, `model` and `context` accept `--color=auto|always|never` (default `auto`) for terminal accents. `auto` disables color when stdout isn't a terminal; `NO_COLOR` (any non-empty value) disables color even under `--color=always`; `--json` output is never colored.

## Commands

| Command | Description |
|---------|-------------|
| `rails-kit doctor` | Check paths, schema fallback and static parser warnings without booting Rails, and compare `belongs_to` and `enum` declarations with the schema using `--models` |
| `rails-kit about` | Summarize application, dependency, runtime, and database metadata |
| `rails-kit schema [table...]` | Inspect `db/schema.rb` or `db/structure.sql`, list foreign keys from and to a table with `--references`, or compare it with a Git revision with `--diff main` |
| `rails-kit routes [pattern...]` | Cached Rails routes, offline `--static` parsing (with source lines using `--locations`, compared with Rails using `--check`, which boots Rails, or checked for routes hidden by earlier ones using `--shadowed`), or `--watch` re-render |
| `rails-kit related <name>` | Find files related to a model |
| `rails-kit fixtures [name]` | Inspect test fixtures |
| `rails-kit locales [scope]` | Browse locale keys and values, or find missing translations with `--missing cs --against en` |
| `rails-kit model <name>` | Summarize an Active Record model, with line numbers and methods using `--locations`, parent classes and concerns using `--inherited`, and the associations of other models that point to it using `--referenced-by` |
| `rails-kit context <target>` | Explore a model, controller, action or service with its table, routes and related files |
| `rails-kit skeleton <input...>` | Generate compact Ruby AST skeletons through Prism |
| `rails-kit gem [name]` | Inspect `Gemfile.lock`, or explain why a gem is in it with `--why` |
| `rails-kit concerns [name]` | Inspect model and controller concerns, with line numbers using `--locations` |
| `rails-kit controllers [name]` | Summarize a Rails controller's filters, rescue_from, and actions, with line numbers using `--locations` |
| `rails-kit mailers [name]` | Summarize a Rails mailer's defaults, layout, and attachments, with line numbers using `--locations` |
| `rails-kit jobs [name]` | Summarize a Rails ActiveJob's queue, retry/discard, and methods, with line numbers using `--locations` |
| `rails-kit services [name]` | Summarize a Rails service's constants, concerns, and methods, with line numbers using `--locations` |
| `rails-kit datagrids [name]` | Summarize a Rails datagrid's filters, columns, scope, and decorator, with line numbers using `--locations` |
| `rails-kit helpers [name]` | Summarize a Rails view helper's concerns, constants, and method signatures, with line numbers using `--locations` |
| `rails-kit decorators [name]` | Summarize a Rails decorator's parent class, concerns, macros, and method signatures, with line numbers using `--locations` |
| `rails-kit formers [name]` | Summarize a Rails form object's attributes, validations, macros, and method signatures, with line numbers using `--locations` |
| `rails-kit presenters [name]` | Summarize a Rails presenter's parent class, concerns, constants, attributes, macros, and method signatures, with line numbers using `--locations` |
| `rails-kit validators [name]` | Summarize a Rails validator's parent class, concerns, constants, macros, and method signatures, with line numbers using `--locations` |
| `rails-kit skill install\|uninstall` | Manage the bundled Claude Code or Codex skill |
| `rails-kit completion bash\|zsh\|fish` | Generate shell completions |
| `rails-kit version` | Print version information |
| `rails-kit capabilities` | List installed commands and output modes |

See the [command reference](docs/commands.md) for examples, JSON shapes, requirements, and limitations.

`rails-kit completion bash|zsh|fish` emits a shell completion script. Once sourced, commands also dynamically complete positional arguments — model names, table names, gem, concern, controller, mailer, job, service, datagrid, helper, decorator, former, presenter, and validator names, and locale keys (drilling down one dotted segment at a time for `locales`).

## Documentation

- [Command reference](docs/commands.md)
- [`--json` output contract](docs/json.md)
- [Static routes parser](docs/static-routes.md)
- [Configuration](docs/configuration.md)
- [Agent skill installation](docs/agent-skill.md)
- [Development and releases](docs/development.md)
- [Changelog](CHANGELOG.md)

## Runtime behavior

Most commands are pure Go and do not boot Rails. The main exceptions are:

- `routes` runs `bundle exec rails routes`; use `routes --static` for a fast offline approximation, or `routes --watch` to re-render on file change. `routes --static --check` boots Rails too, to compare both results.
- `about --runtime` boots Rails to obtain active runtime values; plain `about` is static.

`skeleton` parses Ruby through an embedded in-process Prism parser (pure-Go WASM) — no Ruby install required, and it does not load the Rails application.

Static parsing is intentionally conservative. Consult the relevant reference page before using its output as a source of truth in CI or production audits.
