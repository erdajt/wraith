# keybindings

normal-mode `:q` closes the focused conversation window, exiting when only one remains. `:qa`, `:quit` and the configured quit key exit the app. closing one of several windows keeps your draft in the prompt they share. a nonempty draft blocks leaving: use `:w` to send, `:wq` to save the draft and quit, or `:q!` / `:qa!` to discard it. `:q!` empties that prompt also when it closes only one window. a save failure keeps the app open; partial streamed replies are preserved on exit.

bindings depend on focus and mode. the native header shows the editing mode and, at its right end, the [mode](execution.md#modes) of the `approval` package; the active cursor shows focus. key hints above the prompt use your configured keys. quit and close hints are red, refresh hints blue, and cancel or reject hints yellow. custom palettes can change those colors.

`:` for a command and `/` for a search are one mode of their own, COMMAND, next to INSERT, NORMAL and VISUAL. what you type stands in the row above the prompt, in a page that covers that row in the last row of its frame, and in a preview in its last row. enter runs it, escape leaves, and so does backspace once nothing is left; `ctrl+w` takes back a word and `ctrl+u` everything. the filters of menus and pickers belong to those and are no mode.

## prompt

the mouse wheel scrolls the conversation pane under the pointer without moving input focus. `appearance.mouse_scroll_lines` sets rows per step (3 by default, 1–20). scrolling away from the tail holds that reading position during incoming output; returning to the tail or moving the transcript cursor by key resumes normal follow behavior.

conversation row clicks act when you release the left button on the same cell. sent user prompts open their edit menu; live requests open their preview; waiting rows open their permission menu. moving starts a text selection and never opens the row, even if you return to the starting cell. typing or replacing the target cancels a held click. a click never approves a waiting request by itself.

dragging highlights whole visible characters and copies them on release, without moving the pane's scroll position or your unsent draft. `appearance.mouse_auto_copy = false` keeps the selection for `y` instead; user mappings still apply. mouse selection copies only the selected text, including portions of code blocks. tables copy as tab-separated fields; wrapped lines retain their original separators. decorations, gutters and covered text are excluded. a changed source, moved viewport, new input or changed window overlays cancel it. covered cells cannot be selected. stable streamed appends preserve the original text; a reflow or replaced request requires a new selection. capture is limited to 512 visible rows, 4096 fragments and 1 MiB of text and source dependencies; an oversized view can still be clicked normally.

the prompt spans the screen above the statusline, or at the bottom when no statusline is loaded. it starts with one editable row between full-width top and bottom borders and grows to `appearance.prompt_max_lines` (zero uses one third of the screen), leaving room for the conversation. the borders do not count toward that cap; `appearance.prompt_border = false` removes them. there are no side borders. `↑N` and `↓N` count hidden wrapped rows; click either to jump to that edge without moving the editor cursor. native editor input resumes cursor-follow. `prompt.scroll_top` and `prompt.scroll_bottom` expose these viewport actions for custom mappings. a plugin that replaces the prompt controls the content between these borders instead. unused notice, command and footer rows return their space to the conversation. command and search entry always stay visible; key hints use a row only with tips enabled.

| key | action |
| --- | --- |
| `ctrl+s` | send the draft |
| enter | insert a newline; choose a visible slash completion |
| escape | enter normal mode |
| `i`, `a` | insert before or after the cursor |
| `I`, `A` | insert before the first word of the line or at its end |
| `o`, `O` | open a line below or above |
| `v`, `V` | character or line visual selection; `o` goes to its other end, `s`, `~`, `p` and `P` change what is selected |
| `:w` or `:w!` in normal mode | send the draft |
| `:wq` in normal mode | save the draft and quit |
| `ctrl+e` | edit externally; saving sends the draft, leaving without saving keeps it |
| up/down in insert mode | recall submitted prompts and slash commands |
| tab | switch to the conversation; complete a slash command when completion is active |
| `q` or `:q` in normal mode | close the focused conversation window, or quit the last |

recall is scoped to the launch directory. moving past the newest recalled entry restores the unsent draft and cursor. private-variable assignments and provider-setting commands are excluded from recall.

## motions and operators

| keys | behavior |
| --- | --- |
| `h j k l`, arrows | move by character or line |
| `w b e`, `W B E` | word and whitespace-delimited word motions |
| `0`, `^`, `$` | line start, first nonblank character, line end; after `$` moving up and down keeps to the ends of the lines |
| `gg`, `G` | buffer start or end, or the line a count names |
| `{`, `}` | paragraph motions; `d}` from the first word of a line takes whole lines, and from within one stops before the line break |
| `%` | matching delimiter |
| `f<char>`, `F<char>` | find a character forward or backward |
| `t<char>`, `T<char>` | move just before or after a found character |
| `;`, `,` | repeat the last of these, onward or back |
| `/`, enter, `n`, `N` | search, accept, next and previous match; `d/word` deletes up to the match. in the conversation `y/` only searches |
| `*`, `#` | search for the word under the cursor as a whole word, forward or backward; `n` goes on in that direction. `/\<word\>` is the same search typed |
| `ctrl+d`, `ctrl+u` | move down or up by half of what is shown; `ctrl+f`, `ctrl+b` by all of it |
| `10j`, `100k`, `2ye` | repeat motions or operators with a count |
| `y`, `yy`, `Y` | yank a motion, the current line, or the current line |
| `ye`, `yf,`, `yf(` | yank through a word end, comma or opening parenthesis |
| `d`, `c` | delete or change a motion |
| `dd`, `cc`, `D`, `C` | delete/change a line or through its end |
| `dj`, `dk`, `dgg`, `dG` | delete whole lines: with the next or the one before, up to the first or the last |
| `d%` | delete a pair of brackets with what is in it |
| `de`, `dfe`, `df(` | delete through a word end, next `e` or opening parenthesis |
| `diw`, `caw` | operate on a word, or around it with the blanks beside it |
| `di"`, `da'`, ``ci` `` | text in quotes on the line, or around it with the quotes |
| `di(` or `dib`, `da{` or `daB`, `ci[`, `ci<` | what the nearest pair of brackets around the cursor holds, or with the brackets; a count takes a pair farther out, and outside of any the next pair is taken |
| `dip`, `dap` | a paragraph, or with the blank lines after it |
| `viw`, `va(` | select a text object; again selects the next word or paragraph, or the pair around |
| `ctrl+v` | select a block of columns; `$` takes every line to its end, `o` and `O` go to the other corner and the other side. `d`, `c`, `r`, `~`, `>` and `<` change it on each line, `D` and `C` to the end of the lines |
| `I`, `A` in a block | type before or behind it on each line, once escape ends typing; `I` leaves out lines that end before the block, and `A` fills them up with blanks |
| `y`, `p`, `P` with a block | copy it, and put it beside what is there, one line under the other; over a block, text from one line goes on each of its lines |
| `:s/old/new/` | replace the first match on the line, see [substitution](#substitution) |
| `Qa` … `q`, `@a`, `@@` | record keys as macro `a` and type them again, see [macros](#macros) |
| `>>`, `<<` | indent lines by four spaces or back; `>` and `<` also take motions and text objects, and a selection, where a count says how often |
| `x`, `X`, `s`, `S`, `r` | remove, substitute or replace text |
| `J`, `~` | join lines with one space, or change case |
| `.` | repeat the last change with the text typed in it; a count takes the place of the one it had. a change of a selection selects again with the same keys, as nvim 0.13 does |
| `3i`, `2A`, `3o` | write what is typed until escape that many times |
| `u`, `ctrl+r` | undo or redo; a change and all the text typed with it are one step, a cursor key while typing begins another |
| `p`, `P` | paste the internal register after or before the cursor, or in the place of a selection, which `p` takes into the register |

read-only buffers accept navigation, text objects and yanks, not destructive edits. in the conversation text objects follow `y`: `i` in its visual selection goes to the prompt. `;` and `,` repeat the last character search of the window there; `*` and `#` belong to the prompt and to buffers. a leader set to one of these keys keeps it. this is a documented modal editor, not a complete vim implementation. use the external editor for plugins, marks and named registers. a block counts characters, as `j` and `k` do: beside tabs and wide characters its edge is not straight. the conversation has no blocks, and neither `J` nor `gv` is one of its keys. `.` forgets a change that something else than your keys interrupted, such as a recalled prompt or a completion.

### substitution

`:s/old/new/` works in the draft and in buffers for editing, on the line of the cursor or on a range before the `s`: `%` for all lines, `3`, `2,5`, `.`, `$`, `.,$` and `-1,+2`. with a selection `:` begins with `'<,'>`, its lines, which every other command leaves out. any mark that is no letter, digit, blank or one of `- . _ ! " | \` can take the place of `/`. all changes are one step of undo, `.` does not repeat them, and the row for notices says how many there were.

| part | what is read |
| --- | --- |
| flags | `g` all matches on a line, `i` without regard to case, `I` with it, `n` only count |
| pattern | as in vim: `\(` `\)` `\\|` `\+` `\=` `\{1,3}` `\{-}` `\<` `\>` `\s` `\d` `\w` `\n` and sets such as `[a-z]`; `\c` ignores case. after `\v` it is a regular expression of go. an empty one is the last search |
| replacement | `&` or `\0` the match, `\1` to `\9` its groups, `\r` a line break, `\t` a tab |

case matters here, other than in a search. `\<` and `\>` know ascii words only; `\<` has to stand before a letter of a word or a `.`, and `\>` after one, so `\<foo\w*\>` and `\<.` work, and `\<` alone or `.*\>` say that they are not supported. lookaround, `\zs`, `\ze`, back references in a pattern, `\=`, `\u` and the flag `c` are not supported and say so.

### macros

`Q` and a letter from `a` to `z` begin to record what you type in the draft or a buffer for editing, and `q` or `Q` in normal mode ends it; the mode in the top row says `recording a` meanwhile. `@a` types it again, `@@` the last one once more, and a count says how often: `99@a` goes on until a key fails, such as `j` on the last line, a search or `f` that finds nothing, or `:s` without a match. macros can call each other and work in every buffer. all that one does is one step of undo. they are kept until wraith exits, and hold what you typed, not what you copied: these letters are no registers.

only editing and `:s` are recorded. sending, the leader, other commands and what a completion fills in are not. when you send a private command from the draft, such as `/set providers.openai.api_key`, what the recording holds so far and every macro typed in that draft are forgotten. one that goes on for more than a second or 100000 keys is stopped, sooner in a long text, and the row for notices says so; `u` takes back what it did.

`q` closes the window here when nothing is recorded, so `Q` records. for the keys of nvim map `q` to it, and close with `:q`:

```lua
wraith.keymap.set("prompt.normal", "q", { keys = "Q" })
wraith.keymap.set("buffer.normal", "q", { keys = "Q" })
```

## conversation

press tab to focus the transcript. `/` searches previous prompts and replies; it highlights matches and moves the cursor to them. `n` and `N` repeat the search. prompt search works on the draft instead when that buffer has focus in normal mode.

`[` and `]` select messages. `za` toggles the selected thinking section or [activity row](usage.md); clicking its header does the same. thinking is stored separately from the assistant's answer and uses the theme's muted color.

visual selection yanks prose character by character. if a selection touches a command block, the whole command is copied without fences or decoration. enter on a command opens its editor. enter on a file change waiting in blocks mode opens its proposed text in your configured editor; click or `/pending` opens its permission menu. enter on other waiting requests opens their question. enter on an assistant message offers its blocks. `/blocks` opens the block list directly.

`enter` or `ctrl+e` on a user message offers editing in the draft or your configured editor, in a new conversation, keeping your files or restoring the changes wraith recorded since that prompt. accepting copies only the earlier messages and puts the selected prompt in the draft without sending it. the original conversation remains saved. saving from this historical-prompt editor persists the draft without sending, with the cursor and the mode where you left them; ordinary `/edit` keeps its save-and-send behavior. an editor failure leaves the new branch available, and saved edits that cannot be applied are retained at the reported temporary path.

if your current draft is nonempty, it opens fullscreen first; `:q` returns to choices that default to cancel. explicitly replacing it saves that draft with the original conversation in `/resume`. changed messages, new input and queued prompts cancel stale edit requests.

editing belongs to your own conversation; while it has tracked agents, the request is refused and you must retry after they finish. it cannot branch a watched agent. assistant edits archive the original before replacing its text.

### conversation windows

with conversation focus or the prompt in normal mode, press `ctrl+w`, then a key:

| key | action |
| --- | --- |
| `s` | split above and below |
| `v` | split side by side |
| `h j k l` | focus a window to the left, below, above or right |
| `w` | cycle visible windows |
| `c` | close this window; quit when only one remains |
| `o` | keep only this window |
| `=` | equalize sibling sizes |
| `+`, `-` | grow or shrink height |
| `>`, `<` | grow or shrink width |

`ctrl+w ctrl+s` and `ctrl+w ctrl+v` also split while control stays held. the [lua window profile](examples/lua/windows.lua) adds `ctrl+h/j/k/l` navigation across the conversation and prompt in editing and navigation modes. `ctrl+j` from a bottom pane enters the shared prompt; `ctrl+k` from the prompt returns to its previous pane. this profile assigns those control keys to navigation even in insert mode. focus and resize actions update the panes without adding a status notice.

these windows show the same conversation. each keeps its own cursor, scroll, search and selection. a window that takes the focus shows its cursor at once, at the top of what it shows when it had none yet. the prompt, thinking expansion and messages remain shared. `ctrl+w c` and `:q` close the focused window; `:qa` closes all windows. raw terminals and prompt insert mode keep their own `ctrl+w` behavior.

a window that shows the end of the conversation goes on with what is written, with or without the cursor in it. one that is scrolled up keeps its place while the cursor is in it or it holds a selection, and shows a small `↓ new response` mark at its foot: a click on the mark or `G` takes it to the end. with the cursor elsewhere, the oldest window on screen is brought down to a new reply and the other scrolled-up windows keep their place and show the mark.

splits need at least 24 columns and 4 rows per window. resizing can temporarily hide siblings while keeping the focused window visible; expanding restores their layout. there can be at most 32 windows. clicking conversation text focuses that window and positions its cursor.

streaming leaves frozen views in place. wrapping and thinking expansion retain source positions. forks and compaction move removed positions to the nearest retained message and clear selections that include removed content. clearing or resuming a session resets every window's navigation. table values retain their cell positions when a table becomes a narrow field list.

## menus, output and terminals

| area | keys |
| --- | --- |
| pickers | `j/k` or arrows, `/` filter, enter select, escape close |
| settings | `?` explain selected option, `e` edit config |
| pins | `e` edit (`keys.pin_edit`), `d` remove (`keys.pin_remove`) |
| private variables, from the `veil` package | enter what is said of one, `n/e` editor, `g` scope, `d` remove; [settings](configuration.md) |
| skills, from the `skills` package | enter read a skill or a file of it, space select, `u` use, `a` allow, `t` let it do what it asks for, `x` off or on, `s/S` state everywhere or in the project, `i` new or from a link, `e` edit, `m` rename or copy, `U` update, `p` pin, `d` delete, `f` words, `o` order, `r` read again, tab discover, `?` all keys, `q` back or close; [settings](configuration.md) |
| discover, from the `skills` package | enter read a skill or open a bundle, space select, `i` install, `f` words, `c` categories, `F` filters, `o` order, `b` bundles, `x` stop, `r` ask again, tab the skills you have, `?` all keys, `q` back or close; [settings](configuration.md) |
| full approval preview | vim motions, `/` search, `v`/`V` select, `y` yank; `:q` returns without deciding |
| full diff | both sides scroll together; `tab` selects the other side, including on narrow terminals |
| generating preview | `alt+x` or click `reject` to stop the unfinished response (`keys.preview_reject`); none of its unfinished requests execute. `alt+r` or click `request change` (`keys.preview_revise`) stops generation and focuses the draft; send your revised instructions to continue. `ctrl+t` follows the text as it is written (`keys.output_follow`) |
| job output | `ctrl+t` follow as it is written, `ctrl+o` open in the editor, `ctrl+x` stop, `ctrl+g` share with the assistant, `r` read the state again, `q` or escape close (`packages.tasks`); every vim motion keeps its meaning |
| history of commands | `enter` output, `x` stop, `/` search, `q` or escape close |
| page of agents | `alt+a` toggle; `enter` open, `x` stop, `r` refresh, `q` or escape close (`packages.agents`) |
| your conversation and its agents | `alt+l` next, `alt+h` previous; `gt`, `gT` in the conversation (`packages.agents`) |
| task list | `alt+t` toggle; `a` add, `e` edit, `x` done or pending, `s` active or pending, `dd` delete, `J`/`K` move, `C` clear done, `q` or escape close |
| page of jobs | `alt+j` toggle; `enter` output, `f` follow, `e` editor, `x` stop, `b` background, `r` refresh, `q` or escape close |
| scratch shell | `alt+e` toggle |
| side shell | `alt+s` toggle |
| live shell | `ctrl+\` return focus to the prompt |
| shell scrollback | `shift+pageup`, `shift+pagedown` |
| shell normal mode | escape twice within the key timeout; `i`, `a`, `q` or escape returns to the shell |

preview action keys follow user mappings. plain keys do not trigger an action while typing a search or `:` command, or completing a vim motion. rejection applies to the whole unfinished response; detached jobs keep running. if saving the cancellation fails, the conversation waits until you send a prompt or use `/retry` to save and continue.

the shell keys come from the `rift` package, which ships with wraith; its options rename or remove them. live keys go to the shell except the quit key and rift's own. a mapping in mode `terminal` is tried first, and holds its keys back from the program until it completes, another key follows or `key_timeout` passes. in normal mode the text is a snapshot; `r` reads it again. see [shells](terminals.md) for staging and lifecycle details.

## leader sequences

space opens hints in normal mode. press the sequence shown in the menu, or `/` to filter it.

| sequence | command |
| --- | --- |
| space `a` | agents |
| space `b` | blocks, from the `rune` package |
| space `e` | edit |
| space `h` | help |
| space `i` | instructions |
| space `j` | jobs, from the `tasks` package |
| space `m` | models |
| space `p` | pins |
| space `r` | history, from the `tasks` package |
| space `s` | settings |
| space `t` | think |
| space `c a` | archives |
| space `c c` | compact |
| space `c e` | edit-response |
| space `c n` | clear |
| space `c s` | sessions |

## remap

```yaml
leader: ','
bindings:
  s a: settings.appearance
  s e: settings.execution
keys:
  send: ctrl+s
  quit: ctrl+q
  editor: ctrl+e
  setting_help: '?'
```

`bindings` is added to the default leader sequences, in `config.yaml`, with `/set bindings` and in `init.lua` alike:

- the same sequence replaces the default: `m: provider`
- one that begins a default or goes on from it takes its place: `c: compact` removes `c c`, `c n` and the others under `c`, and `s a` above removes `s`
- `false`, or no command, removes the default: `t: false`
- `default_bindings: false` leaves only your own

`/set bindings.t false` changes a single one, also of the defaults. `/settings` and `wraith.config.get("bindings")` show what you wrote, without the defaults under it. a line that only repeats a default, as wraith once wrote them all into the file, makes room for a sequence of yours like the default itself, and is a default again when you delete it. before version 7 of `config.yaml` the map replaced the default ones; a file of an earlier version that lacks some of them gets `default_bindings: false`, so its keys stay as they were. a file without `version` counts as current.

a package's own leader key stays where your map leaves room for it. spaces separate sequence keys. two of your own where one begins the other are rejected. `keys` maps named actions to terminal key strings; see the [complete defaults](config.example.yaml) for every action. use native editor mappings below to remap vim motions.

yanks fill the internal register immediately, even if the external clipboard helper fails. feedback counts Unicode code points, including a retained linewise newline in the register; the system copy omits that final newline. success reports `N characters copied`; disabled or failed system copying reports the register destination. external copies run one at a time, retaining only the newest waiting selection. leaving the conversation or receiving newer feedback suppresses an old completion notice. use `clipboard: [wl-copy]` on wayland, `clipboard: [xclip, -selection, clipboard]` on x11, or `clipboard: []` for internal copying only. choose bindings your host terminal actually forwards.

### mode-specific mappings

`keymaps` uses vim notation and named actions. it applies after default bindings. `/keymaps` lists the effective mappings and descriptions. this maps directional focus to your keys while retaining the default split chords:

```yaml
key_timeout: 750
keymaps:
  - {mode: chat.normal, keys: '<C-h>', action: window.left}
  - {mode: chat.normal, keys: '<C-j>', action: window.down}
  - {mode: chat.normal, keys: '<C-k>', action: window.up}
  - {mode: chat.normal, keys: '<C-l>', action: window.right}
  - {mode: chat.normal, keys: '<Space>sa', action: command.settings.appearance}
```

editor modes use a surface and state, such as `prompt.insert`, `chat.normal` or `output.visual`; the full list is below. `command`, `search`, `picker`, `output` and `terminal` are also accepted; `terminal.copy` still loads and no longer fires, since a shell's normal mode is a `buffer`. `command` holds after `:` and after `/`; `search`, and more exactly a mode such as `chat.search`, holds only after `/` and takes precedence there. `*` explicitly applies everywhere. counts retain the current normal or visual mode, so `2H` can apply a mapped motion twice. pending operators and literal targets use their own modes. raw shells and insert mode have no window-chord delay unless you map keys there.

`<C-w>v` means control-w followed by v. `<A-e>`, `<S-Tab>`, `<Space>`, `<CR>`, `<Esc>`, arrows and function keys are supported. literal characters retain case; `<lt>` means a literal less-than sign. a sequence can contain up to 16 keys. terminals may send control-h for Backspace, control-i for Tab and control-m for Enter, so some combinations cannot be distinguished.

`key_timeout` is 50–5000 milliseconds. an exact mapping with longer children waits for another key, then runs at timeout. an unmatched sequence falls back to configured workspace bindings before reaching its original editor. fallback window chords keep their prefix across key presses; expired prefixes replay once. escape cancels a pending sequence. changing focus or installing new mappings discards pending keys. `ctrl+q` and `ctrl+c` remain direct quit/cancel fallbacks; control-c still interrupts a focused shell.

window actions are `window.split_horizontal`, `window.split_vertical`, `window.left`, `window.down`, `window.up`, `window.right`, `window.next`, `window.close`, `window.only`, `window.equalize`, `window.grow_height`, `window.shrink_height`, `window.grow_width` and `window.shrink_width`. directional workspace actions are `focus.left`, `focus.down`, `focus.up` and `focus.right`; they include the shared prompt. the `message.jump` and `message.edit` actions take a message ID from the [workspace query](lua/workspace.md) to jump or open sent-prompt edit choices within the shown conversation. `window.focus_id` and `window.close_id` take the number of a window on the conversation. `selection.pin` pins what is selected in the conversation or the draft, as `/pin` does, up to 64 kib. a code block that a keyboard selection touches is pinned whole, of one selected with the mouse only what is highlighted. a line that holds a [private value](private-variables.md) is pinned whole as it was written, with the reference in place of the value, also when you selected a part of it. where such a value runs over several lines, or a row shows a shortened one, nothing is pinned and the notice says so. it has no key of its own:

```yaml
keymaps:
  - {mode: chat.visual, keys: '<C-p>', action: selection.pin}
  - {mode: prompt.visual, keys: '<C-p>', action: selection.pin}
```

map it in `chat.normal` as well for what you select with the mouse.

other workspace actions are `prompt.send`, `editor.open`, `focus.next`, `app.quit`, `app.quit_force`, `app.save_quit`, `window.close_force`, `operation.cancel` and `noop`. every listed slash command has a `command.NAME` action, including settings categories. bind `noop` to consume a sequence without running an operation.

Lua can register the same mappings with `wraith.keymap.set(mode, sequence, action_or_function, description)`. custom commands use `command.NAME` actions and appear in completion. see the [plugin API](plugins.md) and [runnable example](examples/lua/init.lua).

conflicting legacy `keys` entries are rejected after normalizing key names. explicit `keymaps` entries override defaults in their mode. mappings cannot replace an active approval dialog or send a draft from another input surface. editor handoffs retain buffered input until the editor returns; focus changes discard stale sequences.

### native editor mappings

Lua mappings can use `{keys = "<Esc>"}` or another native sequence instead of an action. YAML uses `input: "<Esc>"` with no `action` field. these mappings preserve counts and bypass recursive mapping lookup. full examples and input APIs are in [plugins](plugins.md#native-vim-mappings).

`prompt`, `chat`, `output` and plugin `buffer` surfaces support `.normal`, `.visual`, `.operator`, `.argument` and `.search`. prompt and editable plugin buffers also support `.insert`. [buffer-local mappings](lua/surfaces.md#local-mappings) take precedence over global buffer modes and follow their package owner's lifetime. pending counts remain in normal or visual mode. literal find/replace targets and text-object selectors use argument mode. legacy `output` and `search` mappings remain fallbacks; exact surface modes take precedence. `terminal.copy` mappings are still accepted and no longer run: a shell's normal mode is a buffer, so map `buffer.normal`. so is the output of a job: `output.*` is what reads a change or a draft. raw shell input uses `terminal` and never accepts native editor sequences.
