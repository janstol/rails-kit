# Changelog

All notable changes to `rails-kit` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project aims to follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `--compact` prints `--json` output and errors on one line. In our sample reports that is about 39% fewer bytes. With `routes --watch` it gives one JSON object per line. Indented output stays the default.
- `model --referenced-by` lists the associations in the project that point to a model, with their file and line. It follows `class_name`, namespaces, concerns, `through` and `as:`, marks inferred and ambiguous results, and lists associations whose target the source does not tell separately.
- `routes --static --shadowed` lists routes that Rails never reaches because an earlier route matches the same requests, such as `/users/new` after `/users/:id`, with the file and line of both. It follows the order in which Rails registers routes, also across drawn files and concerns, and exits with status 1 if a route is certainly hidden. Cases that depend on conditions, constraints or mounted apps are listed separately with the reason.
- `context --json` lists the possible models in `candidates` of an `unavailable` entry when several fit the target. They used to be only in the text of `reason`.
- `related --json` has `match` and `inferred` for each category, like `context --json`, so files that only contain the model's name can be told apart from exact matches.
- `model --json` and `context --json` have `table_name_dynamic: true` when a model sets a table name that can't be read without running Ruby. It used to look the same as a model that does not set one.
- `docs/json.md` explains how each command marks declared, inferred, ambiguous, unresolved and unsupported results.
- `--locations` for `concerns`, `controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters` and `validators` adds the line numbers of each entry, as in `model`. With `--json` they are in `locations`. Default output is unchanged.

### Fixed

- `model`, `context` and `doctor --models` read a table name that is also assigned to a constant or variable, as in `TABLE = self.table_name = "archived_posts"`. Since the last release they used the default table instead, so `doctor --models` could miss a missing foreign key.
- `model` no longer lists validators switched off with `false` or `nil`, such as `uniqueness: false`. Only `presence` and `confirmation` were left out before.
- `model` lists every callback of `validate :check_name, :check_title`, not just the first.
- `skeleton` shows the right visibility of class methods changed by name inside `class << self`, such as `private :foo` after `def self.foo`. `model --locations` and the other readers that list class methods include those defined with `private_class_method def self.foo`. `datagrids`, `decorators`, `formers`, `presenters` and `validators` used to show these definitions under macros.
- `model --locations` and `association_details` count the text of heredocs in the lines of a declaration. The end line used to be the line on which the heredoc starts.
- `routes --static` shows constraints given directly, such as `get "/a/:id", id: /\d+/`, and constraints of `root`. They used to be dropped without a warning. Those it cannot read, such as `id: UUID_REGEX` or `root "a#b", constraints: { subdomain: "x" }`, now cause a warning, so `--strict` can fail where it passed before. Constraints on glob parameters such as `*path` and on parameters in the middle of a segment are shown too, instead of causing a warning.
- `skeleton` now shows visibility changes made by name, including literal arrays, and recognizes `private_class_method` and `public_class_method`. A bare `private` no longer marks `def self.foo` private. Inline definitions such as `private def foo` move from `calls` to `methods` in JSON and appear without their bodies in both output formats.
- `controllers` and `context` now exclude actions made private or protected with literal arrays such as `private %i[one two]`. The same fix applies to `model --locations`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters` and `validators`. These readers also recognize splatted literal arrays and methods made public again.
- `doctor --models` ignores `belongs_to` and `enum` calls inside ordinary methods. A later call inside a method could hide a missing foreign key by replacing the class declaration.
- `model`, `model --inherited` and `context` now list multiple declarations on one line, including in one-line classes. They recognize calls on `self`, keep names such as `:ready?`, show all callback targets and skip calls inside ordinary methods and callback, validation, scope and association blocks.
- Model summaries read validation options from arguments, so comments and strings no longer add spurious validators. Multiline delegates omit comments and continuation markers, scope parameters keep nested parentheses, and multiline `self.table_name` assignments are recognized by model summaries and `doctor --models`.
- `routes --static`, `context` and `doctor` no longer crash on an `if` or `unless` in a routes file with an empty body or only comments in it.
- `routes`, `routes --watch` and `routes --static --check` notice edits to route files that keep the file size and modification time, and edits to the target of a symlinked file in `config/routes/`. `routes` used to keep printing the old cached result. After the upgrade, the first `routes` call in each environment boots Rails once to renew the cache.
- `routes`, `routes --watch` and `routes --static --check` notice changes to route files when `config/routes` or a directory inside it is a symlink. `routes` used to keep printing the old cached result.
- On Windows, `routes` and `routes --watch` no longer sometimes treat unchanged route files as changed, which booted Rails or printed the routes again for nothing.
- `routes --static` lists the routes of all definitions of a concern that is defined or replaced in branches of a condition. Only the last definition used to count, so routes were missing, and `--shadowed` could report a route as certainly hidden and exit with status 1 although that depends on the condition.
- `routes --static` lists the routes of all branches of `if`, `unless`, `case` and `A ? B : C`. Routes in `elsif` and `else` and everything inside `case` used to be left out without a warning. `--check` can therefore report routes of a branch that Rails did not run.
- `context`, `doctor --models`, `related`, `fixtures` and `routes --static` use the right plural of compound names with an irregular last word, such as `visited_people` for `VisitedPerson`. They used to look for `visited_persons`, so tables, controllers and fixtures were not found. Words in `plurals` in `.rails-kit.yml` now apply to the last word of compound names too.

## [0.10.0] - 2026-12-31

This release helps with reviewing changes and checking a project without booting Rails: `context --diff` and `context --staged` show what a change affects, `schema --diff` compares the schema with a Git revision, and `doctor` finds problems in the configuration and in model declarations. It also fixes many cases where `routes --static`, `model` and `context` left something out or showed it wrong.

### Added

- `doctor` checks the project setup without booting Rails: the configured directories, `Gemfile.lock`, the schema file and the static routes. It shows which schema file is used when the configured one is missing. It exits with status 1 if a path set in `.rails-kit.yml` is missing or a file cannot be read, while parser warnings leave the status at 0.
- `doctor --models` compares `belongs_to` and `enum` declarations with the schema and shows the file and line of missing key columns, missing enum columns and optional associations whose key is `NOT NULL`. `doctor --models Order` checks one model. Only definite contradictions fail the command. Likely problems are warnings, and what could not be checked is listed as unresolved.
- `context` accepts controller files, actions such as `users#update` and service files. It shows matching routes offline and lists possible models when several fit the same name.
- `context --diff main` and `context --staged` collect the context of changed files: the affected models, their related files, schema changes and changed static routes. `--diff` compares a Git revision with the working files, and `--staged` compares `HEAD` with the index. When several models fit a file, all of them are listed. The checkout and the index are not touched.
- `--strict` for `model`, `context` and `routes --static` exits with status 1 when part of the source could not be read, for example because of a Ruby syntax error. The result is still printed. The `--json` error code is `check_failed`.
- `capabilities` lists the installed commands, and works outside a Rails project. With `--json` it also describes the arguments, the flags and which of them can be combined, when Rails is booted, the exit behavior, and the cache and skill files a command can write.
- `schema users --references` lists the foreign keys from and to a table, with the columns on both sides. Columns such as `user_id` without a declared constraint are matched by name and marked as inferred. It works with `schema.rb` and with `structure.sql` from PostgreSQL.
- `schema --diff main` shows which tables, columns, indexes, keys and constraints changed since a Git revision, including changed defaults and nullability. `schema users --diff HEAD~5` looks at one table only. It reads the old version from Git without touching the checkout, and works with `schema.rb` and with `structure.sql` from PostgreSQL.
- `gem NAME --why` shows which direct dependencies bring a gem into the lockfile and through which gems, for example `rails-kit gem nokogiri --why`. It reads only `Gemfile.lock` and also explains names without a locked version, such as `bundler`.
- `--json` output has a `warnings` list when the result may be incomplete, because of a Ruby syntax error or a route that `routes --static` could not read. Each warning has a code, a message, and the file and line. Output without warnings is unchanged.
- `model --locations` shows the line numbers of associations, callbacks and all other entries, and also lists the model's methods. With `--json`, the lines are in a separate `locations` object.
- `model --json` and `context --json` have `association_details` with the kind, name, lines and options of each association, including `foreign_key`, `primary_key`, `source_type`, `counter_cache`, `touch`, `autosave` and `strict_loading`. Options with a computed value are listed separately, so they are not mistaken for missing ones. The `associations` list is unchanged.
- `model --inherited` also shows what a model gets from its parent classes and included concerns, with one block for each class or module and its file. It lists those it could not follow, such as a parent from a gem. It works without loading Rails and can be combined with `--locations` and `--json`.
- `routes --static --locations` shows the file and line that declares each route, also for routes from drawn files and concerns.
- `routes --static --check` compares the static routes with `rails routes` and exits with status 1 if verbs, paths, targets or helper names differ. Unlike the rest of `--static`, it boots Rails. The new warning code `unreadable_output` is for lines from Rails that are not routes, and has no `location`.

### Changed

- `routes --static` and `context` report each warning once. A warning from a route concern used to be repeated for every use of the concern.
- `routes` keeps a separate cache for each Rails environment, so switching `RAILS_ENV` or `RACK_ENV` no longer shows the routes of the other one. A changed `Gemfile.lock` makes the cache stale too. The cache is now in `tmp/routes_cache_v1_*.json`. The old `tmp/routes_cache.txt` and `tmp/routes_dir.flag` are no longer used and can be deleted.
- `gem` shows all locked platform variants of a gem, such as `nokogiri (1.18.0, 1.18.0-x86_64-linux)`, and `gem NAME` lists the dependencies of each. Only the last variant used to be shown, so dependencies of the others could be missing. With `--json`, such gems have a `variants` list, and `version` is the generic Ruby variant if there is one.

### Fixed

- `routes` no longer caches output that is not a routes table. If Rails printed something else once and still exited with status 0, `routes --json` and filters kept failing until the cache was refreshed. An existing good cache is now kept.
- `routes --json` writes only the JSON error object to stderr when it fails. The progress message and cache warnings used to be printed before it, so the output could not be parsed.
- `schema` and `context` find tables in `schema.rb` written as `create_table 'users'` or `create_table :users`, with parentheses or over several lines. They used to be missing from the list and reported as not found.
- `model` and `context` read a `self.table_name = "..."` that is on the same line as the class or another declaration. If a model defines its own `table_name` method in `class << self`, `context` says that the table is unknown instead of guessing it from the class name.
- `model` and `context` show options on the following lines in files with Windows line endings (CRLF). `presence: true` or `to: :account` used to be left out.
- `controllers` lists the right actions after `private :secret` or `public :index`. Methods made private by name used to be listed, and those made public again were missing.
- `locales --missing` reports keys that are a list in one locale and a single text in the other, also inside plural forms. They used to pass, with `--check` too.
- `routes --static` and `context` read `namespace "api"` with a string name and the `path:`, `as:`, `module:` and `controller:` options of `namespace`. The name or the options used to be ignored without a warning, so paths, helpers and controllers were wrong. A `namespace` with a dynamic name or dynamic options is now skipped with a warning, and `defaults: { ... }` no longer breaks the routes after it.
- `routes --static` and `context` show the name from `as:` on `root`, such as `home_root`. Roots with a redirect, with `controller:` and `action:`, or with only an action in a `controller` block are no longer missing, and `via:` is used.
- `routes --static` and `context` name resources like Rails. `resources :news` gives `news_index` and `news` instead of `news` and `new`, and words such as `courses`, `houses` and `movies` have the right singular. Parameters of nested routes follow `as:`, `resources "posts"` with a string name is read, and options set to `nil` count as not given.
- `routes --static` and `context` find the right controller for more verb routes. `get "a/b"` goes to `a#b` also inside a `controller`, `namespace` or `resources` block, `get "e-f"` uses the action `e_f`, `to: "show"` sets the action, and a `namespace` inside a `resources` or `controller` block keeps both the module and the controller.
- `routes --static` skips a `scope` with `**options` and warns about it. The options used to be ignored without a warning.
- `routes --static` and `context` name verb routes after their path, as Rails does. `post "/login", to: "sessions#create"` is now `login` instead of `create`, redirects without `as:` have a name too, and a name used by several routes is shown only on the first one. Member and collection routes for actions such as `delete :destroy, on: :collection` have the right path, `/posts` instead of `/posts/destroy`.
- `schema` no longer leaves out the table after a partitioned table in `structure.sql`, or after one with `INHERITS` or `WITH`. Its columns used to be shown as part of the table before it.
- `schema` and `context` find tables that `structure.sql` creates with `CREATE UNLOGGED TABLE`. They used to be missing from the list and reported as not found.
- `routes --static` and `context` warn about Ruby syntax errors in the routes files. Routes after such an error used to be missing without a warning.
- `context` looks up parent models like Ruby when it needs their table. For `class Admin::Order < Base` it uses the table of `Base`, not of `Admin::Base`, and it names a parent class that is not in the project.
- `context` finds the same parent as Rails for a class with the same short name as its parent. For `class Base < Base` inside `Admin::Deep` it uses the table of `Base`, not of `Admin::Base`.
- `context` finds the table of a parent model that is nested in another class, such as `User::Base` in `user.rb`, or that is in another `app` directory.
- `context` warns about Ruby syntax errors in the parent models it reads to find the table.
- `routes --static --json` with a filter that matches nothing writes only the JSON error object to stderr. Warnings used to be printed before it as text, so the output could not be parsed.
- `model` and `context` list every module of `include A, B`. Only the first one used to be shown, and nothing if it was a framework module such as `Comparable`. Arguments such as `Registry.lookup(:a, :b)` are no longer cut off at the first space.
- `controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters` and `validators` list every module of `include A, B` too. Blocks, as in `include Module.new { ... }`, are left out as in `model`.
- `model` and `context` show a parent class written with a leading `::`, such as `::User`. `context` also uses it to find the table.
- `model` and `context` show the parent of the model itself when its file contains other classes. A nested class used to replace the parent or remove it.
- `routes --json` includes routes without a verb, which Rails prints for `match ... via: :all` and `mount`. They used to be left out.
- `routes` says that `rails routes` timed out instead of only `signal: killed`.
- `model` and `context` ignore a `self.table_name` in a nested class, also one from `Class.new`, in a block such as `Other.class_eval do`, or in another class of the same file. It used to replace the table of the model, or keep `context` from finding one. One in a block such as `Order.class_eval do` below the class is now found.
- `model`, `context`, `related` and `skeleton` find models by more plural names, such as `courses`, `houses`, `cases` and `movies`. `related` does so for file paths too, such as `houses_controller.rb` or `courses.yml`. If the built-in rules give no existing model, the singular that Rails uses is tried as well.
- With `--json`, a wrong number of arguments, as in `gem a b`, has the error code `invalid_argument`, as documented for wrong input. It used to be `internal`.
- `gem` and `gem NAME` fail with exit status 1 and the error code `parse_error` if `Gemfile.lock` has merge conflict markers. They used to leave out gems or show the version of the other branch without any message. `about` shows a warning and leaves out the versions from the lockfile, and shell completion offers no gem names.
- `routes --static` and `context` read blocks with braces, as in `resources(:posts) { resources :comments }`. The routes inside used to be missing without a warning.
- `routes --static` and `context` warn about options of `resources` that they do not model, such as `shallow: true` or `path_names:`, about dynamic values such as `only: ACTIONS`, and about `**options` and `&block`. They used to be ignored without a warning, and `path: PATH` gave the path `/PATH`. `only:` and `except:` are now both applied if a resource has both.

## [0.9.0] - 2026-12-23

This release adds two features: `context` shows everything about a model in one call, and `locales --missing` finds missing translations. It also fixes many cases where `model`, `schema` and `routes --static` left something out or showed it wrong. If you use `--json` in scripts, check the changed error codes for unknown tables and unmatched route filters.

### Added

- `context` shows a model's structure, table definition, static routes and related files in one call, for example `rails-kit context Order`. It reads files only and marks what is matched by name as inferred. `--only schema,routes` limits it to some sections.
- `locales --missing cs --against en` lists the keys that `en` has and `cs` lacks, and translations whose placeholders differ, such as `%{name}`. It allows for languages with different plural forms. With `--check` it exits with status 1 when it finds something, so it can run in CI. The `--json` error code for that is `check_failed`.

### Changed

- `skeleton` accepts plural model names such as `users` or `Admin::Dashboards`, like `model` and `related` already do.
- `schema --json` reports unknown tables with the error code `not_found`, as documented and like other lookups. It used to be `parse_error`.

### Fixed

- `schema` keeps tables with the same name in different PostgreSQL schemas apart when reading `structure.sql`. It used to show one table with the indexes and foreign keys of both. Such tables are now listed as `audit.users` and `public.users`, and asking for just `users` fails and names both.
- `schema` finds tables with quoted names such as `"odd-name"` in `structure.sql`. They used to be left out.
- `locales` no longer hangs on a scope with an unknown locale, such as `xx.foo`, when a locale file has a top-level name with a dot, such as `en.us`. Shell completion could hang the same way.
- `fixtures`, `locales` and `routes --static` return `[]` in `--json` output when there is nothing to list, like the other commands. They used to return `null`.
- `routes --static` reads every name in declarations such as `resources :cats, :dogs, only: :index`. It used to read only the first one and ignore the options, so some routes were missing and others were made up.
- `routes --static` applies the `module:` option of `resources` and `resource`, so `resources :widgets, module: "ui"` uses the controller `ui/widgets`. It used to be ignored.
- `routes --static` builds helper names like Rails for routes inside a singular `resource` and for member and collection routes with `as:`. `get :avatar` in `resource :profile` is now `avatar_profile`, not `profile_avatar`.
- `routes --static` gives a singular `resource :order` the controller `orders`, like Rails. It used to be `order`. Helper names keep the resource's name, so `resource :status` is `status` and not `statu`.
- `routes --static` uses the `plurals` from `.rails-kit.yml`. An invalid `.rails-kit.yml` is now an error there, as in most other commands.
- Words such as `information`, `media` and `species` are the same in the plural, and the plural of `quiz` is `quizzes`. This affects every lookup that derives one form from the other.
- `routes --json` reports a filter that matches nothing with the error code `not_found`, with and without `--static`. It used to be `internal`. If the `rails routes` output is not a routes table, the code is `parse_error`, with a filter too.
- `model` shows only the options of the association itself. Conditions in a scope, such as `-> { where(source: :web) }`, used to be shown as if they were options. Options written as `:dependent => :destroy` or placed after a scope that spans several lines are now shown too.
- `model` shows macros written with parentheses, such as `has_many(:entries, dependent: :destroy)`, on one line or several. They used to be left out without a warning.
- `model` shows long `delegate` declarations in full. They used to be cut at 80 characters, in `--json` output too, which could hide the target and options such as `allow_nil`.
- `skeleton` accepts namespaced model names such as `Admin::Dashboard` on Windows, where they used to fail with an invalid file name error.
- `skeleton` finds model names and single-level globs such as `'app/models/*.rb'` when `--root` is a relative path. They used to fail with a "file or directory not found" error.

## [0.8.0] - 2026-12-05

A small release: rails-kit now suggests the name you probably meant when a lookup fails, and the bundled agent skill learned how to audit the callers of an association.

### Added

- Not-found errors suggest close names. A lookup by name in `model`, `controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters`, `validators`, `concerns`, `gem`, `fixtures` or `schema` that finds nothing now ends with a hint such as `; did you mean 'admin/dashboard'?` when existing names are within a few edits (typos, transposed letters, or the right name in another namespace), up to three, nearest first. Concern suggestions keep a `model/` or `controller/` prefix when one was given, and `schema` with several unknown tables hints at each. Paths ending in `.rb` and names with nothing close get the same error as before, and the `--json` error code is still `not_found`.
- The bundled skill has a new section on auditing every caller of an association or method before changing it (for example, making a `belongs_to` optional). rails-kit can't trace callers itself: Ruby has no static types, so no tool that only reads files can tell `order.account` from `invoice.account`. The section gives an `rg` recipe instead (direct calls, symbol procs, eager loading, hash forms, dynamic calls, the foreign key, delegates), starting from `rails-kit model` and `rails-kit related`, and warns about `delegate` without `allow_nil: true`. Run `rails-kit skill install` again to pick it up.

### Changed

- Bumps wazero to v1.12.0. The compiled `prism.wasm` cache is kept per wazero version, so the first Prism-backed command after upgrading pays the one-time compile again (about 100 ms), and later runs are cached as before.

### Fixed

- The bundled skill's `model` example showed delegates as `name (to: :account)`; it now shows `delegate :name, to: :account`, which is what the command prints.

## [0.7.0] - 2026-11-14

### Added

- `rails-kit validators [name]` lists validators, or shows one validator's parent class, included concerns, class-level constants, other class-level DSL calls (surfaced as macros, e.g. `validates`), and methods. Three shapes exist in the wild, distinguished by the header line alone: an `ActiveModel::EachValidator` subclass overriding `validate_each`, an `ActiveModel::Validator` subclass overriding `validate`, and a plain class (or module) that includes `ActiveModel::Validations` and drives itself with `validates`. Like `helpers`, `decorators`, `formers`, and `presenters`, each method renders as its full parameter signature rather than a bare name -- for a validator that signature is what tells an `EachValidator` apart from a `Validator` at a glance. Unlike `presenters`, there is no separate Attributes section: `attr_reader`/`attr_accessor`/`attr_writer` fall through to macros, since attribute readers are rare in real validators. Constants get their own section, and that's usually where the actual rule lives -- a format regexp or an allowed-value list. `app/validators/concerns` is listed like any other validator file rather than skipped, since nothing owns that directory the way `app/controllers/concerns` is owned by the `concerns` command. Validators are deliberately not wired into `related`: validator files are named after the rule they enforce (`phone_validator`, `email_format_validator`), not after the model they run against, so there is no name-based link worth drawing. The detail view is AST-backed and single-file only.

### Changed

- `model` and `related` accept plural names. `rails-kit model users` used to fail with `model file not found for 'users'`, even though people (and agents) often type the table name and `fixtures` already accepted both forms. When no model has the exact name given, the last segment is singularized and tried again, so `users`, `Users`, `order_items` and `Admin::Dashboards` all resolve, using the same inflections as `fixtures`, including custom `plurals:` from `.rails-kit.yml`. A model whose own name is plural (`news`) still resolves to itself, and `.rb` paths are never rewritten.
- Prism-backed commands (`model`, `skeleton`, `routes --static`, and every domain reader's detail mode) start about 10x faster after the first run. The AOT-compiled `prism.wasm` is now kept in a wazero compilation cache under the user cache directory (`~/Library/Caches/rails-kit/wazero` on macOS, `~/.cache/rails-kit/wazero` on Linux), so `model user` on the fixture app drops from about 114 ms to 10 ms and `skeleton app` from 276 ms to 22 ms. The first run after installing (or after a wazero upgrade) still pays the compile and writes about 1.6 MB to the cache. If the cache directory can't be used, rails-kit runs uncached as before, and a damaged cache entry is deleted and rebuilt instead of making every Prism command fail. Bumps go-ruby-prism to v1.3.0, which adds the option this needs.

### Fixed

- `skeleton` now expands a quoted `**` glob across every directory level. Globs went through `filepath.Glob`, which treats `**` as a plain `*` that spans a single directory, so `rails-kit skeleton 'app/**/*.rb'` silently returned only the files at one depth (21 of 37 on the test fixture app) with nothing to say the list was incomplete. Patterns containing `**` are now matched with the same matcher `--exclude` already used.
- `skeleton` reports `file or directory not found` for a path that does not exist. The `.rb` extension check used to run first, so a mistyped directory such as `app/modelz` failed with the misleading `skeleton only supports Ruby files ending in .rb`.
- Explicit `.rb` path resolution (`controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters`, `validators`, `model`) no longer lets a traversing relative path escape the domain directory by way of its Rails-root-relative fallback -- e.g. `rails-kit --root <app> services ../models/user.rb` used to report `app/models/user.rb` as a service when run from outside the app, while an absolute path to that same file was correctly rejected; all three interpretations of an explicit path are now validated against the domain directory the same way, so the answer no longer depends on the caller's working directory. The containment check itself is also narrower now, comparing path components instead of a raw string prefix, so a legitimate subdirectory whose name happens to start with two dots (e.g. `app/jobs/..backup/`) is no longer rejected as an escape attempt.
- `routes`/`routes --refresh` no longer publish a cache for a run whose route sources changed while `bundle exec rails routes` was booting, and `routes --watch` no longer misses an edit made during its first render. Booting Rails takes seconds, so an edit to `config/routes.rb` or `config/routes/` landing in that window used to get a cache mtime newer than the edit, which `CacheValid` read as fresh -- the stale output then stuck until the file was touched again. `Cache`/`Refresh` now re-fingerprint the route sources after the run and skip the cache write (with a warning on stderr) if they moved, and `--watch`'s baseline fingerprint is now captured by the caller before its own initial render instead of inside `Watch`, so an edit during that render is no longer folded into the baseline and lost.
- `routes --watch` now cancels an in-flight `bundle exec rails routes` subprocess on Ctrl-C/SIGTERM instead of only stopping the poll loop. The watch signal context built in `RunE` was never threaded through: the render closure called `runRoutes` with the root command's context, which nothing cancels, so `Run`/`Refresh`/`Cache` and the `exec.CommandContext` child they start outlived the interrupt. The signal context is now passed explicitly into `runRoutes` and `runRoutesWatch`, so both the initial render and every polled reprint run under it and a signal now tears down the whole render path, subprocess included.
- `locales` explains a scope given without its locale prefix. `rails-kit locales views.users` used to fail with `scope 'views.users' not found (missing key 'views')`, which reads like the key is missing or the YAML is broken. It now says the first segment is not a locale and suggests the prefixed scopes that resolve (`did you mean 'en.views.users'?`), or lists the available locales if none do. The bundled skill now says that scopes start with the locale and that this error means a missing prefix, not a missing key.
- `locales` now normalizes non-string YAML keys (numbers, booleans, `null`, dates) to their string form before merging locale files. yaml.v3 decodes a mapping as `map[interface{}]interface{}` the moment even one key isn't a plain string -- an enum keyed by integer (`status: {0: draft, 1: published}`), an HTTP status page (`404:`), or a boolean label (`true: Yes`) all qualify -- and every consumer in the package only recognized `map[string]interface{}`. That mismatch meant a later file's version of such a subtree silently replaced the earlier one instead of merging, `locales en.status.404` failed with a misleading "key '404' is not a map", the subtree was invisible to scope listing, and it printed as a raw Go map instead of a tree. `--json` failed outright for some key types (booleans and `null`; integer keys happened to work) with `json: unsupported value: jsontext: object member name must be a string`.

## [0.6.0] - 2026-09-10

### Added

- `rails-kit helpers [name]` lists view helpers, or shows one helper's included concerns,
  class-level constants, and methods. Unlike the other readers, each method renders as its full
  parameter signature rather than a bare name -- a helper is an API surface consumed from views,
  so its parameters are the useful part. The detail view is AST-backed and single-file only.
- `rails-kit decorators [name]` lists decorators, or shows one decorator's parent class, included
  concerns, class-level constants, other class-level DSL calls (surfaced as macros, e.g.
  `delegate_all`), and methods. Like `helpers`, each method renders as its full parameter
  signature rather than a bare name. The reader targets the Draper gem convention but degrades
  gracefully for a custom decorator implementation. `app/decorators/concerns` is listed like any
  other decorator file rather than skipped, since nothing owns that directory the way
  `app/controllers/concerns` is owned by the `concerns` command. The detail view is AST-backed and
  single-file only.
- `rails-kit formers [name]` lists form objects, or shows one former's included concerns,
  class-level constants, attributes, validations, other class-level DSL calls (surfaced as
  macros, e.g. `delegate`), and methods. Attributes and validations get their own sections rather
  than being folded into macros, since they're the dominant signal in a former. A `with_options
  do ... end` block wrapping validations is expanded inline, rather than silently dropped. Like
  `helpers` and `decorators`, each method renders as its full parameter signature rather than a
  bare name. Former files follow two filename conventions across real apps (`_former.rb` and
  `_form.rb`) plus a handful of bare-named files, so both suffixes are tried before the name as
  given. `app/formers/concerns` is listed like any other former file rather than skipped, since
  nothing owns that directory the way `app/controllers/concerns` is owned by the `concerns`
  command. The detail view is AST-backed and single-file only.
- `rails-kit presenters [name]` lists presenters, or shows one presenter's parent class, included
  concerns, class-level constants, attributes, other class-level DSL calls (surfaced as macros,
  e.g. `delegate`), and methods. Attributes (`attr_accessor`/`attr_reader`/`attr_writer`) get
  their own section rather than being folded into macros -- a presenter's `attr_reader` line says
  what it wraps, which is the thing you actually want when you open one. Like `helpers`,
  `decorators`, and `formers`, each method renders as its full parameter signature rather than a
  bare name. `app/presenters/concerns` is listed like any other presenter file rather than
  skipped, since nothing owns that directory the way `app/controllers/concerns` is owned by the
  `concerns` command. `related` reports a `Presenter` category alongside `Decorator`. The detail
  view is AST-backed and single-file only.
- `related` gains five minitest categories -- `System test`, `Helper test`, `Job test`,
  `Mailer test`, and `Service test` -- closing the gap where a minitest-only app got
  meaningfully worse `related` coverage than an RSpec one. Each mirrors its existing RSpec
  counterpart's mechanism exactly: `System test` and `Helper test` walk `test/system` and
  `test/helpers` the same way `System spec`/`Helper spec` walk their `spec/` equivalents; `Job
  test` and `Mailer test` are exact-name lookups under `test/jobs`/`test/mailers`, like their spec
  counterparts; `Service test` uses the same segment-walk-plus-namespace-filter as `Service spec`.
  `test/integration` is deliberately not covered -- its files carry arbitrary flow names
  (`user_flows_test.rb`), not resource names, so a category for it would almost always be empty.
  Five new config fields back the new paths: `test_system_path` (`test/system`),
  `test_helpers_path` (`test/helpers`), `test_jobs_path` (`test/jobs`), `test_mailers_path`
  (`test/mailers`), and `test_services_path` (`test/services`).

### Changed

- `related` now searches a configurable `helpers_path` (default `app/helpers`) and reports a
  `Helper` category alongside the existing `Helper spec` one, so `rails-kit related user` finds
  `app/helpers/users_helper.rb` in addition to its spec.
- Retuned `skeleton`'s internal timeout for the pooled Prism parser introduced in v1.2.0: a hang
  or pathological file now fails within roughly 20 seconds worst case instead of up to 120
  seconds. No change to normal output; only how quickly a genuine hang is reported.
- `mailers`, `jobs`, and `services` now name the resolved absolute directory (rather than the
  configured relative path) in the "path ... not found"/"not a directory" error when their app
  directory is missing or not a directory, matching what `controllers` and `datagrids` already
  did. Only these error messages change; normal output is unaffected.

### Fixed

- `services` no longer discards a module's own methods in favor of a nested implementation class
  when both are present (e.g. `module Foo; def bar; end; class Helper; ...; end; end`). Previously
  the nested class's methods silently replaced the module's own, real API; now the module is
  recognized as the target and the nested class is skipped, not promoted, matching the existing
  rule against nested-class methods leaking into an outer summary. A module whose only content is
  the nested class (plus namespace-level constants) still descends into it unchanged.
- `controllers`, `mailers`, `jobs`, and `datagrids` no longer resolve to a class nested inside an
  unrelated content-bearing module when the file's real class is defined at top level (e.g. a
  leading `module Reportable; def x; end; class Internal; ...; end; end` followed by
  `class ReportsController < ApplicationController; ...; end` now correctly reports
  `ReportsController`, not `Internal`). A module whose only content is a nested class still
  resolves to that class unchanged, so a genuinely empty result never replaces an imperfect one.
  No output change was observed on any real application scanned during development.
- `controllers`, `mailers`, `jobs`, `services`, `datagrids`, and `helpers` no longer silently drop
  a dotted `include` such as `include Rails.application.routes.url_helpers` from their Concerns
  output. Prism parses a dotted chain as a `CallNode`, not a constant, so `IncludedConcern` was
  only ever recognizing a plain constant or constant-path include (`include Trackable`,
  `include ActionController::Cookies`) and silently returning nothing for anything else; it now
  falls back to the include argument's source text. Found while building `decorators`, where the
  gap is common (Draper decorators routinely `include Rails.application.routes.url_helpers` for
  URL helpers). No fixture under any of these readers' existing `testdata/` exercised a dotted
  include, so this fix caused no golden-file changes to any of them.
- `controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`,
  `presenters`, and `skeleton` no longer silently drop a `class << self` block: every def, call,
  and constant assignment inside one is now walked exactly as if it appeared directly in the
  surrounding class or module body, with each def reported as a class method just like
  `def self.foo`. Previously the whole block matched no case in the shared walker and vanished
  with no parse diagnostic, no stderr warning, and no exit code -- confirmed as real data loss
  against several real Rails codebases, including large swaths of a Rails core module's own
  public API. `skeleton` also gains a `singleton` marker on each method entry (rendered as a
  `self.`-prefixed name in human output), so `def self.foo` and a `class << self` def are now
  reported consistently and distinguishably from an instance method -- previously both forms were
  silently conflated as plain instance methods. A def, call, or constant nested inside an
  `if`/`unless`/`begin` remains out of scope, unchanged from before.
- `related` now accepts an `app/helpers/…` path as input, resolving it back to its model the same
  way it already resolves `spec/helpers/…_helper_spec.rb`. Previously the mapping only worked in
  the other direction (model to helper); `app/helpers/users_helper.rb` reported "unsupported
  related path" instead of resolving to `user`.
- `related test/helpers/users_helper_test.rb`, and the other four new minitest paths, no longer
  report "unsupported related path" -- they resolve to their owning model the same way their
  `spec/` counterparts already did.
- `NormalizeNameWithPrefixes`'s suffix-strip list checked `_test`/`_spec` before any
  `_helper_test`/`_helper_spec`/`_job_test`/etc. compound, so a bare name like
  `users_helper_test` truncated to `users_helper` instead of `users`. The list is now ordered
  longest-compound-first, matching the invariant it was supposed to have all along.

## [0.5.0] - 2026-08-04

### Added

- `rails-kit controllers [name]` lists controllers, or shows a structural summary of one: filters
  (`before_action`/`after_action`/`around_action` and their `skip_*` variants, with
  `only:`/`except:`/`if:`/`unless:`), `rescue_from` handlers, `helper_method`, `layout`,
  class-level `respond_to`, strong params (`params.require(...).permit(...)`), and public action
  methods. AST-backed by Prism, following the same single-process, no-Rails-boot shape as `model`
  and `concerns`. Single-file only: a controller's own declarations are shown, not ones inherited
  from `ApplicationController` or any other superclass — `parent_class` says where to look next.
  Recoverable Ruby syntax errors produce line-specific warnings on stderr, matching `model`.
- `rails-kit mailers [name]` lists mailers, or shows one mailer's defaults, layout, included
  concerns, regular and inline attachments, public action methods, and `parent_class`. The detail
  view is AST-backed and single-file only; inherited declarations are not expanded.
- `rails-kit jobs [name]` lists jobs, or shows one job's queue, `retry_on` and `discard_on`
  declarations (including retry options and handler blocks), included concerns, public methods,
  and `parent_class`. The detail view is AST-backed and single-file only.
- `rails-kit services [name]` lists service objects without assuming a filename suffix, or shows
  one class- or module-style service's constants, included modules, public instance methods,
  singleton methods, and optional `parent_class`. The detail view is AST-backed and single-file
  only.
- `rails-kit datagrids [name]` lists datagrids, or shows one grid's filters, columns, scope,
  decorator, macros, included concerns, methods, and `parent_class`. It understands the `datagrid`
  gem's DSL while still producing a useful structural summary for custom grid implementations.
  The detail view is AST-backed and single-file only.

### Changed

- Dynamic positional-argument completion now includes controller, mailer, job, service, and
  datagrid names for the five new domain readers.
- `concerns` now parses Ruby through the embedded Prism AST instead of a hand-rolled line scanner with heuristic block-depth tracking. The old depth tracker was demonstrably approximate: an adversarial-fixture audit reproduced all five suspected bug classes against the pre-change binary (a stray `end` not alone on its line, an endless method, `class << self` bodies landing in the wrong list, heredoc bodies scanned as code, and nested-module name truncation), and dogfooding against two real applications turned up two more of the same kind — an off-by-one at the close of a `class_methods` block, and a nested `class ... < StandardError` body's own methods leaking into the concern's method list — plus a distinct pre-`ActiveSupport::Concern` idiom (`def self.included(base); base.class_eval do ... end; end`) that the old scanner handled only by accident, alongside emitting a bogus `self` method for it; `Parse` now recognizes that idiom explicitly. Recoverable Ruby syntax errors return a partial result with line-specific warnings on stderr, matching `model`. Nested keyword modules (`module A; module B; ...; end; end`) now report only the outermost module's name (`A`, not `A::B`) — a deliberate, documented divergence rather than a fix. `concerns <name>` accepts the same ~100-150 ms Prism cold start as `model`/`routes --static`, guarded by the startup-budget test; the no-arg `concerns` list stays on the tight sub-ms budget since it never parses Ruby.
- `model` now parses Ruby through the embedded Prism AST instead of a hand-rolled regex line scanner. Its text and JSON output remain unchanged for valid files, verified byte-for-byte against the pre-change binary across the fixture contract and two real applications; recoverable Ruby syntax errors return partial results with line-specific warnings on stderr. Like `routes --static`, each fresh process pays the accepted ~100-150 ms Prism cold start, guarded by the startup-budget test.
- `routes --static` now parses `config/routes.rb` (and drawn files) through the Prism AST (`go-ruby-prism` v1.2.0) instead of the hand-rolled regex line scanner. The semantic resolution core is reused unchanged; only the front-end is replaced. Text and `--json` output are byte-identical, including every warning message and line number (all 67 `static_test.go` cases and both `routes_static*.golden` files pass unchanged), and the parser was dogfooded against two real applications (Application A and Application B) with byte-identical `routes --static` and `routes --static --json` output versus the pre-change binary. The trade-off is a one-time ~100-150 ms WASM-compile cold start paid on first parse per process (accepted in place of today's sub-ms startup, for an 8-17x per-parse throughput win); subsequent parses in the same process are fast. The `TestStartupBudget` guard now carries a separate, larger budget for `routes --static` to accommodate the accepted cold start, while `schema`/`about` keep the tight budget.
- Bumped `go-ruby-prism` from v1.1.0 to v1.2.0, which fixes the parser-reuse memory bug (reusing one parser across distinct files intermittently trapped with a WASM "out of bounds memory access" in `pm_options_free`) and introduces a pool of WASM instances per parser, with Prism upgraded to 1.9.0. `skeleton` now shares one pooled parser across a batch instead of creating a fresh parser per file, so the cold start is paid once per pool instance rather than once per file. Output is unchanged; large batches are dramatically faster (a 444-file `skeleton app/models` run measured 16.3s before and 0.35s after, ~46x, byte-identical output).

## [0.4.0] - 2026-08-02

### Added

- `windows/amd64` release artifact, backed by a `go test ./...` run on `windows-latest` in CI. Path-bearing output fields (`RelPath`, `Path`, etc.) are now forward-slash normalized on all platforms for consistent `--json` shape across Unix and Windows.
- `rails-kit routes --watch` polls `config/routes.rb` and `config/routes/` mtimes and reprints on change; composes with `--static`, patterns, and `--json`. `--watch-interval` controls the poll interval (default `1s`, minimum `100ms`). Clears the screen on a TTY; appends timestamped output otherwise. A render error is reported but does not stop watching.
- `--color=auto|always|never` persistent flag. `schema` and `model` accent DDL keywords/table names and class names/section labels/macro names respectively; `structure.sql` output is never colored. `auto` (the default) disables color when stdout isn't a terminal; `NO_COLOR` (any non-empty value) disables color even under `--color=always`; `--json` output is never colored regardless of `--color`.
- Dynamic shell completion is now offered for the positional arguments of `model`, `related`, `skeleton`, `schema`, `locales`, `concerns`, `fixtures`, and `gem` — model names, table names, gem and concern names, and locale keys (drilling down one dotted segment at a time for `locales`). Completion honors `--root` and `.rails-kit.yml` and degrades to no candidates outside a Rails root. No caching layer; every source is sub-millisecond.

### Changed

- **BREAKING:** `--json` output is now versioned and uniformly shaped. Every successful invocation wraps its payload in an envelope — `{ "schema_version": 1, "command": "...", "data": {...} }` — instead of writing the payload directly. Every failing `--json` invocation now writes a JSON error object to stderr (`{ "schema_version": 1, "command": "...", "error": { "code": "...", "message": "..." } }`) with exit code 1, instead of plain text. `data` is now always a JSON object; commands that previously returned a bare array or switched between an object and an array based on argument count now return a fixed object shape with the array under a named key. For example:

  ```jsonc
  // schema (list mode), before: ["users", "orders"]
  // after:
  { "schema_version": 1, "command": "schema", "data": { "tables": [ { "name": "users" }, { "name": "orders" } ] } }

  // schema users (extract mode), before: { "users": "create_table ..." }
  // after: same "tables" key and shape as list mode, just with "definition" populated
  { "schema_version": 1, "command": "schema", "data": { "tables": [ { "name": "users", "definition": "create_table \"users\" ..." } ] } }

  // skeleton app/models/user.rb, before: one bare object; skeleton 'app/**/*.rb', before: an array
  // after: always an array under "files", regardless of count
  { "schema_version": 1, "command": "skeleton", "data": { "files": [ { "path": "...", "rel_path": "app/models/user.rb", "...": "..." } ] } }
  ```

  `routes`, `fixtures` (list mode), `locales` (list mode), and `gem` (list mode) get the same array-under-a-named-key treatment (`routes`, `files`, `scopes`, `gems` respectively). See [`docs/json.md`](docs/json.md) for the full contract, the error-code vocabulary, and the versioning policy.
- `skeleton` now parses via the embedded Ruby Prism parser running in-process on the pure-Go `wazero` WASM runtime, instead of shelling out to a `ruby` subprocess. This removes rails-kit's hard Ruby dependency for that command. `routes` (non-static) and `about --runtime` still shell out where a booted Rails is genuinely needed. Trade-off: the binary grows ~6 MB (to ~10 MB) from the embedded Prism WASM module.
- `skeleton` over a directory now parses files concurrently, bounded by CPU count, instead of serially. Each file still gets its own Prism parser instance (required since go-ruby-prism's parser isn't safe to reuse), but the per-file cold start now overlaps across files instead of stacking up. Measured ~4x faster on batches of 8–500 files; output is byte-identical. `locales` similarly parallelizes reading and parsing locale files, with a smaller win since that work isn't cold-start dominated.

## [0.3.0] - 2026-07-25

### Added

- `about` summarizes application, environment, dependency, and database metadata without booting Rails. `--runtime` uses a bounded Rails runner for active values and gracefully retains the static report when the application cannot boot.
- `routes --static` parses `config/routes.rb` directly in pure Go, without booting Rails or shelling out to bundler. It understands `resources`/`resource`, `namespace`, `root`, and verb routes, including nesting and `only:`/`except:`. It's an approximation — no internal engine route expansion, callable route concerns, full constraint evaluation, or gem-drawn routes (Devise, etc.) — intended as a fast, offline fallback for when `bundle exec rails routes` can't boot or isn't worth the wait. When the normal `routes` command fails, the error now hints at `--static`.
- `skeleton` accepts multiple model names, Ruby paths, and glob patterns, validates and deduplicates them, and parses the resulting files in one Prism process. Single-file JSON remains an object; multi-file JSON is an ordered array.
- `skeleton` accepts recursive directory inputs with repeatable root-relative `--exclude` patterns, including `**` matching. Directory batches are capped at 500 unique Ruby files.
- `skill install|uninstall` supports Claude Code, Codex, or both through `--target claude|codex|all`. Codex installations use `.agents/skills` and include `agents/openai.yaml` metadata.

### Changed

- `routes --static` now uses Rails-style `:id` member parameters; supports scalar, array, `%i[...]`, and `%w[...]` action filters (including empty filters); models resource `path`, `controller`, `as`, and `param` options; infers symbolic verb routes, controllers, actions, and helper names; and understands module scopes. Constraints remain approximate and produce line-specific warnings without changing JSON stdout.
- `routes --static` recursively expands safe `draw` declarations from `config/routes`, preserves surrounding route context and declaration order, detects cycles, and reports warnings with the originating file and line.
- `routes --static` registers and expands static block-defined route concerns across drawn files, including multiple-name and inline resource forms, while warning on missing, cyclic, callable, or parameterized concerns.
- `routes --static` models literal string redirects, including hash-rocket declarations and optional numeric status codes, using Rails inspector-style endpoint text. Dynamic, callable, block, and option-hash redirects remain unsupported and produce source-specific warnings.
- `routes --static` models single-line `match` routes with static `via:` symbols, arrays, `%i[...]`, `%w[...]`, or `:all`, including Rails-style combined verb output. Missing, dynamic, or unsupported methods produce source-specific warnings.
- `routes --static` combines comma-continued verb and `match` declarations before parsing, preserving explicit endpoints, helpers, methods, redirects, constraints, and source-line warnings.
- `routes --static` models parenthesized namespaces and single-declaration inline namespace, member, and collection blocks. Executable or multi-statement inline blocks are skipped with source-specific warnings.
- Generated `resources` and `resource` routes now display each shared helper prefix only on its first enabled route, matching Rails inspector table and JSON output.
- `routes --static` models inline regex constraints for named path parameters and appends them to endpoint text in Rails inspector style. Unsupported or partially modeled constraints retain their routes and produce source-specific warnings.
- `routes --static` represents static constant engine and Rack mount points using hash-rocket or `at:` syntax, including scoped paths and Rails-style inferred helpers. Internal engine routes and dynamic mount declarations remain unexpanded.
- `routes --static` represents constant-qualified, zero-argument mount receivers without inventing helpers. Postfix-conditional mounts are retained with warnings because their runtime conditions are not evaluated.
- `routes --static` composes positional or option-based static scope paths, controller modules/defaults, and helper prefixes across nested routes, resources, concerns, and drawn files. Dynamic scopes are skipped with source-specific warnings.
- `routes --static` models static `controller` blocks as inherited default endpoint context across scopes, resources, concerns, and drawn files. Dynamic controller blocks are skipped with source-specific warnings.
- Routes cache and metadata files are written through same-directory temporary files and atomically renamed, preventing interrupted writes from publishing partial cache contents.
- Skill installation and removal are now global by default. Use `--local` for repository-scoped installation; the former `--global` flag remains as a deprecated compatibility alias.

## [0.2.0] - 2026-04-26

### Added

- `skeleton` command for compact Ruby AST summaries via Prism. It accepts a model name or Rails-root-relative Ruby path and reports class/module structure, constants, includes, macros, methods, and line numbers without loading Rails.
- `skeleton` retries Ruby through the user's interactive shell when the direct Ruby on `PATH` cannot load Prism, avoiding accidental fallback to system Ruby in version-manager projects.
- `schema` command now supports `db/structure.sql` (PostgreSQL DDL generated by `pg_dump`). Both formats are auto-detected by file extension. If `schema.rb` is not found, `structure.sql` is tried automatically. Rails internal tables (`schema_migrations`, `ar_internal_metadata`) are excluded from output.
- `concerns` command for listing and inspecting model/controller concerns. Lists all concerns from `app/models/concerns/` and `app/controllers/concerns/` grouped by type. With a concern name, shows the module name, methods, class methods, and whether `included do` or `class_methods do` blocks are present. Supports `--json` output and qualified names (`model/name`, `controller/name`) for disambiguation. Concern directories are configurable via `model_concerns_path` and `controller_concerns_path` in `.rails-kit.yml`.
- `gem` command for inspecting gems from `Gemfile.lock` — lists all gems with versions, or shows detail (source, URL, git metadata, dependencies) for a named gem. Configurable via `gemfile_lock_path` in `.rails-kit.yml`.
- `related` command now discovers job files (`app/jobs/*_job.rb`) and mailer files (`app/mailers/*_mailer.rb`). Configurable via `jobs_path` and `mailers_path` in `.rails-kit.yml`. Reverse lookup from job/mailer file paths is also supported.
- `related` command now discovers spec files in `spec/requests`, `spec/system`, `spec/helpers`, `spec/jobs`, `spec/mailers`, and `spec/services`. All six paths are configurable and support reverse lookup from file path inputs.

## [0.1.0] - 2026-03-20

### Added

- Initial CLI release of `rails-kit`.
- `schema` command for extracting table definitions from `db/schema.rb`.
- `routes` command for cached and filtered `rails routes` output.
- `related` command for finding files related to a model.
- `fixtures` command for summarizing fixture entries.
- `locales` command for browsing and extracting locale scopes and values.
- `model` command for compact model structure summaries.
- `completion` command for generating shell completion scripts.
- `version` command with build metadata output.
- Bundled `skill install|uninstall` support for the included Claude Code skill.
- GitHub release packaging for macOS and Linux on `amd64` and `arm64`.
- Completion subcommands for `bash`, `zsh`, and `fish`.

[Unreleased]: https://github.com/janstol/rails-kit/compare/v0.10.0...HEAD
[0.10.0]: https://github.com/janstol/rails-kit/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/janstol/rails-kit/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/janstol/rails-kit/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/janstol/rails-kit/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/janstol/rails-kit/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/janstol/rails-kit/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/janstol/rails-kit/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/janstol/rails-kit/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/janstol/rails-kit/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/janstol/rails-kit/releases/tag/v0.1.0
