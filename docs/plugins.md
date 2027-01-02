# lua configuration and plugins

wraith embeds gopher-lua and exposes API version 2. `init.lua` is real lua 5.1-style code, with functions, loops, tables, closures and local modules. luaJIT and neovim's `vim` module are not included.

[service APIs](lua/services.md) cover JSON, filesystem operations, HTTP, timers and managed resource lifetimes. [surface APIs](lua/surfaces.md) cover shared buffers, floating and tiled views, presentation regions and modal dialogs. [workspace APIs](lua/workspace.md) page conversations, jobs and local output. [package manager](lua/packages.md) installs locked git revisions and loads modular local configurations. [editor completion](lua/editor.md) documents the LuaLS definitions. [example packages](lua/examples.md) compose these APIs into task selectors, history, Git views and native command policies.

## start

configuration loads in this order:

1. built-in defaults
2. `~/.config/wraith/config.yaml`
3. `~/.config/wraith/init.lua`
4. command-line provider, model and theme overrides

resuming a session restores its provider and model unless the corresponding CLI override is supplied. `$XDG_CONFIG_HOME` and `--config-dir` change the configuration root. demo and snapshot modes do not load plugins.

`wraith.paths.stdpath("data")` and `stdpath("cache")` follow `--data-dir` and `--cache-dir`, including after `/reload`. without overrides they use the XDG locations.

## packages wraith ships

wraith stays a small core. its own extensions are ordinary packages in their own repositories, pinned by each release and loaded through [Shroud](lua/packages.md) like anything you install. the release ships eleven: `erdajt/approval.wraith`, which decides [what runs and what you are asked about](execution.md#modes), `erdajt/command.wraith`, the tool with which the assistant [runs commands](execution.md#background-jobs-and-history), `erdajt/agents.wraith`, described under [agents](execution.md#agents), `erdajt/rift.wraith`, the [shells](terminals.md) and their normal mode, `erdajt/tasks.wraith`, which draws [what is running](execution.md#what-is-running) above the prompt, opens the page of jobs and gives the assistant the tools that [read and stop a job](execution.md#reading-and-stopping-a-job) and keeps its [task list](execution.md#the-task-list), `erdajt/statusline.wraith`, the [status line](usage.md#the-status-line) below the prompt, `erdajt/rune.wraith`, the [`/blocks` command](execution.md) over the commands the assistant suggests, `erdajt/quill.wraith`, the tools with which the assistant [reads and changes files](execution.md#changes-to-files), `erdajt/veil.wraith`, which keeps your [private variables](private-variables.md), `erdajt/skills.wraith`, with which the assistant loads [skills](skills.md), and `erdajt/themes.wraith`, the [`/theme` page](themes.md). the themes themselves are no part of the release: the [first configuration](configuration.md#the-first-configuration) lists the packages that bring them.

Shroud declares each shipped package ahead of your own declarations. when `init.lua` does not load the manager, wraith sets it up with the shipped packages alone, so they work with no configuration. configure or disable one by its repository:

```lua
require("shroud").setup({
	{ "erdajt/agents.wraith", enabled = false },
})
```

shipped packages are verified local checkouts that work offline; Shroud never installs, updates or locks them unless you ask it to follow one: `require("shroud").setup({}, { shipped = { follow = { "agents" } } })` declares that package by its remote alone, so it is installed, locked and updated like any other and needs the network the first time. Shroud itself always comes from the commit the release pins. they activate once the workspace is ready, so their tools and commands appear a moment after startup, and typing meanwhile does not undo that. a shipped package that cannot be prepared, cannot join your declarations or fails to start is named in a startup notice and the rest of your configuration loads without it. `approval` is required: while it is missing or broken nothing is sent to a model. with `enabled = false` it is off, and then every command, change and tool call of the assistant runs without a question unless a [gate](lua/extensions.md#gates) of yours refuses it. a name your configuration registered first stays yours: `agents` registers nothing when one of its names is taken.

`wraith.plugins.official()`, behind `wraith.capabilities.plugins_official`, lists the shipped packages for a manager: `name`, `source`, `directory`, `module` and `required`. wraith sets the manager up only when `init.lua` has not required it; a configuration that requires it must call `setup` itself.

### required packages

`wraith.plugins.required(list)`, behind `wraith.capabilities.plugins_required`, is how a manager says what has to be loaded before anything is sent to a model. each entry has the `name` the user reads and what became of the package:

```lua
wraith.plugins.required({
  { name = "approval", plugin = "veil" },            -- its name in plugins.list() when it is loaded
  { name = "notes", problem = "no such directory" }, -- could not be loaded
  { name = "search", disabled = true },              -- the user turned it off by name
  { name = "maps", plugin = "maps", installing = true },
})
```

wraith looks at its own record of `plugin` after every change, so a required package that is unloaded later stops sending too. sending goes on by itself once every entry is loaded or disabled. the last call holds, and the list goes with the package that made it: call it again when a problem, an installation or a choice of the user changed. `/reload` takes a configuration that waits for an installation, and refuses one whose required package is broken while the running configuration is whole.

a configuration whose manager is not set up has no packages, and `/reload` refuses it while the running configuration has them. a manager of your own takes the place of Shroud by calling `wraith.plugins.required`, with an empty list when nothing is waited for; `package.loaded["wraith.manager"] = {}` in `init.lua` keeps wraith from setting Shroud up beside it.

at the start there is nothing to fall back to. when the manager is not set up then, or `init.lua` cannot be loaded at all, nothing is sent to a model: no prompt, title, compaction or check. a prompt stays in the draft, and the status line says what is wrong. fix it and `:reload`, or [go on without packages](#going-on-without-packages). when that begins in the middle of a turn, the turn waits where it is: no check is asked, no tool or command starts, and it goes on by itself once something may be sent again.

```lua
assert(wraith.api_version == 2)

wraith.config.setup({
  appearance = { background = "inherit" },
  key_timeout = 500,
})

for _, mode in ipairs({ "chat.normal", "chat.visual" }) do
  wraith.keymap.set(mode, "<C-h>", "window.left")
  wraith.keymap.set(mode, "<C-j>", "window.down")
  wraith.keymap.set(mode, "<C-k>", "window.up")
  wraith.keymap.set(mode, "<C-l>", "window.right")
end
```

`ctrl+w s` and `ctrl+w v` already split the conversation horizontally and vertically. every view keeps its own cursor, scroll, search and selection in the same conversation.

copy the [complete example](examples/lua/init.lua) to your configuration root and [its plugin](examples/lua/plugins/review.lua) to `plugins/review.lua` below that root. `/review.draft this package` prepares a prompt. `/review.layout` splits the view. the example is loaded and exercised by the unit tests.

## reload and persistence

`/reload` reads YAML and Lua into a fresh candidate. syntax errors, invalid settings, conflicting bindings and unknown actions other than commands leave the current runtime active. errors include the Lua source and line when supplied by the interpreter. a startup failure falls back to YAML and displays the error.

successful reload installs the candidate, clears pending key sequences, cancels old callbacks and closes the old VM. commands, mappings and subscriptions are replaced. a reload is discarded if focus, draft or settings change while it loads. finish a model operation or dialog before reloading; while an agent works the notice names it, and `/cancel` ends it.

`/set` and settings pickers save explicit changes to YAML. they do not copy unrelated Lua-only values, callback ids or credentials into it. the config editor opens the YAML source. settings marked `init.lua on reload` will be overridden again when Lua next loads. change those values in `init.lua` for a lasting result. a setting that depends on a Lua-only provider may require editing Lua instead of saving an incomplete YAML configuration.

runtime `wraith.config` updates are temporary. `/reload` restores the saved YAML and Lua layers. it does not preserve one-time CLI overrides.

### going on without packages

`/bare` goes on with yaml alone. it runs no `init.lua` and loads no package, so it works when one of them is what is broken. it asks first, since open shells end with their packages, and keeps the draft. while the conversation on screen is being answered it asks and then waits for the reply. while another one works it asks nothing and names it: `/cancel` ends that first. it is not remembered: `/reload` or the next start loads everything again.

the conversation keeps its provider and model when `config.yaml` knows the provider. one that only lua defines is gone meanwhile: the question names the provider and model the conversation goes on with, or says that its own is unavailable until `/reload`. without packages there are no [private variables](private-variables.md) either: no value is filled in, a prompt such as `TOKEN=secret` is sent, and in a wraith started anew nothing is hidden. what was hidden before stays hidden until wraith exits. a command of your own named `bare` has to be registered with `replace`.

## settings and themes

| API | behavior |
| --- | --- |
| `wraith.config.get()` | detached table containing effective settings |
| `wraith.config.get("appearance.background")` | one existing setting |
| `wraith.config.set(path, value)` | replace an existing setting after validation |
| `wraith.config.setup(table)` | merge named settings atomically; preserve omitted object fields |
| `wraith.theme.register(name, palette)` | add a palette, or replace the one of that name; a package leaves a palette of `config.yaml` as it is |
| `wraith.theme.use(name, options)` | choose a theme, `""` for none; `{ save = true }` keeps it in `config.yaml` |
| `wraith.theme.path(directory, options)` | add a folder of themes, one `NAME.lua` each; `{ from = "dusk" }` says who brings them |
| `wraith.theme.list()` | the `name` of every theme there is, and `from` where a folder has it |
| `wraith.theme.get(name)` | the palette of one, or `nil` and why it cannot be read |
| `wraith.getenv(name)` | read a process environment variable; return `nil` when absent |

arrays replace their previous values; `{}` clears an existing array. unknown fields, invalid colors and invalid numeric values fail validation. `config.setup` can add profiles and palettes through their containing maps. `config.set` requires an existing path, except for a sequence under `bindings`.

```lua
wraith.config.setup({ clipboard = {} })
wraith.config.set("providers.openai.api_key", wraith.getenv("OPENAI_API_KEY") or "")
wraith.theme.register("night", {
  bg = "#151b22", fg = "#d8dee9", muted = "#8692a6",
  accent = "#8fbcbb", second = "#b48ead", border = "#394454",
  warn = "#ebcb8b",
})
wraith.theme.use("night")
```

optional palette fields are `user_bg`, `variable`, `hint_quit`, `hint_refresh` and `hint_cancel`. colors are `#rrggbb`, or `default` or `"0"` to `"15"` for the terminal's own. [theme settings](themes.md) cover inherited backgrounds.

with `wraith.capabilities.themes` both calls work at any time, also from a callback while the assistant works or a page is open, and are drawn at once. they need no `wraith.schedule`, and a callback that only does this and notifies is never dropped as outdated. `wraith.config.get("themes")` holds every palette by its name, those of `config.yaml` and of `theme.register` alike, and `wraith.config.get("theme")` the chosen name, which may be one that nobody has registered yet. the event `config_changed` names `theme`, and a palette as `themes.night`.

a theme can also be a file that returns its palette, in `colors` beside `init.lua`, or in a folder given to `wraith.theme.path`; `wraith.capabilities.theme_paths` says that this is understood. Shroud gives it the folder `colors` of each package. the name of the file is the name of the theme:

```lua
-- colors/night.lua
return {
  bg = "#151b22", fg = "#d8dee9", muted = "#8692a6",
  accent = "#8fbcbb", second = "#b48ead", border = "#394454",
  warn = "#ebcb8b",
}
```

only the names are read when a folder is added. the file is run when the theme is chosen, before the first frame when it was chosen before, or when `theme.get` asks for it. it runs by itself, without `wraith`, `require` or the libraries of lua, so it holds colors and nothing else. a palette of `config.yaml` comes first, then one of `theme.register`, then the folders in the order they were added, the one beside `init.lua` before all others. a folder may be added at any time: a chosen theme that comes with it is drawn at once, and `config_changed` names `themes`. a file that cannot be read matters only when it is chosen; wraith then says why, once.

only `theme.use` in `init.lua` or in the setup of a package stands over the theme the user saved, at every start; a theme saved over it says so. registering does not, so a package that brings palettes registers them and leaves the choice to the user. palettes from lua are never written to `config.yaml`. `save` is for a callback, where the user chose something: while the configuration loads it is an error.

a theme nobody has registered is no error: the colors shown last stay while packages load, and a second after that wraith says once that it is missing and draws in the terminal's own. a manager that loads more packages later passes `{ starting = true }` as second argument of `wraith.plugins.required`, and declares again without it when it is through; the notice waits for that. `wraith.capabilities.plugins_starting` says that this is understood.

fonts and numerical opacity remain properties of the host terminal.

## mappings and commands

```lua
wraith.keymap.set("chat.normal", "<Space>sv", "window.split_vertical")
wraith.keymap.set("prompt.normal", "<Space>p", function(ctx)
  wraith.prompt.set("review " .. ctx.session.directory)
end, "prepare a directory review")

wraith.commands.create("review.note", function(ctx)
  wraith.prompt.set("review " .. ctx.argument)
end, "prepare a review prompt")
```

`keymap.set(mode, sequence, action_or_function_or_keys, description)` registers an override. descriptions are optional. use `/keymaps` to inspect active mappings. [keybindings](keybindings.md#mode-specific-mappings) lists notation and modes. numeric prefixes retain the current normal/visual mappings. pending operators and literal arguments have separate modes.

a package that offers a key passes `{ default = true }` as fifth argument. what the user mapped these keys to, in `config.yaml` or `init.lua`, for this mode or for `*`, then keeps them, whichever is registered first. another package does not. a mapping for `*` added to `config.yaml` while wraith runs takes such a key at the next `/reload`. `wraith.capabilities.keymap_default` says that the option is there.

a mapping to `command.NAME` may name a command no loaded package has. pressing the key says so, `/keymaps` lists it that way, and it works as soon as the command is there.

`keymap.parse(sequence)` returns canonical key tokens without registering a binding. `keymap.validate(mode, sequence)` returns true for a valid mode and sequence, otherwise raises an error. validation checks mode and notation, not action availability or host-specific binding conflicts. these APIs let a plugin validate configurable bindings before changing the registry.

`keymap.del(mode, sequence)` hides configured overrides for that sequence; built-in defaults become available again. the deletion belongs to the calling configuration or plugin, so user configuration can disable a mapping installed by a plugin. map to `noop` to consume a default key. mappings and commands can be registered during setup or inside callbacks. runtime registrations are validated and installed before their callback effects run. rejected registrations leave the previous host registry active.

`commands.create(name, callback, description, options)` registers a slash command and a `command.NAME` action. command names use lowercase letters, digits and hyphens, with optional dotted children. built-in names and namespaces are reserved unless an existing command is explicitly replaced with `{replace = true}`. a trailing `!` can be part of the registered name. `commands.delete(name)` hides a custom command and restores any builtin it replaced. command definitions and deletions belong to their configuration or plugin owner. custom commands appear in slash completion and `/help`. a virtual parent expands to its dotted children when selected.

plugin commands receive the raw argument after the command-name separator in `ctx.argument`. internal and trailing whitespace, tabs, multiline text and literal quotes are preserved; arguments are not shell-parsed. native commands keep their existing whitespace trimming. plugin arguments must be valid UTF-8 and at most 8 kib. invalid arguments are rejected before clearing the slash prompt or colon command line. direct `wraith.action("command.NAME", argument)` calls use the same limit, so a command never receives a truncated argument.

options accept `replace`, `arguments` and `bang`, each a boolean defaulting to false (`arguments` also takes `"optional"`), plus an optional `aliases` array and an optional `complete` array, [`direct`](#words-that-are-no-command) and the two for [your own conversation](#commands-of-your-own-conversation). options must be a plain table without a metatable; unknown fields and values of the wrong type reject registration. `arguments = true` makes completion insert a space for the argument when a name is completed from a part of it or with tab; a name typed in full runs on enter. it does not enforce argument counts. `bang = true` lets `/review!` or `:review!` invoke a command registered as `review`. exact names take precedence: a registered `review!` wins, and native `q!` still wins over a bang-enabled `q` override. a literal canonical name ending in `!` cannot also enable bang. unsupported or doubled suffixes leave the draft available for correction. tab completes a bang invocation; enter runs it. direct command actions require an exact registered name and do not resolve optional suffixes.

command callbacks receive `ctx.command` with `name`, `typed_name`, `bang`, `origin` and `source_origin`. `name` is the resolved registration; `typed_name` retains the submitted suffix. `bang` is false for literal names ending in `!`. `origin` identifies `colon`, `slash`, `action`, `prompt` or `replay`; `source_origin` retains the initial one. generic callback mappings and event callbacks do not receive command metadata. check `wraith.capabilities.command_metadata` before relying on these fields or the bang option.

dispatch binds the visible definition and its plugin lifetime. replacing or unloading it before the queued callback starts rejects that call instead of invoking another definition. metadata is a detached snapshot, not a permission token. changing workspace input after dispatch can discard returned UI effects; it cannot undo files or processes changed directly by trusted Lua code.

text commands consume their input only after admission. a missing runtime, full callback queue, invalid snapshot or changed native view leaves the command, cursor and editing history available for correction or retry. admission publishes the accepted prompt and conversation mirrors together with the queued callback. a later callback failure reports an error without restoring the submitted command over a newer draft.

slash commands consume the prompt; colon commands consume only the command line. `:q`, `:w` and `:wq` therefore act on the existing draft. accepted text commands enter input history once, before a native handler can switch sessions or quit. environment commands and provider settings stay out of history, including plugin replacements of those commands, and so do commands a package declared `private`. direct plugin mappings and `commands.run`/`commands.replay` do not add history.

### commands of your own conversation

two options, behind `wraith.capabilities.command_scope`, say how a command is treated wherever it is typed, mapped or run from:

```lua
wraith.commands.create("tokens", edit_tokens, "manage tokens", { arguments = true, scope = "own", private = true })
```

- `scope = "own"` refuses the command while an agent is on screen, for one that changes your conversation or what is sent. what you typed stays in the prompt. `shown`, the default, runs it anywhere.
- `private = true` keeps what is typed after the command, under every name it has, out of the saved input history and of recorded macros.

### leader keys

`leader = "b"`, behind `wraith.capabilities.command_leader`, runs the command with that key after the leader; `"c n"` is a sequence of two. it is a default: a sequence of the user's own with the same start takes its place, and `bindings` in their configuration can give the command another.

### prompts that are commands

`prompt = PATTERN`, behind `wraith.capabilities.command_prompt`, gives a command what the user sends in the prompt when the regular expression finds something in it. the assistant never sees that text, and it is not kept in the input history.

```lua
wraith.commands.create("note", function(ctx)
  keep(ctx.argument)
end, "keep a note", { arguments = true, prompt = [[^note:\s]] })
```

`ctx.argument` is the whole prompt without the white space around it, up to 64 KiB, and `ctx.command.origin` is `prompt`. it works while a reply is written and while nothing can be sent. when the command cannot take the prompt, what was typed stays in the prompt and still is not sent. the pattern has the syntax of go and at most 256 bytes; where two commands match, the first one registered has the prompt. a prompt that starts with `/` is a command as always.

### words that are no command

`direct = true`, behind `wraith.capabilities.command_direct`, gives a command the lines of the prompt that start with a slash and a word no command has. with a command `template`, `/letter to the bank` runs it as `/template letter to the bank` would: `ctx.argument` is `letter to the bank`, and `ctx.command.direct` is true for the first and false for the second.

```lua
wraith.commands.create("template", function(ctx)
  local name, rest = ctx.argument:match("^(%S*)%s*(.*)$")
  if not templates[name] then return wraith.notify("no command or template /" .. name) end
  write(templates[name], rest)
end, "start from a template", { arguments = true, direct = true, complete = { { "letter", "a formal letter" } } })
```

the words of `complete` are offered behind the slash next to the commands, but every word that is no command arrives, offered or not. a command always has its own name, also one that is registered later. it holds for the prompt only: a `:` line, a mapping, `commands.run` and a replay still refuse an unknown name. the line takes at most 8192 bytes; a longer one stays in the prompt. the input history keeps it as it was typed when `complete` has its word and the command is not `private`; any other word may be a mistyped command with something private behind it. with `scope = "own"` such a line does not run while an agent is on screen: a word of `complete` is told to belong to your own conversation, and any other is an unknown command. one command at a time has this: registering a second raises an error.

### command aliases

```lua
wraith.commands.create("review.note", function(ctx)
  wraith.prompt.set("review " .. ctx.argument)
end, "prepare a review prompt", {
  aliases = { "Review", "Tools.Note" },
  arguments = true,
  bang = true,
})
```

`/Review`, `:Tools.Note` and `command.Review` select the same callback as `review.note`. aliases are case-sensitive: `Review` does not register `review`. each name starts with an ASCII letter and permits letters, digits, hyphens, dotted children and one trailing `!`, within 80 bytes. provide a plain, dense array of at most eight distinct names. omitted, `nil` or empty aliases register none. replacing your command replaces its alias list too. check `wraith.capabilities.command_aliases` on older hosts.

canonical names remain lowercase. `ctx.command.name` is always canonical; `typed_name` preserves the submitted alias and optional suffix. a literal alias ending in `!` wins over an optional bang and receives `bang = false`. no extra `command.Review!` action is created for optional bang. use `commands.run("Review", {bang = true})` inside a callback instead.

`replace = true` is required to claim an existing alias or native command spelling. a retained canonical name cannot become an alias, and a retained alias cannot become a canonical name, even with replacement. hidden definitions still reserve these identities because unloading their owners can restore them.

`commands.delete` hides the canonical command and its aliases, including lower definitions of that command. `commands.release` removes only the calling owner's definition or deletion; surviving layers can become visible again. a released alias spelling can expose a native command or a claim from a different canonical command. both APIs require the canonical name and reject alias-only names, including aliases retained by hidden definitions.

completion, help and actions expose accepted visible aliases. a proposed registration does not change them until the host accepts it. dispatch checks both the callback identity and the exact alias claim, so stealing an alias cannot redirect a queued call. failed callbacks and rejected publications restore the previous claims. see [plugin lifecycle](#events-and-plugin-lifecycle) and [command limits](#runtime-boundaries).

### inspect, run and replay commands

`commands.get(name)` reads one exact visible canonical name or alias, or returns `nil`. the detached table contains `name`, `kind`, `definition` and `bang`, and for plugin definitions `scope` and `private`. `name` is canonical even when lookup uses an alias. plugin definitions also contain `description`, `arguments`, `owner`, `lease`, `aliases` and `visible_aliases`; native definitions omit those fields. `aliases` retains declaration order; `visible_aliases` includes only spellings still claimed by this definition. `definition` is a generation-local callback id for plugins and `native:NAME` for native commands. editing the table or its arrays does not change registration. reads work during setup and module metadata resolution; pure hooks cannot access this API.

`commands.run(name, {argument = "", bang = false})` queues an exact command from a runtime callback. options may be omitted or `nil`; other fields, non-boolean bang values and non-string arguments are rejected. it does not parse a command line or resolve optional suffixes. use `commands.run("review", {bang = true})` for an opted-in plugin, or `commands.run("q!")` for a native force command. the destination receives `origin = "action"`. raw plugin arguments retain whitespace and use the [command input limits](#mappings-and-commands); native arguments allow up to 64 kib and native handlers trim surrounding whitespace. programmatic calls do not add user input history.

```lua
wraith.commands.create("review.start", function(ctx)
  local definition = wraith.commands.get("review")
  if definition then
    wraith.commands.run(definition.name, {argument = ctx.argument})
  end
end)
```

`commands.replay(name, ctx)` queues the current definition of the original command after a loader has replaced it. pass the original command callback context with `argument_truncated = false`; the canonical name must match `ctx.command.name`. replay retains raw arguments, typed name, bang and source origin. its arguments must be valid utf-8 within 8192 bytes, including replay from a released plugin placeholder to a native command. it requires the original target, session and input mode to match at dispatch. child callbacks finish before the caller's remaining effects. recursion uses the ordinary callback depth limit.

when replaying an alias, the replacement must still claim the original typed alias. removing or redirecting that alias rejects replay even if the canonical command survives. pass the canonical name to `replay`, never the alias.

both APIs freeze the selected destination when called, then validate it against the final staged registry and again at dispatch. if that exact definition is no longer visible when validated, the request is rejected; it does not select a replacement silently. restoring the same original layer before validation remains valid. failed callbacks and rejected registry publications discard queued command effects. input, busy and demo restrictions still apply. setup, teardown, pure hooks and metadata resolution cannot queue execution.

replay context is trusted mutable Lua data, not an authorization token. input checks compare state equality, so changing away and back can match again. they cannot undo direct Lua file or process effects after a callback begins. use [managed resources](lua/services.md) for host-owned lifetimes. check `wraith.capabilities.command_execution` and `command_replay` before calling these APIs on older hosts.

`commands.release(name)` and `keymap.release(mode, sequence)` remove only the calling owner's definition or deletion. surviving layers retain their order, including newer overrides. each returns true when it removed a layer and false when that owner had none. key sequences use the same canonical identity as `keymap.set`. failed callbacks and rejected publications restore released layers. use release for temporary overrides; delete/del intentionally hide other owners' definitions. check `wraith.capabilities.owned_registration_release` on older hosts. release is unavailable during teardown, module metadata resolution and pure hooks.

`keymap.replay(sequence, ctx)` queues one complete chord against the accepted mappings, including buffer-local overrides. pass the original callback context after replacing or releasing a temporary mapping. the host installs accepted registrations before replay, then checks the original target, session and input mode. typing, moving the cursor, changing focus or replacing the runtime invalidates the request. the effect retains only those identity fields, not the conversation. check `wraith.capabilities.keymap_replay` on older hosts.

replay resolves an exact mapping without waiting for longer prefixes. mapped actions retain their ordinary guards; native mappings use the bounded editor input path. emergency quit and cancel retain precedence over overrides. without an exact mapping, only supported native editing input may run. unmatched chords never write raw keys into a shell or command line; the existing cancel action can still interrupt a shell. existing Vim counts remain in the input state; do not prepend them to the sequence. callback replay chains stop at eight levels and share the ordinary 64-effect batch limit. replay is unavailable during setup, teardown, module metadata resolution and pure hooks. it is separate from `input.feed`, which bypasses mappings.

`wraith.action(name, argument)` queues a named operation from a callback. arguments are optional strings. host actions include `prompt.send`, `editor.open`, `focus.next`, `operation.cancel`, `app.quit`, `noop`, all `command.NAME` actions, and the `window.*` actions listed in [keybindings](keybindings.md). native `input.feed` edits the focused buffer; action calls never synthesize live shell input; an extension writes to a shell with `wraith.terminals.send`.

bindings resolve once. an exception consumes the mapping and reports the error. ambiguous sequences use `key_timeout`; escape cancels the prefix. failed prefixes replay once into the same input owner. direct `ctrl+c` and `ctrl+q` remain available.

## workspace snapshots and effects

| API | behavior in a callback |
| --- | --- |
| `wraith.session.get()` | copy of session id, model, provider, directory and bounded messages |
| `wraith.windows.list()` | copies of window ids, focus, cursor, column, search, offset and visibility; visible windows include width and height |
| `wraith.windows.split("horizontal")` | queue an above/below split; `vertical` places panes side by side |
| `wraith.windows.focus(id)` | queue focus by stable window id |
| `wraith.windows.close(id)` | close that view; omitted id means the focused view |
| `wraith.prompt.get()` | draft captured when the callback was queued |
| `wraith.prompt.set(text)` | queue replacement of the shared draft |
| `wraith.input.get()` | detached mode, cursor, selection, search and pending-key snapshot |
| `wraith.input.feed(keys)` | queue a nonrecursive native editing sequence |
| `wraith.input.set_mode(mode)` | choose normal, insert, visual, visual-line, visual-block or search |
| `wraith.notify(text)` | show a notice |

each callback receives `ctx` with `argument`, `event`, `data`, `prompt`, `input`, `windows` and `session`. `data` contains a detached payload for custom events. session messages contain role and content, limited to the latest 64 messages and 64 kib of content. `message_count` records the full count. a large message may be truncated. modifying snapshot tables does not change the app.

operations run after the callback returns successfully. snapshot reads within that callback continue to describe its original state. split operations return no new id immediately; inspect a later window event to find it. an exception or timeout discards the callback's effect batch.

effects retain order. a nested custom command finishes its effects before its caller resumes. an empty callback also returns control to its caller; a failed or stale callback stops the chain. editor actions hold the chain until their own saved edit is applied; closing without saving, editor errors and workspace changes stop it. workspace ownership is checked before dispatch. approval dialogs, editors and raw shell input retain control of their surfaces. a later effect can be refused if an earlier operation opened a dialog. plugin effects cannot approve a proposed model command. model requests and approved jobs retain the normal privacy, context and execution paths.

implicit workspace effects are discarded after runtime replacement or changes to the captured focus, selection, navigation, mode, draft or settings. [explicit surface effects](lua/surfaces.md#lifecycle-errors-and-limits) instead check their owner, target id and revision, so unrelated typing does not discard a background buffer update. a command typed at the prompt that is not run for such a change goes back there, before what was typed since; where only the place in the conversation changed and the prompt is empty, it runs. `commands.run("resume", { argument = id })` names what it opens and goes ahead too. ids from closed windows are rejected. nested custom-command callbacks stop after eight levels. an event that finds no room in such a chain follows a moment later. queued host actions follow these guards even from event hooks. trusted code can execute programs directly through Lua libraries; those operations are outside model-command approval.

## events and plugin lifecycle

```lua
local id = wraith.events.on("window_changed", function(ctx)
  wraith.notify(tostring(#ctx.windows) .. " conversation views")
end)

return function()
  wraith.events.off(id)
end
```

| event | trigger |
| --- | --- |
| `ready` | initial workspace start or successful reload |
| `session_changed` | the active session id changes |
| `conversations_changed` | a conversation beside the user's own started, worked or came to rest |
| `config_changed` | settings have another value than before; `ctx.data.changed` names them |
| `window_changed` | view focus or visible window geometry changes |
| `buffer_changed` | canonical surface text changes |
| `jobs_changed` | bounded native job metadata changes |
| `terminals_changed` | a shell starts, ends, is shown, hidden or resized |
| `row_opened` | enter on an answer: `ctx.data.message` is its zero-based index, and on a code block `ctx.data.block` the id that [`blocks.get`](lua/workspace.md#terminals) takes. with no listener wraith shows the block whole |
| `response_finished` | an active model response stops; compaction is excluded |
| `status_changed` | what [`ctx.status`](lua/workspace.md#the-status) says has changed: mode, focus, provider, model, the conversation on screen, running commands, what packages published, or the count of tokens by a step of 256 |

`events.on(name, function)` registers during setup or a callback and returns an id. `events.off(id)` removes the subscription, including from a callback or teardown. `window_changed`, `session_changed` and `buffer_changed` coalesce to the newest queued snapshot. results can arrive out of order: when the work of a listener for an older state ends after that for a newer one, the present state is announced again. native workspace service events retain their latest pending resync state under queue pressure; see [lifecycle events](lua/workspace.md#lifecycle-events). completion and custom events retain their order. superseded state-event callers are released without effects.

custom events use dotted lowercase names, such as `review.selected`. `wraith.events.emit("review.selected", {id = "task-1"})` queues delivery after the emitting callback succeeds. listeners read the payload from `ctx.data`. a callback can register a listener and emit its event in the same batch; host registration finishes before delivery. emission cannot impersonate built-in lifecycle events. each observer has its own deadline and registration transaction. a failing observer reports its event and owner, loses its own staged changes, and leaves healthy observers running. what it had put into Lua variables stays, though, and on a busy machine its 50 milliseconds can pass at any line: an observer that has to act on an event keeps the news and does the work, with the marks that it is done, in `wraith.schedule`. removed listeners are skipped; newly registered listeners start with the next event. host-only validation can still reject the final publication.

pass an explicit subject separately from the payload:

```lua
wraith.events.emit("review.selected", { id = "task-1" }, { match = "scope/web" })
```

listeners receive `ctx.match == "scope/web"`; `ctx.data` remains the original payload. omitted match is nil, distinct from an explicit empty string. subjects accept up to 4096 valid utf-8 bytes without C0 or DEL control characters. numbers are not converted to strings, and unknown options fail. check `wraith.capabilities.event_match_metadata` on older hosts.

each emission supplies its own subject. it never inherits the caller's match, extracts `data.match` or derives a path from the workspace. native lifecycle events have no match subject. this API carries metadata; it does not filter subscriptions.

`events.matches(pattern, subject)` performs [bounded glob matching](lua/event-patterns.md) on an explicit subject. pass `ctx.match` to test event metadata. it is pure, available during module metadata and hooks, and never registers a listener or reads the current event. Shroud takes patterns in a package's `event`, see [packages](lua/packages.md).

`events.match_async(patterns, subject, callback)` runs [bounded batches](lua/event-patterns.md#asynchronous-batches) outside the Lua VM and returns an owned resource handle. it preserves input order, reports syntax failures in terminal data and never returns partial matches. it is unavailable in pure hooks, metadata resolution and teardown.

`events.listeners(name)` returns detached, currently registered listener ids in dispatch order. it is available in [module metadata](lua/modules.md#metadata-and-hooks), including staged changes, but not pure hooks. modifying the returned array cannot change registrations.

`events.listeners(name, {owned = true})` limits the result to the calling configuration or plugin owner. nested plugin calls and module resolvers use their own owner; their caller's listeners are excluded. omit the option or set it to false to query all owners. rejected registration changes restore the previous result. check `wraith.capabilities.owned_event_listeners` on older hosts.

`events.dispatch(name, data, {listeners = ids})` delivers to an explicit, unique list of at most 32 current subscribers. it supports native and custom event names, preserves the requested order and does not add later subscribers. removed listeners are skipped. this supports lazy activation without broadcasting a second native event to every observer; it does not change the actual workspace state. ordinary `events.emit` remains restricted to custom names.

targeted dispatch accepts `match` in the same options table. forward `{ listeners = ids, match = ctx.match }` when replaying an event's subject. an explicit subject on a targeted native event is synthetic metadata; ordinary native delivery and `replay_ready` still have none. match metadata follows the same publication, cancellation and stale-context guards as the payload.

`events.replay_ready(ids)` catches up subscribers added after workspace startup. pass a dense array of up to 32 unique current `ready` listener ids. repeated ids across replay calls are delivered once within the same effect batch, in first-request order, with nil data. ordinary `events.dispatch` calls remain independent. before the first full native `ready` event starts, valid requests do nothing because that event will include the subscribers. targeted dispatch does not mark the workspace ready. once native ready starts, that lifecycle fact remains true even if a subscriber fails or its registration changes are rejected.

replay effects follow normal host acceptance and cancellation. failed callbacks or rejected registrations discard their staged replay effects; retry is not suppressed. this does not guarantee delivery if the host abandons an accepted effect chain. empty arrays are a no-op, but malformed lists still fail before startup. teardown, pure hooks and module resolver metadata reject replay, including empty calls. check `wraith.capabilities.ready_replay` on older hosts.

`wraith.plugins.load("plugins.review", options)` uses `require` to load a local module once. it must return a table with `setup(options)`. setup may return a cleanup function; the table may also provide `teardown()`. successful runtimes release dependents before their dependencies when replaced or closed, with reverse registration order within each owner. `init.lua` may itself return a cleanup function. failed candidates are closed without running their runtime actions. failed plugin setup restores its staged registrations even if Lua catches the failure with `pcall`; cleanup releases resources registered by that failed setup. arbitrary Lua globals, module-cache changes and external effects are not rolled back.

`plugins.list()` returns loaded module names in sorted order. `plugins.unload(name)` removes that plugin's commands, mappings and subscriptions, restores covered definitions, and releases its owned resources after the UI accepts the new registry. rejected unloads leave those resources active. callbacks copied from the unloaded plugin are removed too. ordinary module caches remain intact; [module providers](lua/modules.md#module-providers) retire their verified source caches after accepted unload and preserve unverified values.

`plugins.state(name)` returns `"loading"` during module loading or setup, `"loaded"` after setup succeeds, and nil when the exact module name is absent. it reads the current staged host lifecycle, so rejected changes restore the previous state. the result is a snapshot, not a lifetime handle. check `wraith.capabilities.plugins_state` on older hosts.

`plugins.identity(name)` accepts exactly one string and returns an opaque identity for the fully loaded plugin, or nil while loading or absent. it reads the host lifecycle without invoking a module method. the identity changes when the plugin is unloaded and loaded again; rejected changes restore the previous identity. compare it within the current runtime to detect replacement. it grants no access, has no promised format, and must not be persisted across runtime restarts. check `wraith.capabilities.plugins_identity` on older hosts. like `plugins.state`, this read is available to module metadata callbacks and rejects pure hooks.

a plugin that calls `plugins.load` owns a runtime dependency on the loaded plugin. `plugins.load(name, options, {dependency = false})` suppresses that automatic edge when a loader manages dependency order explicitly. `{name = "review"}`, behind `wraith.capabilities.plugins_named`, is what the user knows the plugin by: its [settings](lua/packages.md#settings-of-a-package) stand under it and its messages name it. it has lowercase letters, digits, `-` and `_`, no other loaded plugin may have it, and without it the module name is used. `plugins.list()` and the other functions here keep to the module name. `plugins.depend(name)` adds an edge to an already loaded plugin. unload dependents before their dependencies. unloading an initializing plugin or the currently executing plugin is rejected.

`plugins.unload_many(names)` stages a group together using those runtime dependency edges. pass a dense array of up to 128 unique, exact loaded module names. dependents are removed before their dependencies; unrelated targets are planned in lexical order. dependencies outside the requested group are kept. a dependent outside the group prevents the entire unload. unknown names, duplicate names, holes, nonstring values, initializing plugins and executing plugins also reject the group without partial removal. the call returns no values; an empty array is a no-op.

group unload uses the same publication boundary as single unload. accepted changes release resources and run dependency-ordered cleanup, then retire verified module caches; rejected changes restore the entire group without running its cleanup. teardown failures follow the normal cleanup diagnostics. the API is unavailable during teardown, pure hooks and module resolver metadata, including empty calls. check `wraith.capabilities.plugins_unload_many` before using it on older hosts.

`plugins.call(name, method, ...)` invokes a loaded module method under that plugin's owner, returning one Lua value. it accepts at most 16 arguments and does not introduce a method-style `self` argument. registrations and managed work created inside the call belong to the called plugin. calls restore the previous owner on success or error; unloaded plugins and nonfunction methods fail. calls share the current callback deadline and do not provide an asynchronous wait. nesting is limited to 16 calls; `setup` and `teardown` cannot be invoked as exports. a failed export restores its staged registry changes even when the caller catches its error. arbitrary Lua state and external effects remain outside rollback.

`plugins.load` and `plugins.call` execute on the calling lua thread, including nested coroutines. immediate rollback cleanup uses that thread with the cleanup deadline. accepted unload and runtime shutdown use the normal host disposal lifecycle.

these runtime edges describe loaded instances. the [package manager](lua/packages.md) handles installed revisions, dependency specifications and lazy activation through these same APIs.

setup can register APIs and change candidate configuration. runtime workspace actions and snapshot inspection are unavailable during initial configuration setup. teardown runs with runtime actions and configuration changes disabled. cleanup errors do not prevent VM closure. asynchronous failures appear as notices, including errors from the previous configuration after reload. host registry publication does not wait for arbitrary teardown code.

## deferred callbacks

`wraith.schedule(function(ctx) ... end)` runs a function after the current host-effect chain completes. it returns no handle. each scheduled callback receives a fresh workspace snapshot after earlier scheduled callbacks have applied their changes. siblings keep their order across registry updates; a failed callback does not cancel its already queued siblings.

ordinary schedules inherit the creating provider or tool invocation, including its cancellation. use `{detached = true}` for shared work that should outlive that request once the host accepts its scheduling effect:

```lua
wraith.schedule(function(ctx)
  wraith.notify("shared work in " .. ctx.session.directory)
end, { detached = true })
```

detached callbacks have no `ctx.invocation` and cannot reply to the initiating request. their resources and further schedules do not inherit that request either. they receive fresh workspace state; the original request payload is not copied into it. Lua closures can still capture values explicitly. detachment preserves the plugin owner, callback deadline and input checks. canceling the producer before the host accepts its effects, abandoning the effect chain, unloading the owner or replacing the runtime still discards pending work. detachment does not guarantee delivery.

the options table accepts only boolean `detached` and cannot have a metatable. omitted options, `nil`, `{}` and `{detached = false}` preserve inheritance. check `wraith.capabilities.detached_scheduling` on older hosts. see [managed services](lua/services.md) for owned resources and [model extensions](lua/extensions.md) for invocation replies. use [deferred invocations](lua/extensions.md#deferred-invocations) to retain an original request while shared work prepares its continuation.

```lua
wraith.commands.create("prepare", function()
  wraith.prompt.set("review the current package")
  wraith.schedule(function(ctx)
    wraith.notify("draft ready: " .. tostring(#ctx.prompt) .. " bytes")
  end)
end)
```

callbacks scheduled during initial setup wait for the workspace's first `ready` event. work belongs to the scheduling plugin and is removed on unload or runtime replacement. an abandoned host-effect chain discards work it has not dispatched. editor actions hold later work until the editor finishes; canceling that editor still releases independent scheduled siblings. a scheduled callback is consumed once, including when it fails.

## module paths

`wraith.paths.stdpath(name)` returns the effective `config`, `data`, `cache` or `state` directory. data and cache honor `--data-dir` and `--cache-dir`, falling back to XDG paths; state follows XDG paths and config honors `--config-dir`. paths are not created by this call.

`wraith.runtimepath.prepend(path)`, `append(path)`, `remove(path)` and `list()` manage ordered roots. each root searches `lua/?.lua`, `lua/?/init.lua`, `?.lua` and `?/init.lua`. paths become absolute; symlinks remain usable. adding an existing root in its current position is idempotent; prepend or append moves it when needed. empty paths and paths containing `;`, `?` or nul are rejected because those characters have module-path syntax.

changing roots preserves explicitly added `package.path` patterns after the managed roots. `list()` returns a copy. `require` retains Lua's module cache: moving or removing a root does not unload modules already in `package.loaded`. clear the module entry explicitly or reload the configuration to resolve it again.

## runtime boundaries

modules resolve through `package.path`, initially `config/lua/?.lua`, `config/lua/?/init.lua`, `config/?.lua` and `config/?/init.lua`. trusted code can change these paths and use symlinks or `package.preload`. the working directory and `LUA_PATH` are not added automatically. project files and assistant responses are never loaded as configuration.

the VM includes base, string, table, math, coroutine, package, `io`, `os` and `debug`. plugins run with your user account authority: they can read files and credentials, write files, run programs or exit the process. `dofile` and `loadfile` are available. `print` produces startup diagnostics or callback notices instead of writing into the terminal frame. native Lua modules and LuaJIT are unsupported. `wraith.capabilities` describes available runtime features. `trusted_lua`, `runtimepath`, `stdpath`, `live_registration`, `custom_events`, `plugin_lifecycle` and `scheduling` are true; `luajit` and `native_modules` are false.

callback deadlines interrupt Lua instructions, not blocking native operations such as `os.execute` or file reads. reload and callback failure cannot undo external effects. suspended coroutines resume under the current callback's deadline.

| limit | value |
| --- | --- |
| candidate setup | 2 seconds |
| command or scheduled callback | 250 milliseconds |
| individual event observer | 50 milliseconds |
| listeners per event | 32; startup scheduling uses one ready listener |
| all teardown hooks together | 200 milliseconds |
| waiting callback requests | 128 |
| ordinary effects per callback or event dispatch | 64 |
| deferred effects per callback or event dispatch | 128 |
| pending scheduled callbacks / startup schedules | 128 / 64 |
| generic action argument or environment value | 64 kib |
| plugin command argument | 8 kib, valid UTF-8 |
| `init.lua`, required source file or serialized snapshot | 1 mib |
| retained callbacks / loaded plugins | 512 / 128 |
| retained canonical command names, including hidden definitions and deletions | 128 |
| aliases per command / bytes per canonical name or alias | 8 / 80 |
| distinct retained native, canonical and alias spellings | 512 |

command names keep their slot while any owner retains a definition or deletion. hiding a command does not free its slot because unloading that owner may restore an earlier definition. use `commands.release(name)` to remove your layer; the slot is freed when no layers remain. replacing a definition under the same name does not need another slot. name, collision and command-capacity checks run before allocating callbacks or command leases.

the spelling limit counts native commands, canonical names and aliases once each, including hidden layers. replacing your own definition can reclaim its old aliases; another owner's hidden aliases remain reserved. aliases share their command's callback and lease.

queue overflow is reported. cancellation releases waiting callers immediately. a blocking native call can still delay worker shutdown and teardown. one worker owns the VM; rendering does not wait for Lua execution. initial and required source files must be regular files; direct trusted loaders are unrestricted. these limits protect lifecycle and message handling, but in-process Lua allocation is not a hard memory sandbox. install only local code you trust.

## command overrides

```lua
wraith.commands.create("q", function()
  wraith.action("app.quit")
end, "quit all windows", { replace = true })

wraith.commands.create("note", function(ctx)
  wraith.action("command.pin", ctx.argument)
end, "pin a fact", { arguments = true })
```

`replace` and `arguments` are optional booleans. `arguments = true` makes completion wait for input when the name is completed from a part of it; a name typed in full runs on enter, with or without an argument. `arguments = "optional"`, behind `wraith.capabilities.command_optional_arguments`, is for a command that is complete without its argument: enter runs it from a part of its name too, and tab still completes the name for an argument. `complete`, behind `wraith.capabilities.command_completions`, is the words the command offers for the start of its argument: `complete = { { "sync", "fetch what is pinned" }, "clean" }`, each a word of at most 64 bytes or a word and one line saying what it does, at most 256 of them. once the name and a space are typed, the strip that suggests commands shows the words that begin with what follows: tab writes the chosen one, enter runs it, and a bare argument runs as it is unless a word was chosen with the arrows. past the first word of the argument nothing is offered and what was typed runs as typed. registering the command again with `replace = true` changes the words. replacement applies to both `:name` and `/name`, including `q!`, `qa!`, `w!` and existing dotted commands. completion and help use the replacement description. deletion restores the original command.

physical keys remain separate mappings. `q` in normal mode uses `window.close`; the quit key uses `app.quit`. bind them explicitly to `command.q` if they should follow your override. stable actions `window.close`, `window.close_force`, `app.quit`, `app.quit_force`, `app.save_quit` and `prompt.send` invoke the original operations. calling `command.q` from its own replacement recurses and hits the callback depth limit.

callbacks keep dialog, input ownership and persistence guards. configuration does not grant command execution approval. `:w` and `:w!` send by default; `:wq` saves the draft and quits. invalid reloads retain the previous command definitions.

## native vim mappings

```lua
wraith.keymap.set("prompt.insert", "jk", { keys = "<Esc>" })
for _, mode in ipairs({ "prompt.normal", "prompt.visual", "chat.normal", "chat.visual" }) do
  wraith.keymap.set(mode, "H", { keys = "^" })
  wraith.keymap.set(mode, "L", { keys = "$" })
end
wraith.keymap.set("prompt.operator", "H", { keys = "^" })
wraith.keymap.set("output.normal", "J", { keys = "5j" })
```

native sequences bypass mappings and workspace actions. `2H` keeps its count; pending `d`, `c`, `y`, `>` and `<` use operator mappings. `f`, `t`, `r` and text-object selectors use argument mappings, so a normal-mode mapping cannot replace a literal target. each sequence allows 16 keys and 256 bytes; callback batches allow 128 native keys. unsupported native controls reject the entire sequence before editing. callbacks can use `wraith.input.feed("0dw")` or change modes with `wraith.input.set_mode("visual")`.

prompt editing supports insert, normal, visual, visual-line, visual-block and search. conversations, command output and a shell's normal mode remain read-only. native input cannot open a command editor, approve a command, send the prompt, close the app or write into a live shell. invoke the corresponding named action for workspace operations. raw shells, approval dialogs, ordinary pickers and the Ex command line reject native editor input. the [question a package asks about a call](lua/surfaces.md#a-dialog-of-a-call) takes what a key is mapped to, but nothing from `wraith.input.feed`.

`input.get().mode` includes the surface, such as `prompt.operator` or `output.visual`. `cursor` is a zero-based rune offset in the text of the draft or a buffer. `selections` lists what is selected there as pairs `{ start, end }` of such offsets, the end exclusive: one pair for each line of a block, also an empty one on a line that is too short, else one, and none without a selection. an older wraith has no `selections`. `selection_start` and `selection_end` are the first pair that is not empty, and `-1` without a selection, so for a block they are not all of it. chat uses zero-based `row` and display-cell `column`, plus `anchor_row` and `anchor_column`. `count`, `pending`, `search` and chat `operator_count` describe queued intent. `available` identifies a surface that accepts native input. snapshots describe callback-start state, not earlier queued effects. changed readers, text, cursors, search or pending operators invalidate delayed callbacks.
