# Static Routes

`rails-kit routes --static` parses route files directly in Go. It does not run Bundler, boot Rails, evaluate route conditions, or write the route cache. The only exception is [`--check`](#comparing-with-rails), which boots Rails to compare the result. Use it when Rails cannot boot or when a fast approximate answer is more useful than exact runtime output.

```sh
rails-kit routes --static
rails-kit routes users --static
rails-kit routes --static --locations
rails-kit routes --static --json
rails-kit routes --static --shadowed
rails-kit routes --static --check   # boots Rails
```

## Supported route DSL

The parser models:

- `resources`, `resource`, `namespace`, `scope`, `controller`, `member`, and `collection`
- `resources` and `resource` with literal `only:`, `except:`, `path:`, `controller:`, `as:`, `param:`, `concerns:` and `module:` options, and with a `do` or `{ }` block of any size
- `namespace` names as symbols or strings, with literal `path:`, `as:`, `module:` and `controller:` options
- `root` with a target, `controller:` and `action:`, a redirect, `as:` and `via:`
- standard verb routes, and `match` with static `via:` methods
- nesting, action filters, controller modules/defaults, helper prefixes, and custom member parameters
- recursive `draw` files and static block-defined route concerns. If a concern is defined differently in the branches of a condition, the routes of each definition are listed
- literal redirects with optional numeric status codes
- constant and constant-qualified zero-argument mount points
- inline regular expressions for path parameters, also globs such as `*path`, in `constraints: { id: /\d+/ }` or directly as `id: /\d+/`, on verb routes, `match` and `root`. They follow the target, such as `users#show {id: /\d+/}`
- single-declaration inline blocks of `namespace`, `member` and `collection`, and comma-continued verb declarations

Helper names follow Rails:

- A verb route without `as:` is named after its path, not after its target: `post "/login", to: "sessions#create"` is `login`. A path with a parameter, such as `/pages/:slug`, gives no name of its own.
- A name appears only on the first route that has it, also across drawn files and concerns. After `get "login"`, the prefix of `post "login"` is blank. Names from `as:`, `root` and `mount` are always shown.
- `root` is named `root` unless it has `as:`. Directly in a `resources :posts` block it is `posts_root`.
- If the singular and plural of a resource are the same, the collection name ends in `_index`: `resources :news` has `news_index` for `/news` and `news` for `/news/:id`.

A string path with several segments names its own controller, also inside `controller` and `namespace` blocks: `get "reports/daily"` goes to `reports#daily`.

Multiple `match` methods use combined verbs such as `GET|POST`; `via: :all` and mount entries have an empty verb.

A singular `resource :order` uses the plural controller `orders`, as in Rails. In a compound name, the last word decides: `resource :visited_person` uses `visited_people`. Plurals come from built-in rules and the `plurals` in [`.rails-kit.yml`](configuration.md), not from the app's own inflections. Rails leaves some words ending in "s" unchanged that rails-kit does not, such as `canvas` or `campus`. Add them if you use them, for example `canvas: canvas`.

The singular in helper names and nested parameters, such as `course` and `:course_id`, comes from the same `plurals` and then from the default rules of Rails. Some results look odd but are what Rails uses: `resources :canvases` gives `canvase` unless the app has its own inflection. In that case, add the word to `plurals`, for example `canvas: canvases`.

## Locations

`--locations` shows where each route is declared:

```text
Prefix       Verb  URI Pattern       Controller#Action  Location
root         GET   /                 home#index         config/routes.rb:2
admin_users  GET   /admin/users      admin/users#index  config/routes/admin.rb:1
admin_user   GET   /admin/users/:id  admin/users#show   config/routes/admin.rb:1
```

- All routes from one `resources` or `resource` call have the location of that call. Routes in its block have their own.
- A route from a drawn file shows the drawn file, not the `draw` line.
- A route from a concern shows the line in the `concern` block, not the line that uses the concern.

The table has only the first line of the declaration. With `--json` there is also the last one, see [JSON output](json.md#routes). Filters do not search the location, so `rails-kit routes admin --static --locations` does not match every route in `config/routes/admin.rb`.

## Comparing with Rails

`--check` shows where the static result differs from Rails, so you know whether you can rely on it for your app. Unlike the rest of `--static`, it needs an app that can boot: it runs `bundle exec rails routes` once, for up to 60 seconds. It neither reads nor writes the route cache.

```text
$ rails-kit routes --static --check
Only in Rails, missing from --static (2):
  GET   /users/sign_in  devise/sessions#new     new_user_session
  POST  /users/sign_in  devise/sessions#create  user_session

Different targets (1):
  GET /reports
    static: reports#index
    rails:  admin/reports#index

Different helpers (1):
  /blog
    static: blorgh_engine
    rails:  blorgh

Not compared: 26 routes added by Rails itself (Active Storage, Action Mailbox, Turbo).
```

By default, if nothing differs, it prints `Static routes match Rails (17 routes).` and exits with status 0. Differences exit with status 1, and so does every failure, for example when Rails does not boot. Use the [error code](json.md#error-codes) of `--json` to tell them apart: differences produce `check_failed`.

Use `rails-kit routes --static --strict` to exit 1 on Ruby syntax errors or unsupported route warnings while keeping the route list. Warnings from drawn files and concerns count even when patterns narrow the output. This option cannot run with `--watch`.

With `--strict --check`, the comparison still runs. Skipped lines in the Rails table also count as warnings. Differences, warnings or both produce one `check_failed` error and keep the comparison on stdout. Fatal errors such as a failed boot or an invalid filter take precedence and leave stdout empty.

- Verbs, paths, targets and helper names are compared. Different spellings of the same route are equal, such as `GET|POST` and two routes with one verb each, or `/(:locale)/books` and `(/:locale)/books`. `(.:format)` is ignored.
- Helper names are compared per path, because the row that shows the name can differ. A name that belongs to a missing route is not reported again.
- The order of routes is not compared, although Rails uses the first one that matches. Neither are constraints, defaults and the `format` option.
- For mounted engines, only the mount point is compared. If Rails prints a mounted app as an object, `#<...>`, only its verb and path are.
- Routes that Active Storage, Action Mailbox, Turbo and Sprockets add on their own are counted but are not differences. Routes from other gems, such as `devise_for`, are, because your route files declare them.
- Patterns limit the report to routes that match on either side. A pattern without any match is an error.
- Rails runs only one branch of a condition, but the static result has the routes of all of them. Routes of a branch that did not run are reported as only in `--static`, unless the other branch has the same ones.
- Rails runs in the current environment. Routes that exist only in `development` can differ with `RAILS_ENV=test`.
- Lines in the output of Rails that are not routes are skipped with a warning. A regular expression over several lines causes this and is harmless.

`--check` cannot be combined with `--locations`, `--watch`, `--refresh` or `--no-cache`.

## Hidden routes

Rails uses the first route that matches a request. `--shadowed` lists routes that are never reached because an earlier one takes their requests, without booting Rails:

```text
$ rails-kit routes --static --shadowed
Hidden routes (1):
  GET /users/new  users#new  config/routes.rb:3
    hidden by GET /users/:id  users#show  config/routes/users.rb:1

Possibly hidden (1):
  GET /status  status#show  config/routes.rb:7
    possibly hidden by GET /status  api/status#show  config/routes.rb:5 (condition)
```

If a route is certainly hidden, the exit status is 1. Possibly hidden routes alone exit with 0. Without findings, it prints `No hidden routes found (17 routes).` Patterns limit the report to findings where either route matches, and the number to routes that match.

Routes are compared in the order in which Rails registers them, across drawn files and concerns. **This is not the order of the table.** Rails registers the routes in a `resources` block first, then those of its concerns and then the resource's own ones, while the table lists the own ones first. A `get :search, on: :collection` in the block of `resources :users` is therefore not hidden by `/users/:id`, although it is listed after it.

The earlier route must match everything that the later one does. `/users/new` before `/users/:id` is normal and not reported. A route that is declared twice is reported, even with the same target. Each verb is a separate finding, and Rails prefers a route for `HEAD` even to an earlier one for `GET`.

A route is only possibly hidden for these reasons:

| Reason | Meaning |
|---|---|
| `condition` | The earlier route is in a condition or in a block such as `constraints` or `authenticate` that the later one is not in, or it checks the request, for example its subdomain |
| `mount` | The earlier route is a mounted app, which can pass the request on |
| `constraint` | The parameters have different constraints, or a constraint cannot be evaluated, such as `id: UUID_REGEX` |
| `partial` | Only some forms of the later path are hidden, for example `/books` but not `/en/books` for `(/:locale)/books`, or `/a` but not `/a.xml` if the formats differ |
| `unsupported_option` | An option such as `shallow:`, `path_names:` or `only: ACTIONS` can change one of the routes |

Some hidden routes are not found:

- those that `--static` does not list, such as routes from gems, and those hidden by them. See [Limitations](#limitations)
- those hidden by several earlier routes together, but by none of them alone
- those behind a different constraint that accepts the same values, such as `/\d+/` and `/[0-9]+/`
- routes whose path contains `#{...}` or has a very large number of optional segments

Two routes in the same `constraints` block count as having the same condition. If its object looks at path parameters, the result can be wrong.

`--shadowed` cannot be combined with `--check`, `--watch` or `--locations`. Locations are always shown.

## Limitations

Static output is an approximation, not a replacement for `rails routes`. The parser does not fully model:

- conditions. They are not evaluated, and the routes of all branches of `if`, `unless`, `case` and `A ? B : C` are listed. The same helper name can therefore appear once per branch, also through a concern that the branches define differently
- a concern that is used by several definitions of another one. Its routes are listed once for each of them, and `--shadowed` treats each as conditional, even if together they cover all branches. With many levels of such concerns the output grows quickly
- routes after `&&` or `||`, such as `admin? && get("stats")`, and inside `begin ... end`. They are left out without a warning
- routes drawn by gems
- internal engine or Rack application routes
- custom runtime `draw_paths` or `engine_name` values
- callable or parameterized concerns
- executable, dynamic, nested, or multi-statement inline blocks of `namespace`, `member` and `collection`
- other options of `resources` and `resource`, such as `shallow:`, `path_names:`, `constraints:` and `defaults:`. The routes are shown with a warning that names the options
- dynamic options of `resources` and `resource`, such as `only: ACTIONS`, `**options` or `&block`. They are ignored with a warning and the routes are shown
- options of `namespace` other than `path:`, `as:`, `module:` and `controller:`. The routes are shown with a warning
- dynamic names or options of `namespace`. The block is skipped with a warning
- multiline or dynamic scopes, controller blocks, mounts, or `match` declarations
- receiver calls with arguments
- dynamic, callable, block, or option-hash redirects
- request, object, block, resource-level, and other unsupported constraints
- constraints with a constant or computed value, such as `id: UUID_REGEX` or `id: /#{pattern}/`, and constraints on `format`. The routes are shown with a warning

Conditional mounts are retained with warnings because conditions are not evaluated. By default, unsupported or partially modeled DSL emits source-specific warnings on stderr while successfully parsed routes remain on stdout, including in JSON mode. Invalid, unreadable, unsafe, cyclic, or missing drawn files and concerns also produce warnings, and so do Ruby syntax errors, which can hide all routes after them.

With `--json`, the same warnings are also in the `warnings` array of the output, with their file and line. When a check fails, only the stdout report contains warnings and stderr contains one error object. See [JSON output](json.md#warnings).

To see what is missing or different in your app, use [`--check`](#comparing-with-rails), which boots Rails. Use runtime `rails-kit routes` when exact route output is required for CI, production audits, or behavior that depends on executable application code.
