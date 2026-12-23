# Static Routes

`rails-kit routes --static` parses route files directly in Go. It does not run Bundler, boot Rails, evaluate route conditions, or write the route cache. Use it when Rails cannot boot or when a fast approximate answer is more useful than exact runtime output.

```sh
rails-kit routes --static
rails-kit routes users --static
rails-kit routes --static --locations
rails-kit routes --static --json
```

## Supported route DSL

The parser models:

- `resources`, `resource`, `namespace`, `scope`, `controller`, `member`, and `collection`
- `root`, standard verb routes, and `match` with static `via:` methods
- nesting, action filters, controller modules/defaults, helper prefixes, and custom member parameters
- recursive `draw` files and static block-defined route concerns
- literal redirects with optional numeric status codes
- constant and constant-qualified zero-argument mount points
- inline regular-expression constraints for named path parameters
- single-declaration inline blocks and comma-continued verb declarations

Helper names follow Rails:

- A verb route without `as:` is named after its path, not after its target: `post "/login", to: "sessions#create"` is `login`. A path with a parameter, such as `/pages/:slug`, gives no name of its own.
- A name appears only on the first route that has it, also across drawn files and concerns. After `get "login"`, the prefix of `post "login"` is blank. Names from `as:`, `root` and `mount` are always shown.

Multiple `match` methods use combined verbs such as `GET|POST`; `via: :all` and mount entries have an empty verb.

A singular `resource :order` uses the plural controller `orders`, as in Rails. Plurals come from built-in rules and the `plurals` in [`.rails-kit.yml`](configuration.md), not from the app's own inflections. Rails leaves some words ending in "s" unchanged that rails-kit does not, such as `canvas` or `campus`. Add them if you use them, for example `canvas: canvas`.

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

## Limitations

Static output is an approximation, not a replacement for `rails routes`. The parser does not fully model:

- routes drawn by gems
- internal engine or Rack application routes
- custom runtime `draw_paths` or `engine_name` values
- callable or parameterized concerns
- executable, dynamic, nested, or multi-statement inline blocks
- multiline or dynamic scopes, controller blocks, mounts, or `match` declarations
- receiver calls with arguments
- dynamic, callable, block, or option-hash redirects
- request, object, block, resource-level, and other unsupported constraints

Conditional mounts are retained with warnings because conditions are not evaluated. Unsupported or partially modeled DSL emits source-specific warnings on stderr while successfully parsed routes remain on stdout, including in JSON mode. Invalid, unreadable, unsafe, cyclic, or missing drawn files and concerns also produce warnings, and so do Ruby syntax errors, which can hide all routes after them.

With `--json`, the same warnings are also in the `warnings` array of the output, with their file and line. See [JSON output](json.md#warnings).

Use runtime `rails-kit routes` when exact route output is required for CI, production audits, or behavior that depends on executable application code.
