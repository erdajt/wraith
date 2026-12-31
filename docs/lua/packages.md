# packages

wraith ships Shroud, a package manager written in lua from a separate repository. it loads local modules, installs pinned git checkouts, resolves dependencies and activates packages on commands, events or keys. it uses the same [public APIs](../plugins.md) available to your plugins.

startup installs the bundled Shroud revision into a verified local checkout before reading your configuration. it requires git and works offline. the [packages wraith ships](../plugins.md#packages-wraith-ships) are prepared the same way and declared ahead of yours. Shroud then reads your configuration and lock file. missing git plugins install automatically after the host is ready, up to four side by side, unless `install.missing = false`; updates require an explicit action. see [distribution maintenance](../distribution.md). packages run as trusted code with your user account's permissions; installing a package does not sandbox it.

## start with a local package

copy the contents of [this complete configuration](../examples/lua/packages/) into a separate wraith configuration directory. it contains:

```text
init.lua
lua/packages/init.lua
lua/packages/review.lua
packages/review/lua/review/init.lua
```

run `wraith --config-dir /absolute/path/to/that/directory`, then enter `/review`. the manager loads the local module and prepares a review prompt. the example is executed in the test suite, including unload and reload of its command.

its entry point is:

```lua
require("wraith.manager").setup({
  { import = "packages" },
})
```

`import` discovers and evaluates specification modules below `lua/`; return a specification or a list of specifications from each module. see [imports](#imports) for discovery and cache rules. relative local package directories resolve against the configuration directory, not the current project.

for a remote package, replace the local source with a repository you trust:

```lua
require("wraith.manager").setup({
  {
    url = "https://github.com/your-account/wraith-review.git",
    name = "review",
    main = "review",
    branch = "main",
    cmd = "review",
    opts = { prompt = "review the current changes" },
  },
})
```

this URL illustrates the format; it is not a published package. run `/shroud`, move to the package with vim motions, then press `i`; it installs at once. after installation, `/reload` creates a runtime using the installed revision. `/review` then activates it.

## specification

choose a repository or local directory. a repository declaration may also specify `dir` to use a local checkout:

| field | meaning |
| --- | --- |
| `"owner/repository"` or `repo = "owner/repository"` | GitHub repository shorthand |
| `"https://github.com/owner/repository"` or `"git@github.com:owner/repository.git"` | direct remote; also accepted in the first table position or `repo` |
| `"./packages/review"`, `"~/projects/review"` or `"/path/to/review"` | explicit local module root |
| `url = "..."` | HTTPS, SSH, SCP-style SSH, `file://` or an absolute local git repository path |
| `dir = "packages/review"` | local module root relative to the effective config directory; home expansion, absolute paths and explicit symlinks also work |

HTTP, remote helper protocols, embedded URL credentials, query strings, fragments and control characters are rejected. local directories are never installed, rewritten or deleted. a standalone local package cannot select or pin git revisions. a repository with a local override retains its declared revision settings but uses an unpinned local source operationally.

```lua
{ "owner/review", branch = "work", dir = "~/projects/review" }
```

this keeps the repository identity `review`, even if the directory has a different basename. remove `dir` to use the declared Git source again. `{ name = "review", dir = "..." }` and `{ "review", dir = "..." }` fragments can supply the override before or after the repository declaration. a positional local path cannot also specify `dir`.

normalized callback specifications expose `source`, `selector` and `pin` for the effective checkout, plus `declared_source`, `declared_selector` and `declared_pin` for the original intent. those declared fields do not enter the installation descriptor or lock file. changing an exposed source still requires `/reload`.

| field | default and behavior |
| --- | --- |
| `name` | lowercase source basename without `.git`; identity across fragments, at most 64 bytes, using lowercase letters, digits, `.`, `_` and `-`, starting with a letter or digit |
| `main` | explicit setup module; otherwise infer from the plugin's `lua/` entrypoints |
| `branch`, `tag`, `commit` | at most one; omitted means remote HEAD; commits require a full 40- or 64-digit hexadecimal object id |
| `pin` | `false`; keep the locked revision during update, except when an explicit commit selector changes |
| `dev` | select a development checkout; `false` suppresses development patterns |
| `dependencies` | package names or nested specifications; loaded before the dependent package |
| `enabled` | `true`, or a function receiving a copied specification and returning a boolean |
| `cond` | boolean or function receiving the initial merged specification; false skips activation and preserves existing dependency pins |
| `optional` | `false`; keep this contribution only when a surviving nonoptional declaration names the same plugin |
| `required` | `false`; send nothing to a model until this plugin is loaded, see [required packages](../plugins.md#required-packages) |
| `specs` | declarations owned by this fragment, without dependency edges or dependency-only loading defaults |
| `priority` | `50`; higher values start first, with declaration order breaking ties; dependencies still load before their parent |
| `lazy` | true for dependency-only declarations, `defaults.lazy = true`, or command, event or key triggers; explicit booleans override inference |
| `cmd` | one slash command name or a list of names that activate the package |
| `event` | exact lifecycle/custom names, inherited lists, a generator or `false` |
| `keys` | key specifications, described below |
| `build` | a function, a shell line or a list of arguments that runs after an install or a changed revision, see [package window](#package-window) |
| `init` | function receiving a copied specification; runs before activation, after missing startup sources become available |
| `opts` | nested maps merge across fragments; lists replace; a function mutates inherited options or returns their replacement |
| `opts_extend` | dotted option paths whose lists append from this declaration onward |
| `config` | function receiving `(spec, opts)`, or `true` for automatic setup; `false` skips configuration only when `opts` is absent |

`opts` or `config = true` requests automatic setup. the entry module must return a table with callable `setup`; missing setup is an error. `config = false` with options still requests setup, matching lazy.nvim. without options or a truthy config, activation exposes the runtime path without requiring a module. `main` and `opts_extend` alone do not request setup. `config = function(spec, opts) ... end` controls loading itself and may require a different module.

`init` and setup/config may return a cleanup function. automatic setup also calls `module.teardown()` when present; custom config does not gain an implicit module teardown. failed setup rejects activation and rolls back owned registrations, unlike lazy.nvim’s logged setup errors. lazy triggers remain available for retry. arbitrary file writes, module-cache changes and other external effects cannot be rolled back.

automatic setup selects its entrypoint from the installed plugin. an explicit `main` wins; otherwise one normalized name match or a sole candidate is required. normalization ignores case and separators, strips `wraith-`, `.wraith`, `.lua` and `-lua` affixes, and keeps digits. ambiguous or missing entrypoints require `main` or custom `config`. explicit names support legacy root files as well as `lua/` layout. inferred names use `lua/` only.

inferred entrypoints cannot fall back to global modules. explicit `main` may deliberately select a preload override. existing foreign cache values are rejected, and source changes after exposure require `/reload`. this binds automatic setup's entrypoint, not every submodule or custom config's require calls. callbacks keep the declared `main`; status reports `requested_main`, `selected_main`, `loaded_main`, `main_source_kind` and `main_source_path`. a synthetic preload is labeled separately from the installed checkout commit.

ordinary source failures may retry with the same binding; setup failures reuse the owned module. a source that changes its cache/preload and fails, or whose load times out, requires `/reload`. interrupted bookkeeping never silently adopts retained cache values. managed load errors name the file and line without a trace. package/cache/preload table replacement before manager loading is unsupported; later replacement is rejected. use `require` rather than calling private managed preload wrappers directly.

```lua
{
  dir = "packages/review",
  name = "review",
  main = "review",
  dependencies = { "notes" },
  keys = {
    { "<Space>r", "command.review", mode = "chat.normal", desc = "review changes" },
  },
  opts = function(_, opts)
    opts.prompt = "review the current changes"
  end,
}
```

key entries accept strings, positional `{sequence, action}` or named `{keys = sequence, action = action}` fields. `description` and `desc` are aliases. omitted `mode` means `n`, covering normal mode in prompt, conversation, output and plugin buffers, which a shell's normal mode is too. use explicit `chat.normal` to preserve the previous default. `i`, `v`/`x`, `o`, `c` and `t` select insert, visual, operator, command and terminal modes; mode lists expand and deduplicate aliases.

an omitted action loads the plugin, then uses its setup mapping or native input. strings are wraith action names, not native key sequences; functions receive the normal input context. `false` removes an inherited key/mode. an empty string or `<nop>` consumes the key without activation; configured startup init still runs. native input tables belong in setup's `keymap.set`.

`keys = false` clears inherited bindings; an empty static list preserves them. later canonical key/mode entries replace earlier entries, including within one fragment. `keys = function(plugin, keys)` receives copied metadata and inherited positional mappings. return nil to keep mutations, or a string/list to replace them; an empty returned list clears them. generators run once after structural graph validation, before init. options remain deferred until activation. metadata.lazy reflects explicit/default/non-key policy; final implicit lazy is inferred afterward. condition and development callbacks see the latest raw key layer.

shared keys activate all members in dependency order. stable package collection order selects the first fallback, including nil; later explicit actions do not replace a first nil. setup mappings override declared fallbacks. mixing no-op and activating declarations is an error. [Shroud's key reference](https://github.com/erdajt/shroud/blob/main/docs/keys.md) details modes, generators and ownership.

`event` accepts exact names, custom subject suffixes such as `"history.open scope/*"`, and descriptors such as `{ event = "history.open", pattern = "scope/{web,api}" }`. descriptor event and pattern fields can be lists. patterns use explicit `ctx.match`; an omitted subject never matches, while an empty subject can. native events reject patterns. see [pattern syntax](event-patterns.md).

`event = function(plugin, events)` receives copied metadata and canonical inherited entries: strings or `{ event = "name", pattern = "glob" }`. returning nil or false retains mutations; a string, descriptor or list replaces them, including an empty list to clear. static lists append unique exact names and event/pattern pairs; static `{}` preserves them. `event = false` clears entries and skips earlier event generators.

all raw layers still pass validation. generators run after structural graph checks and before key generators; excluded plugins do not run them.

event metadata starts with empty events/keys and lazy inference from explicit settings, defaults, dependency policy and commands. key generators see resolved events. condition and development callbacks see the latest raw event layer. aggregate event limits are checked before key generators. Neovim event names are not supported. see [Shroud's event reference](https://github.com/erdajt/shroud/blob/main/docs/events.md).

command triggers activate the package and replay that command with its original argument. the package must register the promised command. key triggers publish plugin mappings, then replay the original key once through the host mapping resolver. counts and pending operators remain intact. original session/input checks reject stale replay; callback chains retain the host depth limit. event triggers deliver the original event only to the newly activated packages' listeners. existing listeners do not receive a duplicate event. patterned activation runs asynchronously and retains original data, subject and candidate identities. selected identities are checked before, during and after activation; stale context or rejected delivery retains the occurrence for explicit retry. matcher errors and empty selections release work. `/shroud retry` reuses completed matches, and `/shroud cancel` releases pending matchers. these activation patterns do not filter a plugin’s later listeners. a package activated after startup also receives `ready` through its newly registered ready listeners.

manager `defaults.lazy` accepts a boolean and defaults to false. explicit package `lazy = false` requests startup even with global lazy loading, dependency status or triggers. `defaults.lazy = false` preserves ordinary dependency/trigger inference. gate callbacks see declared fields before this final inference.

a separate top-level declaration removes the dependency-only default. completed import replays do not add declarations or change that default. eager startup order is independent of lazy plugins’ priorities.

`lazy = true` without a trigger means explicit `manager.load(name)` activation. unloading removes activation and init owners and rearms shared lazy keys. command triggers return on explicit load or configuration reload. `unload_all` keeps manager key controls and fallback registrations; `/reload` replaces the runtime. unload dependents before their dependencies.

before any init function runs, the declarations are checked:

- unknown fields, conflicting sources or module identities, conflicting triggers, missing dependencies and dependency or import cycles are rejected.
- disabled packages are left out, and surviving dependency lists no longer name them. a dependency nobody declared still fails.
- there is no semver resolver, submodule installation or Neovim plugin compatibility.

## settings of a package

a package says in its setup what the user may choose. `wraith.settings.define` is behind `wraith.capabilities.package_settings`:

```lua
function M.setup(options)
  wraith.settings.define("width", {
    default = 0.5,
    given = options.width,
    description = "the width of the window, as a part of the screen",
  })
  wraith.settings.define("side", { default = "right", values = { "left", "right" } })
end

local width = wraith.config.get("packages.notes.width")
```

the setting is `packages.notes.width` in `config.yaml`, for the package `notes`: Shroud calls a package after its `name` or its repository, without `.wraith`, and gives other characters than letters, digits, `-` and `_` as `-`. a package loaded by hand gets the name with `wraith.plugins.load("mine.notes", options, { name = "notes" })`, or is called as its module when that has no dots. two loaded packages cannot have the same name: the second does not load, and `name` in its declaration gives it another. the user finds it in `/settings` once the package is loaded, with its `description` as help, and changes it with `/set packages.notes.width 0.6`.

| option | meaning |
| --- | --- |
| `default` | the value as long as nobody chose: text, a number, true, false or a list of them. others must be of the same kind |
| `values` | the values there are, offered as a list. a setting that is true or false has them already |
| `given` | what `init.lua` handed to the package, such as an entry of `opts` in Shroud. it wins over `config.yaml`, as other settings of `init.lua` do |
| `description` | what the setting does |
| `section` | the page of `/settings` that shows it among those of wraith: `model`, `execution`, `context`, `appearance`, `terminals` or `keys` |

a setting in a section is listed there by package and name, such as `notes · width`. one without a section, or with one this wraith does not know, is in `/settings.packages`. an older wraith refuses the option, so a package that also runs there asks first: `section = wraith.capabilities.settings_sections and "appearance" or nil`.

`wraith.config.setup` may set settings of packages beside others. in `init.lua` they may be of a package that loads later; in a callback the package has to be loaded.

a value in `config.yaml` that does not fit fails the setup of the package and is named in the error. a package that does not load at the start says so in one notice with its reason; several are named together, and the page of `/shroud` has the reason of each. values of a package that is not loaded are kept, also through `/bare`.

`wraith.config.set("packages.notes.width", 0.6)` changes the setting until the next start or `/reload`; with `{ save = true }` as third argument, in a callback, `config.yaml` keeps it. it works at any time, also while the assistant works. do not define a setting for something that has to end with the session. all packages together may define 256.

the event `config_changed` names in `ctx.data.changed` every setting that has another value than before, those of wraith itself too, such as `theme` or `packages.notes.width`. changed provider profiles are named `providers`. `ctx.data.chosen` names the settings of packages the user saved, also with the value they had. read the value with `wraith.config.get`.

## development checkouts

```lua
require("shroud").setup({
  { "owner/review.wraith", dev = true, opts = {} },
  { "owner/history.wraith", dev = false },
}, {
  dev = {
    path = "~/projects",
    patterns = { "owner/" },
    fallback = true,
  },
})
```

a string `dev.path` is a parent directory: the example selects `~/projects/review.wraith`. an explicit `name` changes the appended name. a function returns the full directory instead:

```lua
dev = {
  path = function(spec)
    return "~/work/" .. spec.name
  end,
}
```

defaults are `path = "~/projects"`, `patterns = {}` and `fallback = false`. patterns match literal substrings of the declared remote URL. an explicit `dev = false` disables matching; `dev = true` selects development without a match. an explicit `dir` takes precedence and skips the development callback and fallback check.

with `fallback = true`, a missing path, dangling symlink or nondirectory selects Git using the original revision and pin. valid directory symlinks are followed. permission errors, symlink loops and other filesystem failures stop configuration rather than triggering a fetch. with fallback disabled, the local path stays selected even when absent; loading reports the missing checkout. a directory disappearing after selection does not trigger a later fallback.

relative paths resolve against the configuration directory. `~` expands your home; shell variables are not expanded. paths are bounded to 4,096 bytes. patterns allow up to 64 nonempty strings, each at most 4,096 bytes. normalization performs no Git operation.

the path callback receives detached merged fields, including the declared URL and revision, `name`, `dev = true`, and the original dependency names. it runs once per surviving contribution revision. scope changes can require a new path; filtering dependency edges alone does not. final normalization reuses the selected path. each normalization allows at most 1,024 path callback calls, separately from the gate limit. development selection precedes `cond` and `enabled`, so an excluded package can still evaluate its path callback without loading or installing code.

gate snapshots show the selected local `dir` and resolved `dev` while retaining declared remote fields. normalized specifications and active status rows distinguish effective source/revision from `declared_source`, `declared_selector` and `declared_pin`. local activation never checks out a revision in your working tree. changing a path after its code has been exposed requires `/reload`.

## scoped specifications

```lua
{
  "owner/workspace.wraith",
  enabled = false,
  specs = {
    { "owner/history.wraith", optional = true, opts = { limit = 200 } },
  },
}
```

removing a parent removes its owned declarations and their contributions. an independently declared child survives with its remaining settings. `specs` does not make a child a dependency; use `dependencies` when activation order matters. scoped self-overrides are allowed. cached import replay never re-parents declarations or rescues a removed scope.

`optional = true` applies only while every surviving actual declaration is optional. a nonoptional source declaration, name-only override or full dependency declaration qualifies the plugin. a bare dependency reference does not. optional-only declarations can omit a source; surviving plugins must have one. declarations are collected before pruning, so trusted import code can run even when its parent is later excluded.

source conflicts and malformed declarations fail before pruning. final dependency, main and trigger conflicts are checked among survivors. exclusions cannot be bypassed by manual loading or installation: change the configuration and reload. package status reports `disabled`, `conditional`, `optional` or `scope`, with a `retained pin` only when an eligible existing lock entry remains. that pin does not claim an installed checkout or loaded code.

## imports

`{ import = "plugins" }` discovers the module file, directory `init.lua`, immediate `.lua` files and immediate child directories with `init.lua`, then loads them in module-name order. each must return exactly one table of specs. deeper directories need another import. see [module discovery](modules.md) for source precedence and limits.

```lua
require("shroud").setup({
  { import = "plugins" },
  { name = "local tools", import = function()
    return { { dir = "packages/review", opts = {} } }
  end },
})
```

function imports require a name. string imports can use an alias. `cond` and `enabled` accept booleans or zero-argument functions returning a boolean. false skips loading. completed import names skip repeated gates and reuse their top-level package contributions, preserving dependency edges for each caller. distinct names may evaluate the same file again, including overlapping directory and child imports, as in lazy.nvim.

imports load sources afresh and clear their own require-cache entries. conflicting names, recursive imports, ambiguous file/init sources and extra returns raise errors. each normalization allows 128 import identities and 256 source evaluations. arbitrary effects from trusted import code are not rolled back on failure.

an explicit package source can include `import`; its fragment is collected first. `name` also names that import. `cond` and `enabled` participate in both contexts. their import calls receive no arguments; their package calls receive a copied specification. manager defaults apply to packages, not import gates.

## conditional activation

```lua
require("shroud").setup({
  { "owner/review.wraith", cond = function()
    return os.getenv("WRAITH_REVIEW") == "1"
  end },
}, { defaults = { cond = true } })
```

an explicit `cond` overrides `defaults.cond`. conditions run once in declaration order, before disabled/optional pruning, with detached initial merged fields and original dependency names. false prevents the package's `enabled` callback and activation. that decision remains fixed if later pruning changes the plugin's contributions. malformed defaults fail before import code runs; unknown defaults are rejected.

a false condition keeps the pins that are there:

- those of the package and of every dependency it declares, including cycles that are later left out of the active graph. a conditional child removed with its parent keeps them too, even when the status labels the removal `scope`.
- scoped children are not dependencies unless something names them, and an unknown reference protects no other lock entry.
- packages that are active on their own keep their usual source and revision rules.
- a kept pin does not mean that its checkout can be used. nothing is removed by itself: `clean` removes what neither the lock nor this session names.

## repeated declarations

use a bare name to override a plugin declared elsewhere. the source may appear before or after the override:

```lua
require("shroud").setup({
  { "owner/review", opts = { window = { width = 80 }, sources = { "history" } } },
  { "review", opts_extend = { "sources" }, opts = { sources = { "commands" } } },
  { name = "review", opts = function(_, opts) opts.window.height = 24 end },
})
```

later scalar fields replace earlier values, including `false`; absent values remain inherited. dependencies and commands combine in first-seen order. event lists append unique exact names and event/pattern pairs; resets and generators follow the event rules above. key mappings replace the same normalized key and mode across fragments, including aliases within one fragment.

nested option maps merge; lists replace unless their dotted path is in `opts_extend`. its value is inherited by later fragments, not applied retroactively. `wraith.json.null` removes a map field. callbacks run on activation with detached arguments; returning a table replaces the options, while returning `nil` retains mutations. `enabled` runs during normalization, once per effective contribution and dependency revision. pruning can change that revision; unchanged predicates do not run again. callbacks receive detached merged fields and effective dependency names, without recursive `specs` declarations. normalization stops after 1,024 combined `cond` and `enabled` predicate calls.

the first surviving repository stays selected. remote `.git` suffix variants match, but different repositories or transports conflict. the last surviving `dir` overrides the checkout; removing its scope restores the previous directory or repository. a removed repository cannot supply metadata to a surviving local declaration. choose one revision selector across the merged plugin; unlike lazy.nvim, a later branch does not silently coexist with an earlier commit. merged selectors, trigger counts and option bounds are validated before evaluating gates for that revision. option recipes and callback results have a 4096-entry, depth-16 structural limit; declarations allow 256 fragments and 63 enabled plugins.

## package window

`/shroud` opens one window in the middle of the conversation; `:Shroud` is the same command. ordinary vim navigation, search, selection and yank apply. every key acts at once: there is no plan to review and no second dialog. closing the window does not cancel an installation.

| key | action |
| --- | --- |
| `S` | sync: install what is missing and update the rest |
| `i` | install the package under the cursor and its dependencies |
| `u` | update it |
| `s` | restore it to its locked revision |
| `b` | run its build again |
| `c` | clean: remove checkouts and builds nothing names any more |
| `l` / `d` | load / unload it |
| enter | unfold its source, path, revisions, build, load time and last error below its row; again folds them |
| `f` | ask for words and show only the packages whose name, state or source holds them |
| `p` | profile: the loaded packages by the time each took to load, slowest first |
| `o` | show the current operation and its bounded stderr excerpt in the same window; again returns to the packages |
| `t` | retry pending startup or queued actions |
| `x` | request cancellation |
| `r` | refresh status |
| `q`, escape | leave the log, the profile or a filter; otherwise close the window |

a package the release ships reads as `shipped`, with its remote as the source.

```lua
require("wraith.manager").setup({ { import = "packages" } }, {
  ui = {
    position = "below",
    keys = { refresh = "R", update = "U", log = "L", inspect = "<Enter>" },
  },
})
```

positions are `center`, the default, and the splits `right`, `left`, `above` and `below`. override any action by its name: `sync`, `install`, `update`, `restore`, `build`, `clean`, `load`, `unload`, `inspect`, `filter`, `profile`, `log`, `retry`, `cancel`, `refresh`, `close`. use `false` to disable a binding; active bindings cannot collide.

the same actions are arguments of the command: `/shroud sync`, `/shroud add OWNER/REPO`, `/shroud remove NAME`, `/shroud install [NAME]`, `/shroud update [NAME]`, `/shroud restore [NAME]`, `/shroud build [NAME]`, `/shroud clean`, `/shroud profile`, `/shroud filter [WORDS]`, `/shroud load NAME`, `/shroud unload NAME`, `/shroud retry` and `/shroud cancel`. without a name, install, update and restore take every enabled package and build takes every package that declares one.

`build` in a declaration is a function, a shell line or a list of arguments that runs after the package is installed or its revision changes. a checkout stays as git made it: a command starts in `builds/NAME/COMMIT` under the package root with `WRAITH_PACKAGE_DIR` and `WRAITH_BUILD_DIR` set, and `require("shroud").build_dir(NAME)` returns that directory once the build has finished. a failed build leaves the package installed and reads `not built` until it is run again. clean keeps the checkout the lock names for each declared package and the one the session started with, and removes the rest; it leaves the lock alone. to inspect a plan before applying it, use `plan` and `execute` from [lua](#plans-and-lua-control).

## automatic startup installation

`install.missing` defaults to `true`. missing git sources install after the host is ready; local sources are never downloaded. set `{ install = { missing = false } }` in setup options for explicit installation. the setting is validated and copied before imports run.

startup validates selected dependencies and lock intent before reserving resources. blocked paths, missing local sources or conflicting source, selector and pin pause initialization. once all sources are available, init runs one remaining package per callback, then eager packages activate in priority order. accepted initialization survives later failures. synchronous imports can initialize available plugins, including imports from their own init callbacks.

`/shroud add OWNER/REPO`, or a url, adds a package without a line in `init.lua`: `config.yaml` keeps the source as `packages.shroud.added`, and a reload installs the package and sets it up without options. `/shroud remove NAME` takes it away again; its checkout stays until packages are cleaned. where an added package cannot join your configuration, the added ones are left out and a notice says why. a package can do the same from a callback with `require("shroud").add("OWNER/REPO")` and `wraith.action("command.reload")`. an eager package with a `priority` of `1000` or more starts while `init.lua` runs, before the first frame.

a package with a folder `colors` brings [themes](../themes.md#share-a-theme) and needs nothing but its name: `{ "someone/dusk.wraith" }`. Shroud tells wraith of the folder with `wraith.theme.path`, before the first frame and after an installation. one that has nothing else is not started, and `/shroud` shows it as `installed`.

early commands, keys, events and explicit loads can wait for startup, up to 16 retained actions. replay preserves arguments and checks lifecycle identity; input-bound actions also check session and target. truncated arguments and oversized contexts are rejected. failed or rejected actions remain pending for `/shroud retry`; duplicate accepted actions are not replayed.

a package that cannot be installed does not hold back the others that are missing: they are installed without it and without what depends on it. `/shroud retry` reconciles current disk state before fetching again. `/shroud cancel` cancels the current operation and discards queued actions while retaining installed files and accepted initialization. late completion cannot replay cancelled actions. explicit install, update, restore and per-package unload require startup to finish or be cancelled first. the package view shows pending startup; `t` retries it and `x` cancels it. `.status().starting` reports the startup barrier; `.status().pending_actions` counts retained actions, including rejected replay after startup finishes and ordinary patterned event receipts. patterned occurrences wait for both matching and startup; failure cleanup does not wait for successful startup.

receipts last only for the current runtime. reload discards them. arbitrary plugin side effects and poisoned module caches cannot be rolled back by this mechanism. dynamic specification re-evaluation after installation is not implemented.

## plans and lua control

```lua
local manager = require("wraith.manager")

wraith.commands.create("packages.review-update", function()
  local plan = manager.plan("update", { "review" })
  wraith.ui.select({ "apply", "cancel" }, { title = "update review and its dependencies" }, function(ctx)
    if not ctx.data.cancelled and ctx.data.index == 1 then
      manager.execute(plan.id)
    end
  end)
end)
```

| method | result |
| --- | --- |
| `setup(specs, options)` | configure once and return the manager module |
| `status()` | detached `{packages, operation}`; operation is absent before the first operation |
| `plan(action, names)` | `{id, summary}` without filesystem mutation or network access |
| `execute(plan_id)` | start the frozen plan and return an operation id |
| `install(names)`, `update(names)`, `restore(names)` | plan and execute; names may be one string, a list or omitted for the enabled graph |
| `cancel(id)` | request cancellation; omitted id means current; false when already terminal |
| `load(name)`, `unload(name)`, `unload_all()` | change active package owners |
| `open()` | open or focus the package view |
| `recover()` | inspect bounded leftover names without modifying them |

`plan` accepts a list of names or no list. its summary contains `action`, `packages` and `pruned`. package rows describe source, selector, pin, prior revision and either a known commit or a revision to resolve. dependencies are included. mutating the summary does not change the private executable plan. the oldest plan expires after 16 retained plans; a plan is consumed once execution starts.

| action | revision selection |
| --- | --- |
| install | reuse the locked commit when the selector is unchanged; use update to change a selector |
| update | resolve unpinned refs; preserve pinned commits unless an explicit commit selector changes |
| restore | fetch exact locked commits; preserve the lock bytes, selector and pin metadata |

install and update reconcile the lock against the enabled graph. removed, optional-only and scope-removed packages lose their git lock entries unless a false condition protects them. newly local packages always lose previous git pins; their files remain. explicitly disabled nonoptional packages retain existing pins without installing or fetching them. false conditions also preserve the original declared dependency closure, including optional roots, without turning those packages into install targets. retention never creates a missing lock entry. active unselected git entries remain. the plan lists every pruned name. restore does not prune or rewrite the lock. changing a git source under the same package name is rejected; use a separate identity or deliberately reconcile the old entry first.

## storage and credentials

```lua
require("wraith.manager").setup({ { import = "packages" } }, {
  storage = {
    root = wraith.paths.stdpath("data") .. "/packages",
    lockfile = wraith.paths.stdpath("config") .. "/wraith-lock.json",
    timeout_ms = 300000,
    lock_timeout_ms = 5000,
    git_env = { GIT_SSH_COMMAND = "ssh -o BatchMode=yes" },
  },
})
```

these are the default paths and timeouts. `root` and `lockfile` must be absolute paths without control characters, `;` or `?`. the lock file's parent must already exist and be readable. setup does not create configuration ancestry. effective data/config paths honor the CLI and XDG settings described in [module paths](../plugins.md#module-paths).

`timeout_ms` is a per-process timeout from 1 to 86,400,000 milliseconds. it is not a deadline for the entire dependency graph. `lock_timeout_ms` ranges from 1 to 300,000 milliseconds. unknown options fail validation.

`git_env` accepts only `GIT_ASKPASS`, `GIT_SSH`, `GIT_SSH_COMMAND` and `SSH_ASKPASS`. authentication helpers are trusted programs. credentials are not stored in the lock. git receives a controlled environment, including selected SSH-agent, proxy and certificate settings; interactive terminal prompts, inherited global/system git configuration, hooks, fsmonitor and recursive submodules are disabled. commands outside an owned checkout do not discover the project's git configuration.

explicit mutations require git, `flock`, `/bin/sh`, `cmp`, `mv` and `mktemp`. missing tools are reported before staging writes. wraith does not install them automatically.

## publication and cancellation

checkouts live at `root/objects/NAME/COMMIT`. each completed checkout is immutable to the manager. reuse verifies its source, exact commit and cleanliness, including untracked and ignored files. dirty or mismatched copies cause an error; there is no reset or clean step that discards your changes.

all requested packages are prepared before publication. an install goes on without those that cannot be fetched and names them in `failures`; an update or restore needs all of them. a fixed child process holds `flock` while comparing the original lock bytes and atomically renaming the candidate lock. a concurrent update produces a conflict instead of overwriting its graph. the guard inode is retained between operations. restore performs the same final comparison without rewriting the lock.

the lock selects the graph in one atomic rename:

- other programs see the old graph or the new one, never a mixture. a power loss can still lose the newest.
- old checkouts stay for running runtimes and for looking back until you `clean`.
- an installed update takes effect in a fresh runtime after `/reload`: a module that was handed out cannot change its source or commit inside the same VM.

canceling stops managed work and waits for process reaping before deciding its outcome. if publication already won, status remains `installed`. if its outcome cannot be proved, status is `uncertain`; inspect the lock and recovery report before creating another plan. there is no automatic retry of an uncertain publication.

after confirmed publication, cleanup removes only that operation's private staging directory and baseline, plus the unused restore candidate. cleanup errors or cancellation preserve the installed generation and add `cleanup_warning`. an operation that fails or is cancelled before publication removes its private files too, and every cleanup takes the ones along that a killed operation left more than a day ago. conflict and uncertain publication preserve private artifacts for inspection. cleanup never deletes immutable objects or the lock guard.

## status and recovery

package rows include source, selected path, installed commit, loaded commit, `loaded`, `managed`, `pin` and `restart_required`. `installed` means the selected directory exists; it is not a fresh integrity check. mutation and reuse perform git verification.

operation status includes `id`, `state`, `phase`, optional package `name`, `message`, `error`, `generation`, `restart_required` names and `cleanup_warning`. active phases describe preparation, fetching, verification, publication and cleanup. terminal states are `installed`, `failed`, `cancelled`, `conflict` and `uncertain`. the stderr excerpt is capped at 8 kib; the view displays at most 256 lines and marks truncation.

`recover()` returns `root`, `lock_directory`, `staging`, `publication`, `truncated` and `errors`. it scans at most 1,024 entries in each directory. publication results contain candidate and baseline names, not lock contents. this is an inspection report, not proof that an artifact is unused. it never deletes files, breaks locks or guesses whether another process is alive.

completed resource receipts stay tracked until the host accepts their release. a rejected callback can be reconciled by a later status check. if 16 completed operations still await accepted cleanup, a new operation fails before consuming its plan; accept cleanup and retry. committed installation status is preserved through this reconciliation.

## limits and boundaries

at most 63 enabled specifications, including dependencies, fit the manager graph. each uses separate init and activation owners; an explicit key fallback adds one shared owner. together with the manager and other manually loaded plugins they must fit the host's 128-plugin limit. normalization allows 256 declarations, depth 16 and 1,024 walked entries. each command list, static event list and static key list allows 64 entries. event and key recipes allow 256 layers; generated/inherited lists and expanded key mappings allow 512. event list limits count raw names before deduplication. shared keys allow 512 unique key/mode groups. trigger and fallback callbacks consume separate slots in the host callback budget, so not every 512-group graph fits. rejected registration rolls back the candidate. lock files are limited to 1 mib.

one installation operation runs at a time in each manager. independent processes serialize publication through the same guard. lua callbacks retain the [runtime deadlines](../plugins.md#runtime-boundaries); git and filesystem work use [managed resources](services.md#resource-lifecycle). plugins can bypass these APIs through trusted Lua libraries, so this is a lifecycle boundary, not a security boundary.

see [plugin authoring](../plugins.md#events-and-plugin-lifecycle), [editor completion](editor.md), [buffer APIs](surfaces.md) and [tested extension examples](examples.md) for the modules installed by this manager.
