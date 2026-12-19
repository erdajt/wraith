<div align="center">

<img src="docs/assets/mark.svg" width="88" alt="slipstream hood with a cursor under the brim">

# wraith

**your models. vim keys. commands you approve.**

a terminal workspace for cybersecurity research, code review and lab work.

[install](docs/getting-started.md) · [docs](docs/README.md) · [lua](docs/plugins.md) · [packages](docs/lua/packages.md) · [screenshots](docs/screenshots.md)

</div>

![wraith with a markdown review, highlighted search, a private target and a side shell showing saved evidence](docs/assets/screenshots/workspace.png)

*actual app in ghostty, using isolated sample content and a local header file. [full-size capture](docs/assets/screenshots/workspace.png) · [workflow gallery](docs/screenshots.md) · [all ten themes](docs/screenshots.md#themes).*

## install

linux, go 1.27+, and a model backend. defaults use ollama, neovim, zsh and `wl-copy`; each is configurable.

```sh
git clone https://github.com/erdajt/wraith.git
cd wraith
make install
export PATH="$HOME/.local/bin:$PATH"
ollama pull hf.co/filvyb/Qwen3.5-9B-heretic-v2-GGUF:Q5_K_M
wraith
```

already have a model? use `wraith --model MODEL_ID` or `/model`. wraith starts a refused local ollama connection and preloads your selected model before the first prompt. switching models loads the selection immediately. it does not download weights or force gpu offload.

for api and cli backends, configure a profile in `~/.config/wraith/config.yaml`. [setup](docs/getting-started.md) · [providers](docs/providers.md) · [troubleshooting](docs/troubleshooting.md)

## features

edit prompts with vim motions or your own editor. search and yank conversations. approve commands, then keep working while they run. keep target values local and carry the facts you need between turns.

<details>
<summary>full feature map</summary>

| area | included |
| --- | --- |
| prompts | insert, normal and visual modes; counts, motions, operators, undo, search, clipboard yanks and directory-scoped input recall |
| conversation | shared-buffer horizontal and vertical splits, independent pane navigation, themed cursor, highlighted search, visual selection, complete-command yanks, user-message forks and archived assistant edits |
| rendering | markdown headings, emphasis, tables, code blocks, streamed replies and expandable thinking |
| commands | live slash and `:` completion, dotted settings categories, searchable pickers, configurable leader sequences and action-colored key hints |
| execution | one mode setting: `manual` asks for each command with its reason, `auto` lets a check by the conversation's model approve what is safe and asks you for the rest, `dangerous` runs without asking and is never saved, in `blocks` each request waits as a row until you open it; run, hide output, edit, modify or reject |
| agents | separate conversations the assistant starts, messages and stops, each on a page of its own, from the `agents` extension |
| background work | job ids, live status/output, completion evidence, cancellation, timeouts and per-turn command/read budgets |
| output | compressed history, retained prefix and tail, bounded literal/regex searches, line windows and explicit sharing |
| private variables | conversation, directory or global scope; comments, editor management, green substitution and provider-bound redaction |
| context | per-model capacity, persistent instructions, exact pins, prompted/automatic/manual compaction, corrective retries and original archives |
| shells | a floating shell and one beside the conversation, configurable dimensions, real ptys, persistent shell state and a vim normal mode over what they print, from the `rift` extension |
| providers | ollama, openai-compatible apis, anthropic, chatgpt sign-in, deepseek, codex cli and claude cli; configurable profiles and model catalogs |
| sessions | compressed storage, directory-scoped resume/search, saved draft recovery, interrupted-response retry, archive restore and markdown export |
| lua | trusted configuration, modular plugins, command overrides and aliases, native vim mappings, lifecycle events, owned cleanup and validated reload |
| custom interfaces | shared editable buffers, independent tiled/floating windows, local mappings, styled text, presentation regions and searchable dialogs |
| extension services | managed processes, http, filesystem, timers, json and paged conversation/job/output queries |
| model extensions | request and command hooks, custom providers, streamed replies and schema-validated tools through native approval |
| packages | Shroud Lua manager, modular specs, dependency ordering, lazy commands/events/keys, builds, pinned revisions, atomic lock publication, clean and a load profile |
| shipped extensions | `agents`, `rift` (shells), `tasks` (what is running and the task list), `statusline`, `rune` (suggested commands) and `quill` (reading and changing files), each its own repository, pinned by the release and loaded through Shroud |
| appearance | ten themes, custom palettes, inherited backgrounds, themed cursors, [slipstream startup and activity marks](docs/themes.md#welcome-and-motion) and reduced motion |

</details>

## work from the keyboard

![visual selection and a themed cursor in the conversation](docs/assets/screenshots/selection.png)

| key | action |
| --- | --- |
| `ctrl+s`, normal-mode `:w` | send the draft |
| enter | newline, or choose a completion/menu item |
| escape, `i`, `v`, `V` | normal, insert and visual modes |
| `ctrl+e` | edit the focused draft or message externally |
| tab | switch prompt/conversation focus |
| `h j k l`, `w b e`, `{ }`, `^ $`, `gg G` | navigate |
| `10j`, `100k`, `ye`, `yf,`, `df(`, `Y` | counts, operators and yanks |
| `/`, `n`, `N` in normal mode | search the focused buffer and jump between highlighted matches |
| up/down in insert mode | recall input; choose slash completions when active |
| `[` / `]`, `za` | select messages; toggle thinking |
| space | leader hints; sequences are configurable |
| space `b`, space `j` | blocks or jobs |
| `alt+e`, `alt+s` | scratch shell or side shell |
| `ctrl+\`, escape twice in a shell | return focus, or enter normal mode over its text |
| `q` or `:q` in normal mode | close one conversation window, exit the last |
| `:qa`, `ctrl+q` | quit all windows; warn on an unsent draft |
| `:wq`, `:q!`, `:qa!` | save draft and quit, or explicitly discard it |

[leader hints](docs/assets/screenshots/leader.png) · [external editor](docs/assets/screenshots/editor.png) · [conversation search](docs/assets/screenshots/search.png)

pickers accept arrows, `j/k`, `/` filtering and enter. `?` explains a selected setting. visual selection copies prose precisely; touching a command block copies the entire command. yanks also fill an internal register. [all keys and remapping](docs/keybindings.md) · [slash commands](docs/usage.md#commands)

## approve once, keep working

[![command approval with run, hide-output, edit, modify and reject choices](docs/assets/screenshots/approval-detail.png)](docs/assets/screenshots/approval.png)

manual mode asks before executing a concrete command. `/mode auto` hands the question to a check by the conversation's model, which approves what it judges safe and passes the rest to you; `/mode dangerous` runs without asking until you change the mode or wraith exits, and is never saved. in a dialog, choose **run**, **run with output hidden**, **edit**, **view full command**, **ask assistant to modify**, or **reject**. editing and saving authorizes that command once. an empty modification field prepares a `modify:` draft for your next prompt. unresolved placeholders remain suggestions.

ollama models that advertise tools use native function requests automatically. api profiles can enable them with `action_protocol: native`; `text` keeps the fenced protocol. both use the same approval flow. malformed requests get up to three visible corrections, while ordinary shell examples stay suggestions. [action transport](docs/providers.md#action-transport)

approved agent commands run as tracked jobs. the chat stays available. `/jobs` shows current jobs and live output; `/history` keeps saved commands, status and results. the agent waits for a command's result, or asks for it to run in the background and is notified when it finishes. it can page, search or stop a job by id and never polls.

| execution mode | default output behavior |
| --- | --- |
| `manual`, `auto`, `dangerous` | approved commands run as tracked jobs and share bounded evidence |
| `blocks` | a command, a read or a change waits as a row of the conversation until you open it; command output shares only on request or with auto sharing on |
| any, explicit hide-output approval | command/status can be shared; output reads are denied until you share it |

[![live output with a search match, vim cursor and reader controls](docs/assets/screenshots/output-detail.png)](docs/assets/screenshots/output.png)

[background jobs](docs/assets/screenshots/jobs.png) · [inline command revision](docs/assets/screenshots/modify.png) · [suggested blocks](docs/assets/screenshots/blocks.png)

ordinary markdown blocks never execute just by appearing. `/blocks` or enter on a command opens editing/run actions. saving a shell suggestion inserts its actual text into an empty integrated zsh input buffer; enter executes it. other shells keep explicit staging. tracked jobs use a fresh noninteractive shell. use a pane for tty programs or persistent shell state. [insertion and recovery](docs/terminals.md#saved-command-insertion)

output readers support vim motions, search, selection, copying, refresh and cancellation. large output retains a bounded prefix and recent tail; the agent gets bounded excerpts and queries. rejecting stops the requesting turn. quitting ends owned jobs and shells. [execution and recovery](docs/execution.md)

## keep values local

[![private variables with local values, scope controls and descriptions](docs/assets/screenshots/variables-detail.png)](docs/assets/screenshots/variables.png)

```text
/set environment.scope directory
/env set TARGET_DOMAIN=lab.example # isolated lab service
/env edit
```

choose **conversation**, **directory** or **global** persistence. global changes warn first. comments can use `#`, `//` or `/* */` on the same line or directly above a binding. the picker renders them; the model receives names and descriptions, not raw values.

the model writes `wraith::TARGET_DOMAIN`. wraith resolves it locally, highlights it in green, and substitutes markers back into provider-bound text and shared output. shell substitution treats values as literals. invalid references trigger up to three visible corrective retries. exact-value redaction has limits for arbitrary encodings and partial values. [syntax, precedence and privacy](docs/private-variables.md)

## keep the context that matters

```text
/remember keep answers concise and include verification steps
/pin scope: the isolated lab only
/context
/set context 32768
/compact
/compact keep the credentials table
```

`/instructions` edits preferences shared by all chats. `/pins` lets you edit or remove exact facts for this chat. capacity follows the selected provider and model; any positive integer is accepted, while native limits and available memory still apply. `/set context auto` restores automatic capacity selection.

compaction uses dedicated extraction and omission-audit requests, preserves recent turns and protected facts, and archives the original before replacement. active sessions, originals and recovery caches are compressed separately. failed candidates get up to three retries with the validation failure, then leave the original active.

by default, the app asks at 90% estimated usage. the third decline compacts automatically. choose `auto` or `manual` to change the policy. summaries cannot guarantee every semantic detail; pins preserve exact facts and `/archives` retains exact originals. [context and recovery](docs/context.md)

## two shells in the workspace

![vim search and selection inside terminal scrollback](docs/assets/screenshots/terminal-copy.png)

`alt+e` opens a scratch shell in the middle of the conversation. `alt+s` opens an independent shell beside it. a hidden shell retains its process, cwd and scrollback. `exit` restarts the shell, with a limit for repeated startup failures. the shells, their keys and their normal mode are the `rift` extension, which ships with wraith; wraith itself runs the pty and draws the screen.

escape twice exposes a vim cursor over what the shell printed, for scrolling, `/` search, visual selection and yanks. `i` returns to the shell. `ctrl+g` shares the text with the assistant. sizes, shell, cwd, colors and scrollback are configurable. font, opacity and blur belong to the host terminal; inherited backgrounds can expose its transparency. [terminal configuration](docs/terminals.md)

## configure the workspace

```text
/settings.appearance
/theme rose-pine
/set editor ["nvim"]
/set shell ["bash", "-i"]
/set terminal.split_width 0.45
/set compact.mode auto
```

settings are grouped into model, environment, execution, context, appearance, terminals, and keys/editor. `/settings.` completes categories; `?` explains an option. edit the full yaml with `e`. invalid saved values leave the active configuration intact and retain a recovery file.

```yaml
leader: space
bindings:
  b: blocks
  j: jobs
  s a: settings.appearance
  s e: settings.execution
keys:
  send: ctrl+s
  quit: ctrl+q
  output_share: ctrl+g
```

an explicit `bindings` map replaces default leader sequences. direct action keys live under `keys`. quit hints are red, refresh blue, and cancel yellow; custom palettes can override them. [configuration reference](docs/configuration.md) · [complete default yaml](docs/config.example.yaml)

## build your workspace with lua

`~/.config/wraith/init.lua` loads after YAML. split configuration into `require(...)` modules, override commands, remap vim modes, register themes and build interfaces on the same buffers and windows as the app.

```lua
wraith.config.setup({ theme = "rose-pine", key_timeout = 500 })

for _, mode in ipairs({ "prompt.normal", "prompt.insert", "chat.normal", "buffer.normal" }) do
  for key, direction in pairs({ h = "left", j = "down", k = "up", l = "right" }) do
    wraith.keymap.set(mode, "<C-" .. key .. ">", "window." .. direction)
  end
end

wraith.commands.create("review", function(ctx)
  wraith.prompt.set("review " .. ctx.argument .. " for correctness")
end, "prepare a review prompt")
```

`ctrl+w s` splits above/below; `ctrl+w v` splits side by side. each view navigates the same conversation independently. `/review this package` prepares the example prompt. `/keymaps` lists active bindings. `/reload` replaces a valid configuration and keeps the previous runtime when loading fails.

plugins can build a task picker that prepares prompts, a searchable command-history view, a changed-files pane or a policy that reviews native commands. [working examples](docs/lua/examples.md) use the public APIs and run in the test suite.

[command aliases](docs/plugins.md#command-aliases) give one callback several exact names, including mixed-case and dotted names. completion, help and mappings follow the accepted owner; replacements cannot redirect queued calls.

| build | API guide |
| --- | --- |
| custom panes, shared editors and dialogs | [buffers, windows and presentation](docs/lua/surfaces.md) |
| background work with owned cancellation | [processes, http, files and timers](docs/lua/services.md) |
| history, output and session browsers | [paged workspace queries](docs/lua/workspace.md) |
| prompt policies, providers and approved model tools | [model extensions](docs/lua/extensions.md) |
| typed configuration and completion in your editor | [LuaLS setup](docs/lua/editor.md) |

Lua runs with your account's authority, including `io`, `os` and `debug`. install code you trust. managed services add cancellation, ownership and bounds; they do not sandbox plugins. this is a Wraith API with Lua 5.1-style syntax, not compatibility with Neovim plugins, LuaJIT or native C modules. [trust and limits](docs/plugins.md#runtime-boundaries)

### manage packages in lua

Shroud is a separate Lua package using the same public APIs available to your plugins. wraith ships a pinned git bundle and installs it locally before loading your configuration; git is required. copy the [review module](docs/examples/lua/plugins/review.lua) to `~/.config/wraith/plugins/review.lua`, then load it on its first command:

```lua
require("wraith.manager").setup({
  {
    name = "review",
    dir = wraith.paths.stdpath("config"),
    main = "plugins.review",
    cmd = { "review.draft", "review.layout" },
    opts = { subject = "the current package" },
  },
})
```

`/shroud` opens the manager in one window: every key acts at once on the package under the cursor, to install, update, restore, build, load or unload it, and the window also filters the list, shows how long each package took to load and cleans out checkouts nothing names. specs can use local directories or Git sources, imports, dependencies, pins and lazy triggers. updates preserve running code until `/reload`; dirty checkouts are not overwritten.

[package guide and lockfile recovery](docs/lua/packages.md) · [modular package example](docs/examples/lua/packages/init.lua) · [API reference](docs/plugins.md) · [window controls](docs/keybindings.md#conversation-windows)

## choose your colors

the same workspace in every palette: markdown, command blocks, a private target, search highlights and a running shell. click a capture to inspect it at full size.

| rose-pine | dracula |
| --- | --- |
| [![rose-pine workspace](docs/assets/screenshots/theme-rose-pine.png)](docs/assets/screenshots/theme-rose-pine.png) | [![dracula workspace](docs/assets/screenshots/theme-dracula.png)](docs/assets/screenshots/theme-dracula.png) |

| everforest | nord |
| --- | --- |
| [![everforest workspace](docs/assets/screenshots/theme-everforest.png)](docs/assets/screenshots/theme-everforest.png) | [![nord workspace](docs/assets/screenshots/theme-nord.png)](docs/assets/screenshots/theme-nord.png) |

| catppuccin-mocha | phosphor |
| --- | --- |
| [![catppuccin-mocha workspace](docs/assets/screenshots/theme-catppuccin-mocha.png)](docs/assets/screenshots/theme-catppuccin-mocha.png) | [![phosphor workspace](docs/assets/screenshots/theme-phosphor.png)](docs/assets/screenshots/theme-phosphor.png) |

also included: **tokyo**, **ember**, **ice** and **mono**. [see all ten](docs/screenshots.md#themes).

make your own palette in `~/.config/wraith/config.yaml`:

```yaml
theme: dusk
themes:
  dusk:
    bg: '#15131d'
    fg: '#eee8f5'
    muted: '#9a8fa8'
    accent: '#c5a5ff'
    second: '#80dfce'
    border: '#42384e'
    warn: '#ffc28b'
```

custom palettes appear in `/theme`. cursor, selection, thinking, borders and search use the selected colors. `appearance.background: inherit` uses your terminal background; opacity, font and blur stay under terminal/compositor control. `animations: false` freezes the welcome mark. [theme fields and hint colors](docs/themes.md) · [terminal appearance](docs/terminals.md)

## models and sessions

```sh
wraith a prompt to prepare
wraith --resume
wraith --resume SESSION_ID
wraith --provider codex
wraith --provider openai --model MODEL_ID
wraith sessions
wraith export SESSION_ID > chat.md
wraith doctor
```

plain `wraith` opens a new conversation. positional text becomes an unsent draft. `/resume` and `--resume` open the same searchable, directory-scoped picker; an id resumes directly. invalid or different-directory ids report an error and start fresh. `/clear` retains the old chat. editing a user message forks at that point while preserving the original. [sessions, export and backups](docs/sessions.md)

`/provider` switches backends; `/model` selects an installed or configured model, and in its picker `h`/`l` or the arrows choose that model's thinking level. `/think VALUE` sets the level directly; the `appearance.thinking` setting shows or hides returned reasoning. profiles configure endpoints, credentials, model catalogs, per-model context, thinking and custom instructions. codex discovers its native model catalog. cli providers start isolated child processes with native tools disabled so wraith owns execution approval; they do not attach to an existing interactive session. [provider setup and limits](docs/providers.md)

## build, test and contribute

```sh
make build
make check
```

checks cover formatting, vet, race tests and the bundled Lua runtime's upstream tests. suites exercise real ptys, editor handoff, privacy, approval, concurrent jobs, output queries, provider streams, compaction, recovery, search and modal editing. extension tests use real Lua, local Git repositories, rejected UI updates, cancellation and reload. fixtures need no model credentials or gpu.

[ci](.github/workflows/ci.yml) runs on pushes to `main` and pull requests, fuzzes parsers and cross-builds linux amd64/arm64. [release checks](.github/workflows/release.yml) precede checksummed draft packages. [architecture](docs/architecture.md) · [development](docs/development.md) · [documentation index](docs/README.md)

## license

free software under the [gnu gpl, version 3 or later](LICENSE). copyright and grant: [NOTICE](NOTICE).
