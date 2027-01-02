# using wraith

[getting started](getting-started.md) covers what wraith needs and how to install it. change the editor, shell or provider in `~/.config/wraith/config.yaml`.

```sh
make install
ollama pull hf.co/filvyb/Qwen3.5-9B-heretic-v2-GGUF:Q5_K_M
wraith
```

wraith starts a local ollama server when its configured loopback connection is refused, then loads the selected model before you send anything. it reuses an existing server and leaves that shared server running on exit. `/model` also loads a newly selected local model immediately. API and CLI backends use their own connection checks; see [providers](providers.md).

## input and navigation

write a prompt and press `ctrl+s`. enter inserts a newline. escape enters normal mode; `i` returns to insert mode. normal-mode `:w` sends the draft. `ctrl+e` or `/edit` opens the prompt in your editor; save and exit to send the edited draft. leaving without saving keeps the draft unsent, and an empty file sends nothing.

you can send while the assistant is working. a prompt sent during a reply, a compaction or a running block is queued: it is listed under the live reply, the status line counts it, and it is sent with the next model call, after the answer to any tool the assistant just used. an open approval is answered first. up to 32 prompts can wait at once; a further one stays in the draft. queued prompts are never dropped: the cancel key or `/cancel` returns them to the draft, and so does a failed reply, a failed compaction or declining to compact. `/clear`, `/resume` and editing an earlier message wait until the queue is sent or returned, and quitting treats a queued prompt as an unsent draft.

commands work while the assistant is working too; none is refused because a reply is being written. what only concerns you happens at once: `/help`, `/jobs`, `/history`, `/context`, `/pin`, `/remember`, `/export`, `/mode`, and the pickers of `/model`, `/think`, `/provider` and `/settings`. a change to what the model is or is sent is taken at once and applied when the reply is finished, because the reply being written was asked for under the old state: `/model`, `/think`, `/provider`, and `/set` of anything but an appearance, key, terminal or package setting. the status line says `applies when this response is finished`, and each waiting change is listed under the live reply as `◇ after this response · model = …`; asking again for the same setting replaces what was waiting. the rest of the turn then runs under the new state: after a model change the assistant waits for the new model to load and goes on by itself. `/compact` and sharing output wait a little longer, until the reply and the command it may be waiting on are done. `/reload` and `/bare` also wait while the assistant is about to be asked again, so that no turn is caught between two of its requests. `/clear`, `/resume`, `/restore`, `/retry` and editing an earlier message replace the chat the reply belongs to, so they stop the reply first, the way `/cancel` does, keep what it had written, and then run. the external editor is taken the same way and follows the turn by itself: it takes over the terminal, so it opens once the reply is finished, and is listed under the live reply while it waits. a block you run yourself starts at once. an extension's chain of actions that asked for the editor is stopped; the editor still opens.

in insert mode, up/down browse submitted prompts and slash commands from the current directory. returning below the newest entry restores your draft and cursor. when typing a new slash command, arrows select completion candidates instead. enter chooses a completion immediately; no send step is required. the candidates draw as a strip of at most five rows directly above the prompt, with the position when more match than fit. the same list follows the `:` command line: it opens with every command, narrows as you type, tab completes the highlighted name and enter runs it. an exact name such as `:q` or `:w` always runs as typed. wraith's own commands that need an argument, such as `/pin` and `/set`, leave room for it. an extension's command that takes one, such as `/shroud`, runs on enter once its name is typed in full, and leaves room when the name is completed from a part of it or with tab. tab completes a command name. command names and completion are case-sensitive; unknown names leave the input available for correction.

if a command cannot be accepted, its input and editing state remain available. a full plugin queue or a changed copied view reports the reason so you can retry. after a plugin command is accepted, its callback can still fail; that error does not replace anything you have typed since submission. see [plugin command dispatch](plugins.md#mappings-and-commands).

`/settings.appearance` opens a category directly. subcommands appear in completion only after an exact command name and a dot, such as `/settings.`. settings and model pickers support `/` filtering, arrows or `j/k`, and one enter to select the highlighted result. `?` explains the selected setting.

press tab to focus the conversation. its themed cursor supports motions, visual selection, yanks and search. `/` searches the focused buffer: draft text when the prompt is in normal mode, or saved prompts and replies when the conversation is focused. matches are highlighted, the cursor moves onto the result, and `n`/`N` selects the next/previous match.

`ctrl+e` on a user message asks to fork before editing. accepting retains the earlier turns in a new session and puts that message back in the draft. newer messages disappear from the fork; the original conversation remains saved. your files can stay as they are or go back to what they were at that prompt; see [edit and fork](sessions.md#edit-and-fork). editing an assistant response archives its original text first.

## the status line

the status line below the prompt says what the workspace is doing, in the manner of lualine: the mode, the git branch of the working directory, the agent you went into, agents at work of all there are and those that ask you, what the reply is doing, commands that still run, the [mode](execution.md#modes), the thinking level, the provider with its logo, the model, and how much of the context is taken and left.

```
 INSERT   main │ agents 1/2  thinking           auto │ think high  ✻ claude │ fable-5  2.7k/200k · 99% left
```

it is drawn by the `statusline` package, which ships with wraith and loads through Shroud. its sections, components, separators, colors and position are options, a component can be a function of your own, and `enabled = false` leaves the line out; its readme has all of it. the provider's logo is a picture in kitty and ghostty and a glyph in any other terminal; `logos = "glyph"` keeps it a glyph everywhere. every color of the line is the theme's or is worked out from it, as light and as colorful as the theme's own: the thinking level, the mode, and the logo, which is painted in its brand's hue at the theme's strength (`logo_colour = "brand"` keeps the brand's own colors). by default the sections end in the arrows of a patched font; `separators = "plain"` draws bars any font has. the package also draws the single header row with wraith's name, the provider or shown agent and the title. the model stays in the status line; no id appears by default. `corner = { "title", "id" }` includes it explicitly. `corner = false` in the package's options keeps the header as wraith draws it. with `tips` on, the row of keys is above the prompt.

while the shown assistant works, the latest sent user message appears below the header. click it to jump to its exact source without changing your draft. the row hides at rest, after stopping and while approval is required. the statusline package draws it: `packages.statusline.latest_prompt` turns it off, in `/settings` too, and its option `latest_prompt = { label = " › ", width = 80, style = { foreground = "muted" } }` says how it looks; width counts Unicode code points including the final ellipsis.

## keys

| area | defaults |
| --- | --- |
| prompt modes | `esc`, `i`, `a`, `I`, `A`, `o`, `O`, `v`, `V` |
| movement | `h j k l`, arrows, `w b e`, `W B E`, `0 ^ $`, `gg G`, `{ }`, `%`, `f F t T ; ,`, `ctrl+d ctrl+u` |
| editing | `d c y` with motions, `dd cc yy`, `>> <<`, text objects, `x X s S D C`, `r`, `J`, `~` |
| text objects | `i` inside or `a` around: `w`, `"`, `'`, `` ` ``, `( ) b`, `{ } B`, `[ ]`, `< >`, `p`, after `d c y > <` or in visual mode |
| yanks | `Y` whole line; `ye` to word end; `yf,` through comma; `yf(` through opening parenthesis |
| find operators | `df(`, `dfe`, `de`, and corresponding change/yank operators |
| repeat, undo and register | `.`, `u`, `ctrl+r`, `p`, `P` |
| search | `/`, enter, `n`, `N`, `*`, `#` |
| counts | prefixes such as `10j`, `100k`, `2ye` |
| message selection | `[` and `]` |
| thinking, activity row | `za` or click its header |
| blocks | `<leader>b`, `/blocks`, or enter on a command under the cursor |
| leader menu | space; configurable nested sequences with hints |
| shells | `alt+e` scratch shell in the middle of the screen, sized from the whole window; `alt+s` shell beside the conversation; `ctrl+\` returns focus; from the `rift` package |
| shell normal mode | escape twice; vim motions, visual selection and search; `i` returns to the shell |
| output sharing | `ctrl+g` in tracked output or a shell's normal mode; hidden in tracked output when auto sharing is enabled |
| quit | `q` in normal mode, or `ctrl+q` globally |

visual selection in prose copies the selected text. touching a command block selects and copies the entire command, without its frame or markdown fence. yanks populate the prompt register and call the configured clipboard helper. the default is `wl-copy`; use `xclip -selection clipboard` on X11 or an empty array for internal-register-only copies.

this is a modal editor, not a complete embedded neovim instance. marks, named registers and plugins belong in the external editor. `[`, `]` and `za` are conversation actions rather than a claim to implement every vim command.

## commands

| commands | purpose |
| --- | --- |
| `/reload` | validate and replace YAML and Lua configuration; keep the previous runtime on failure |
| `/bare` | go on without `init.lua` and any package until the next `/reload` or start; asks first |
| `/help`, `/h`, `/?`, `/keymaps` | show commands, active mappings and action names |
| `/provider [name]` | choose or directly select a backend |
| `/login [profile]`, `/logout [profile]` | sign a `chatgpt` profile in through the browser, or out |
| `/model [id]` | choose a model and, sideways on its row, its thinking level; or set a model directly |
| `/think [value]` | set the thinking level; without a value it opens the models, where the level is chosen |
| `/settings[.category]`, `/set key value` | configure behavior and appearance |
| `/context`, `/compact [notes]`, `/cancel` | inspect, compact with optional notes on what to keep, or cancel model work and stop the agents |
| `/mode [blocks\|manual\|auto\|dangerous]` | show or choose how the assistant runs things |
| `/pending` | open the approval or compaction question the assistant is waiting to ask |
| `/instructions`, `/remember text` | persistent preferences across chats, read from `instructions.md` each time; an edit is kept aside when that file changed meanwhile |
| `/pin text`, `/pins`, `/unpin number` | exact per-chat facts; `e` edits and `d` removes in the pins picker; [a key](keybindings.md#mode-specific-mappings) can pin a selection |
| `/blocks`, `/history`, `/jobs` | code actions, the commands wraith has kept, and what runs or ended last |
| `/background` | let the assistant go on without what it is waiting for, such as a long command |
| `/theme`, `/theme NAME\|none` | show the [themes](themes.md) and use one; from the `themes` package |
| `/undo` | put the files the assistant changed in its last turn back as they were; from the `quill` package |
| `/file-recovery` | inspect interrupted captured changes and explicitly choose their recovery |
| `/todo`, `/todo add text`, `/todo clear` | open the assistant's task list, add a task to it or empty it; from the `tasks` package |
| `/env`, `/env edit`, `/env conversation\|directory\|global` | [private variables](private-variables.md) and what is said of them; from the `veil` package |
| `/skills`, `/skills NAME arguments`, `/skills LINK` | the [skills](skills.md) there are, have the assistant use one, or see those at [a link or in a folder](skills.md#skills-from-a-link-or-a-folder); `/NAME arguments` does as well where no command has the name; from the `skills` package |
| `/edit`, `/edit-response` | editor handoff or user-message fork |
| `/clear` | create a clean conversation while keeping the original |
| `/resume [id]` | resume from the current directory |
| `/archives`, `/restore filename` | recover an archived source into a new chat |
| `/export [path]`, `/retry` | export markdown or retry interrupted generation |
| `/terminal scratch\|side`, `/terminal-restart scratch\|side` | show or hide a shell, or restart it; from the `rift` package |
| `/quit`, `/q` | exit |

## sessions and launch arguments

plain `wraith` opens a new conversation. `wraith a prompt to prepare` places positional text in the input without sending it. `--new` is not supported because new sessions are the default.

```sh
wraith --resume
wraith --resume SESSION_ID
wraith --provider openai --model MODEL_ID
wraith --theme dusk
wraith models
wraith sessions
wraith doctor
wraith config
wraith export SESSION_ID > chat.md
```

both `/resume` and `--resume` open a searchable picker when no id is supplied. sessions belong to their original working directory; symlink aliases resolve to the same directory. a different-directory id reports the original path and opens a fresh chat. an invalid id reports `invalid session id` and opens a fresh chat. old sessions without recorded directories remain exportable but cannot be silently assigned to a directory.

flags precede prompt text or subcommands. `--config-dir`, `--data-dir` and `--cache-dir` provide isolated storage. one interactive writer owns each data directory. `--demo` and `--snapshot` use sample content without model calls or saved changes.

older sessions without an original directory can still be exported. export uses the current directory and retained variable journal for redaction without assigning the session a directory or enabling resume.

see [keybindings](keybindings.md) for leader sequences and remapping, [sessions](sessions.md) for forks and recovery, and [troubleshooting](troubleshooting.md) for failure cases.

## launch reference

| option | behavior |
| --- | --- |
| `--resume [id]` | choose a directory-scoped session, or resume its id |
| `--session id` | explicit id form of resume |
| `--provider name` | choose a configured profile |
| `--model id` | choose a model for the launched conversation |
| `--theme name` | draw this start in another [theme](themes.md) |
| `--config-dir path` | override config and private-variable storage |
| `--data-dir path` | override sessions, jobs and input history |
| `--cache-dir path` | override recovery and temporary editor storage |
| `--demo` | open read-only sample content without model calls |
| `--snapshot` | print one ansi demo frame and exit |
| `--width`, `--height` | snapshot columns and rows; defaults 110 and 34 |
| `--version` | print the build version |
| `--help` | print flag help |

`models`, `sessions`, `doctor`, `config` and `export` are noninteractive subcommands. any other positional text becomes the initial draft. `--snapshot` clamps its dimensions to the app minimum of 50 by 18. development builds identify as `dev`; release packaging embeds the tag version.

## rendered replies

replies render headings, emphasis, inline code, fenced blocks, lists, quotes, links and tables. a title is colored apart from the sections under it. a table column is aligned as its separator row says (`:---`, `:---:`, `---:`), a column of numbers is aligned to the right by itself, and a cell that is nothing but a verdict (`critical`, `high`, `medium`, `low`, `yes`, `no`, `pass`, `fail` and the like) is colored by what it says. a quote that starts with `[!WARNING]`, `[!CAUTION]`, `[!NOTE]`, `[!TIP]` or `[!IMPORTANT]` is led by that word in color. the assistant is told to use these when several things share attributes or are compared, and to answer a short question plainly. fenced commands retain their own selection boundaries and editor actions. long content wraps to the available conversation width, including beside the side shell. terminal control sequences from model text are filtered before rendering.

while a reply has not begun, the notice row above the prompt and the status line say what it waits for: `connecting` until the request is delivered, then `waiting for the model`; a local ollama says `loading the model` or `reading the prompt`, whichever it is doing. `thinking` shows as soon as the provider says the model reasons, also where it sends no text of it.

while the model writes a request, its row below the text of the answer shows the tool, subject and recent received text. `appearance.preview_lines` chooses 0–20 recent lines, with 3 by default. previews show up to eight requests. enter on a row or click it to open the internal fullscreen viewer. the viewer follows incoming text until you navigate; visual selection and unfinished commands hold the text you started on. `:q` returns to the conversation or its waiting permission menu. viewing grants no permission. yanking a request row in the conversation copies its whole received body; the fullscreen viewer supports precise selections.

thinking is a separate section, collapsed by default. the `appearance.thinking` setting shows or hides it across the conversation, while `za` or clicking a header toggles one section. `/think` changes generation effort instead. thinking is only what the provider marks as thinking in the stream: a thinking block of claude, a reasoning item of chatgpt, the reasoning field of ollama and of compatible endpoints. nothing in the answer's own text is ever taken for it. when the provider shares the text, the row reads `▸ thought for 12s` and unfolds; when it reports that the model thought and keeps the text, the row reads `◦ thought for 12s` and has nothing to unfold; while a reply still thinks, only the row at the bottom says so, `thinking · 4s`, and the thinking there is so far unfolds from `▸ thought`. where a provider does not say when thinking starts, the time runs from the first thinking it sends. a thought with nothing in it to read has no row.

what wraith itself adds to a conversation draws as an activity row, never as a message: `⎿ ran go test ./... · exit 0 · 4.2s`, `⎿ read job 3f2a1c9e · lines 1-80 of 412 · running`, `⎿ job 3f2a1c9e finished · exit 0 · sleep 60`. a row is indented, muted and led by `⎿`, so it cannot be taken for the assistant's words. everything the assistant writes until you speak again reads as one answer under one `WRAITH` header, and headers are numbered in order. a row sits directly under the text that led to it, with a blank line before the text that follows. a row or a list item too long for the screen wraps under its own text, not back at the edge; on a screen too narrow to give the indent away it wraps at the edge. a row is one line until you open it: it says how many lines of output or of a page are folded under it, and `za` or a click on the row unfolds them with the reason the assistant gave for the command and its job, the output file when the row does not hold the whole output, and the directory when it is not the one commands run in now. a request is drawn as a command block with its reason only until it is answered; after that the row stands for it. a job has one row: `running` while it works, replaced by the row of its result when it ends. when the assistant gave the command a title, the row leads with it: `⎿ verify the file · cat hi · exit 0`. where the assistant's words first give the id of a job of the conversation, the job's name is written beside it in bold, **verify the file** `3f2a1c9e`; ids inside code are left as they are. a call of a model tool reads as the tool and what the call is about, `⎿ agent · map the parser · running` and then `⎿ agent · map the parser · done · 10.7s`, not as its arguments. only rows and thinking are drawn muted, never the assistant's own words; thinking stays folded under its own header unless `appearance.thinking` is on. an error, a non-zero exit, who stopped a command, withheld output and a truncated capture always stay on the row. how a command ended is said once: a command that failed reads by its exit code, `⎿ ran make · exit 2 · 1.5s`, one that was stopped or timed out has no exit code to show, and an error is written only when it says more than that. where wraith tells the assistant something in words meant for it, such as that you declined a command or asked for a change to it, the row says it to you in your own terms, `⎿ you declined the command rm -rf build`, and opening the row shows what the assistant was told. `[` and `]` pass over a step that draws nothing of its own.
