# configuration

settings live in `~/.config/wraith/config.yaml`, or `$XDG_CONFIG_HOME/wraith/config.yaml`. the first launch writes defaults. legacy `config.json` is migrated when YAML does not yet exist; the original remains available. omitted values receive defaults, and so does a file that is empty or holds only comments, while unknown fields and invalid values are rejected.

`/settings` groups values into model, execution, context, appearance, terminals, keys/editor and packages categories. `/settings.appearance` opens one directly. press `?` on a setting for its detailed explanation, enter to choose a value, or `e` to edit the complete file. invalid saved edits remain in a recovery file and do not replace the active configuration; neither do edits of a file that changed on disk meanwhile.

the editor opens `config.yaml` as it stands, and what you save is written exactly as you wrote it, with its comments and its order. changing a single setting, from the menu or with `/set`, writes only the entry it is in anew; the comments, the order and the blank lines around it stay. settings an older wraith wrote are moved the same way. a change the file cannot take without losing what you wrote, for example of a value that comes from a yaml merge key, is refused with a notice, and a file written as one `{ }` is written anew whole. where `config.yaml` or `instructions.md` is a link, wraith writes the file it leads to and the link stays; a link into a folder that is not there is an error.

a save from this editor applies the settings you changed in it. one that was changed in the file by another program while wraith ran stays in the file and takes effect with `/reload` or at the next start.

```text
/set editor ["nvim"]
/set shell ["bash", "-i"]
/set context 1000000
/set compact.mode auto
/set packages.approval.mode auto
/set appearance.background inherit
```

`/settings.context` → context opens a number editor immediately. `ctrl+u` clears it; enter saves. escape enters vim normal mode, where `cc` replaces the number; a second escape cancels. `/set context 1000000` saves an override for the active provider and model. `/set context auto` removes that override. settings show the effective capacity and its model.

context accepts any positive integer representable by the binary. model architecture, provider limits and available memory determine what can actually be used. output reservations and source fragments still have to fit before a request is sent. [default resolution and overrides](context.md#capacity) explain how budgets follow model switches.

| setting | default | effect |
| --- | --- | --- |
| `version` | `6` | configuration schema version; an older file is read as if it had the newest one, and written that way when a setting is saved; a file you edit yourself keeps the version it names |
| `provider` | `ollama` | active backend profile |
| `providers` | six named profiles | endpoints, credentials, cli commands and model options; [details](providers.md) |
| `host` | `http://127.0.0.1:11434` | fallback ollama endpoint |
| `auto_start` | `true` | start a refused local ollama endpoint |
| `model` | qwen3.5 heretic 9b q5 | initial model |
| `context` / `reply_limit` | `0` / `0` | local-inference context, zero for [the model's own](context.md), and the most tokens one reply may take, zero for [no limit](context.md#the-length-of-a-reply). `predict`, which an older build wrote, is dropped when the file is loaded |
| `providers.<name>.context` | `0` | provider capacity override; zero uses automatic defaults |
| `providers.<name>.model_contexts` | empty | capacity overrides keyed by exact model id |
| `thinking` | `auto` | native model default or supported effort value |
| `threads` / `temperature` | `6` / `0.3` | ollama inference options; API-specific options belong in provider `extra` |
| `keep_alive` / `timeout` | `2m` / `10m` | ollama idle retention and request/compaction deadline |
| `execution.tool_calls` | `150` | commands and other tool calls per turn made without asking you, 0–1000; `0` sets no limit, and there is none where you follow every step, as in manual and blocks mode. a file with the older `max_steps` and `max_reads` keeps the lower one you had changed; lua code has to name `tool_calls` |
| `execution.max_jobs` | `4` | concurrent tracked jobs, 1–32 |
| `execution.file_history_bytes` / `execution.file_history_records` | `16777216` / `128` | private captured-file history per root; 1–33554432 bytes and 1–512 records; accepted work keeps its bounds and pinned recovery groups cannot be pruned |
| `execution.capture_bytes` / `execution.tail_bytes` | `8388608` / `65536` | retained prefix and recent tail; [limits](execution.md#limits-and-recovery) |
| `execution.output_context` | `8192` | maximum shared output bytes, 256–65536; further bounded by context |
| `packages.approval.mode` | `manual` | what happens to a request of the assistant: `manual` asks you about each, in `blocks` each waits as a row until you open it, `auto` lets a check run what stays inside your task and asks you about the rest. `/mode` sets it. `dangerous` asks about nothing, is chosen with `/mode dangerous` and is never saved; [modes](execution.md#modes) |
| `packages.approval.share` | `mode` | whether the assistant is given a file it asks to read, and blocks-mode output, without asking: `mode` does so in auto mode, `on` and `off` hold in every mode |
| `packages.command.timeout` / `packages.command.wait` | `24h` / `2m` | how long a command of the assistant may run, and how long a turn waits for one before it moves to the background, unless the assistant names another time for it |
| `packages.tasks.finish` | `true` | send the assistant back when it stops while steps of its task list are open |
| `compact.mode` | `ask` | `ask`, `auto` or `manual` |
| `compact.threshold` | `0.9` | compaction threshold, 0.5–0.95 |
| `compact.keep_turns` | `2` | retained user/assistant pairs, 1–20 |
| `compact.budget` | `1536` | extraction/audit output budget, at least 256 |
| `theme` / `themes` | empty / empty | the chosen theme, none for the terminal's own colors / palettes of your own; [details](themes.md) |
| `appearance.activity_shine` | `true` | sweep a foreground highlight over what the assistant does, in the bottom row; requires `animations: true` |
| `appearance.user_highlight` | `true` | shade sent user-message bodies using the theme user_bg color |
| `appearance.mouse_auto_copy` | `true` | copy a conversation mouse selection on release; when false, press y to copy |
| `appearance.background` | `theme` | theme background or host-terminal inheritance |
| `appearance.header_model` | `auto` | native header model: auto shows it with at least eight cells available; show reserves space; hide omits it. a full header region controls its own contents |
| `appearance.prompt_border` | `true` | full-width top and bottom borders around the prompt, above the statusline when present |
| `appearance.prompt_max_lines` | `0` | editable prompt row cap, 1–100, excluding the frame; zero uses one third of terminal height. screen space limits apply |
| `appearance.preview_lines` | `3` | recent lines beneath each generating request, 0–20; zero keeps the header |
| `appearance.mouse_scroll_lines` | `3` | conversation rows per wheel step, from 1 to 20; scroll the pane under the pointer while keeping input focus |
| `appearance.mouse` / `appearance.thinking` | `true` / `false` | mouse events and initial reasoning visibility |
| `tips` | `false` | name keys and commands on screen: the row of keys above the prompt, the rows of keys in wraith's own menus and readers, and the part of a notice that says what to press. off, wraith itself draws none of them; `/help` and `/keymaps` still list everything. an extension decides for itself: the shipped pages of agents and jobs, the strip and Shroud name their keys unless their `hints` option is `false`, or `"tips"` to follow this setting |
| `escape_cancels` | `true` | escape pressed twice in normal mode, within `key_timeout`, ends the reply being written and stops every agent the conversation started, as `/cancel` does. the escape that leaves insert mode does not count as the first |
| `titles` | `true` | ask the conversation's model for a short title once a reply has ended; each request is a model call of its own. off keeps your first words as the title |
| `animations` | `true` | activity indicators, welcome eye glow and moving light across the mark |
| `packages.agents.key`, `next_key`, `previous_key` | `alt+a`, `alt+l`, `alt+h` | open and close the page of agents, and go forward and back through your conversation and its agents; empty for none |
| `packages.skills.directories` | `[]` | more folders of [skills](skills.md), each absolute or `~/…` |
| `packages.skills.commands` | `true` | run the [commands in the text of a skill](skills.md#commands-in-the-text) before the assistant reads it, each approved like any other |
| `packages.skills.registry` | `https://api.skillmd.com` | where discover looks for [skills](skills.md#skills-from-a-registry); empty leaves it out |
| `packages.skills.use_key`, `allow_key`, `grant_key`, `switch_key`, `state_key`, `here_key`, `add_key`, `edit_key`, `copy_key`, `update_key`, `pin_key`, `delete_key`, `words_key`, `order_key`, `reload_key` | `u`, `a`, `t`, `x`, `s`, `S`, `i`, `e`, `m`, `U`, `p`, `d`, `f`, `o`, `r` | the keys on the page of `/skills`; empty for none. in discover `i` installs, `x` stops and `r` asks again |
| `packages.skills.other_key`, `categories_key`, `filters_key`, `bundles_key` | `tab`, `c`, `F`, `b` | from the skills you have to discover and back, and what is chosen there; empty for none |
| `packages.statusline.latest_prompt` | `true` | show your latest prompt below the header while the assistant works; click it to go there |
| `packages.veil.scope` | `directory` | where a new [private variable](private-variables.md) is kept: `conversation`, `directory` or `global`; the ones there are stay where they are |
| `packages.veil.edit_key`, `new_key`, `remove_key`, `scope_key` | `e`, `n`, `d`, `g` | the keys on the page of `/env`; empty for none |
| `packages.<name>.<setting>` | set by the package | what an installed package lets you choose. `/settings` lists the settings of the loaded packages in the section each belongs to, or under packages, and `/set` changes one also while the assistant works. values of a package that is not loaded stay in the file unread |
| `clipboard` | `[wl-copy]` | clipboard executable and arguments; empty disables external copying |
| `leader` | `space` | prefix for command hints |
| `bindings` / `keys` | see example | leader sequences, added to the default ones, and direct action bindings |
| `default_bindings` | `true` | keep the default leader sequences under your own |

editor, shell, clipboard and CLI commands are argument arrays. the variables `$EDITOR` and `$VISUAL` are not read. arguments are passed directly, without shell interpolation. the editor receives the temporary filename as its last argument. normal tracked shell runs intentionally use the selected shell executable with `-c`. clipboard helpers have two seconds to finish; a failed or timed-out process group is stopped. successful background clipboard servers remain alive. a custom helper must publish its copy before its launcher reports success; Wraith cannot order later writes deliberately detached by a custom script.

the editor works on a private copy, so its path says nothing about where the text belongs. when that is a file (one the assistant changes or changed, `config.yaml` or `instructions.md`), the variable `WRAITH_FILE` holds its real path in the editor's environment; the file of a change that waits for you may not exist yet. for any other text it is not set. in neovim's `init.lua`, this makes relative paths and tools that start from the working directory look at the project of the file:

```lua
local file = vim.env.WRAITH_FILE
if file then
  local root = vim.fs.root(file, ".git") or vim.fs.dirname(file)
  if vim.fn.isdirectory(root) == 1 then
    vim.fn.chdir(root)
  end
end
```

what stands in `bindings` is added to the [default leader sequences](keybindings.md#leader-sequences); a sequence of yours replaces a default and `false` removes one. a file of an older version keeps exactly the keys it lists, so set `version: 7` in one you edit by hand. spaces separate sequence keys:

```yaml
leader: space
bindings:
  b: blocks
  s: settings.appearance
  t: false
keys:
  thinking_toggle: za
  setting_help: '?'
```

[config.example.yaml](config.example.yaml) is generated from the defaults. [shell settings](terminals.md) cover colors, shell and scrollback; the shells' keys and sizes are the `rift` package's, under `packages.rift`. fonts, numerical opacity and blur belong to the host terminal; wraith can inherit its background but cannot assign independent window alpha.

## the first configuration

when the folder has neither an `init.lua` nor `lua/plugins`, a start writes three files:

| file | contents |
| --- | --- |
| `init.lua` | `require("plugins")` |
| `lua/plugins/init.lua` | sets Shroud up with what is listed |
| `lua/plugins/colorschemes.lua` | the packages with [themes](themes.md), one line each |

they are yours from then on: wraith does not change them and does not write them again, not even when a release lists something else. `/reload` writes nothing. an empty `init.lua` keeps them away. Shroud installs what they list in the background; without a network it says once what is missing, and `/shroud retry` tries again. where the folder cannot be written, a notice says so and wraith goes on with what it ships.

## lua configuration

`init.lua` loads after YAML and before CLI overrides. use it for functions, local plugins, custom commands, modal mappings, palettes and lifecycle hooks. `/reload` validates a fresh candidate before replacing the current runtime. settings show which values Lua overrides on reload; editing YAML preserves unrelated active Lua values.

[lua API and lifecycle](plugins.md) · [packages and modular imports](lua/packages.md) · [editor completion](lua/editor.md) · [tested init.lua](examples/lua/init.lua) · [example plugin](examples/lua/plugins/review.lua)

## storage

| location below the wraith root | contents |
| --- | --- |
| config: `config.yaml`, `init.lua`, `lua/`, `colors/`, `instructions.md` | settings, themes and global user preferences |
| data: `sessions/`, `archives/` | compressed active sessions and immutable originals |
| data: `sessions/v1/` | conversations as an earlier wraith saved them, [kept when they were converted](sessions.md#conversations-from-an-earlier-wraith) |
| config: `wraith-lock.json`, `.wraith-packages.lock` | selected git package revisions and persistent publication guard |
| data: `packages/objects/`, `packages/staging/` | immutable package checkouts and private transaction workspaces; [recovery](lua/packages.md#status-and-recovery) |
| config: `skills/` | your [skills](skills.md), one folder each, with the states you gave them and where they came from in `skills.json` |
| data: `skills/` | the skills of projects you allowed in `skills.json`; their states in each project and how often each was used in `use.json` |
| config: `variables/` | conversation/directory/global bindings and retained-value redaction journal |
| config: `.gitignore` | written once, when there is none: keeps `config.yaml`, which may hold an `api_key` or `headers`, its earlier copies and `variables/` out of a git repository around the folder. it is yours to change; take `config.yaml` out when yours holds no secret and you want to keep it in git |
| data: `commands/` | compressed tracked command metadata/output, live recovery journals and one raw output file per job in `output/` |
| data: `input/` | bounded compressed prompt/command history per directory |
| data: `snippets/`, `exports/` | edited source and markdown exports |
| cache: `compaction/sessions/` | pre-compaction recovery snapshots |
| cache: `repairs/archives/` | compressed superseded response attempts |
| cache: `edits/` | editor buffers and retained invalid edits |
| cache: `ollama.log` | locally started server logs |

roots default to `~/.config/wraith`, `~/.local/share/wraith` and `~/.cache/wraith`. absolute XDG environment paths and CLI directory overrides are supported. new directories use 0700 and new files use 0600. gzip is compression, not encryption. archives and command records are not automatically deleted.

wraith does not reserve VRAM or control GPU offload. for ollama, inspect `ollama ps` during generation and adjust model/context size to leave space for desktop work. cloud requests use the selected account and endpoint; CLI backends use their installed authentication.

[private variables](private-variables.md) documents scoped bindings, comments, editor management and provider redaction. the output of a command you approved outside blocks mode is shared unless you hide it; `packages.approval.share` decides about reads and blocks-mode output, and `packages.rift.share` about your shells.

## changing values

`/set` accepts an existing key, or a new one under `bindings`, and either plain text or a json value. use json arrays for executables and json objects when replacing a whole map. it validates the candidate before saving. use the config editor to add a new provider or theme rather than trying to address a nonexistent nested key.

```text
/set theme dusk
/set appearance.thinking true
/set execution.max_jobs 2
/set packages.command.timeout 5m
/set packages.rift.side_width 0.45
/set clipboard []
```

the active provider/model capacity is special: `/set context` saves a model-specific override, while the root `context` field in the file remains the automatic local budget. `/set model` changes the current model; `/model` also exposes the picker. use `/think` to choose only capabilities advertised by the current backend.

settings are applied after validation. shell executable, initial directory, environment and scrollback changes take effect when a shell starts; restart a running one to apply them. the size and the keys of the shells change at once; a new `packages.rift.share_key` holds from the next text that is read. approved jobs retain the launch settings shown at approval. changing a default does not rewrite past sessions or migrate variable files.

settings under `packages` belong to the package they name, which says what they accept; `/settings` lists them. an option you give a package in `init.lua` holds at every start, whatever the file says.

these settings moved to packages in version 5:

| before | now |
| --- | --- |
| `execution.mode`, `execution.auto_share` | `packages.approval.mode`, `packages.approval.share` |
| `execution.command_timeout`, `execution.foreground_wait` | `packages.command.timeout`, `packages.command.wait` |
| `terminal.overlay_width`, `terminal.overlay_height`, `terminal.split_width` | `packages.rift.scratch_width`, `packages.rift.scratch_height`, `packages.rift.side_width` |
| `terminal.share` | `packages.rift.share` |
| `keys.terminal_overlay`, `keys.terminal_split`, `keys.terminal_unfocus` | `packages.rift.scratch_key`, `packages.rift.side_key`, `packages.rift.unfocus_key` |
| `appearance.latest_user` | `packages.statusline.latest_prompt` |
| `keys.agent_next`, `keys.agent_previous` | `packages.agents.next_key`, `packages.agents.previous_key` |
| `keys.output_share`, `keys.output_editor`, `keys.job_cancel` | `packages.tasks.share_key`, `packages.tasks.editor_key`, `packages.tasks.stop_key` |
| `environment.scope` | `packages.veil.scope` |
| `keys.env_edit`, `keys.env_new`, `keys.env_remove`, `keys.env_scope` | `packages.veil.edit_key`, `packages.veil.new_key`, `packages.veil.remove_key`, `packages.veil.scope_key` |

a file that still has the old names is read as if it had the new ones, and written that way when a setting is saved; the file as it was is kept beside it first, as `config.yaml.v4` for one of version 4. where it shared everything unasked, `packages.rift.share` is on too. a changed `keys.output_share` becomes `packages.rift.share_key` as well, a changed `keys.output_follow` stays for a request that is being written and becomes `packages.tasks.follow_key` as well, and a key such as `<A-t>` or `<F5>` that mapped `terminal.overlay` or `terminal.side` in every mode the key of that shell, in place of the usual one; any other mapping of them runs `/terminal` for the shell used last. a time over 24 hours becomes 24 hours. the two times are for commands of the assistant: a command you run yourself, and a tool that runs as a job, have 10 minutes. lua code that uses an old name stops with an error that gives the new one.

`appearance.response_status` is gone: what the assistant does stands in the bottom row only. a file that has it loads without it; lua code that sets it stops with an error.

## bounds

| field | accepted values |
| --- | --- |
| `context`, `reply_limit` | zero or a positive integer |
| `threads` | 0–512; zero leaves inference threads to ollama |
| `temperature` | 0–2 |
| `terminal.scrollback` | 0–100000 |
| `terminal.background`, `terminal.foreground` | `inherit`, `theme` or a quoted color: `#rrggbb`, `default` or `0` to `15` |
| `appearance.background` | `theme` or `inherit` |
| `leader` | `space` or one character |

execution bounds are in [execution](execution.md#limits-and-recovery). provider-specific fields are in [providers](providers.md). every default action is listed in [keybindings](keybindings.md) and [config.example.yaml](config.example.yaml), and the default leader sequences in [keybindings](keybindings.md#leader-sequences).

`keymaps` adds mode-specific sequences in vim notation over the default actions. `key_timeout` controls prefix waiting. `/keymaps` shows effective mappings; [keybindings](keybindings.md#mode-specific-mappings) covers modes, actions and directional window remaps. invalid mappings do not replace the running configuration.
