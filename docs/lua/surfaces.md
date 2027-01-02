# buffers, windows and presentation

extensions can create shared text buffers, tiled or floating views, typed presentation regions and modal pickers. the host owns rendering and input. Lua callbacks publish text and styles; they never run from the render loop.

[configuration and lifecycle](../plugins.md) · [native input mappings](../keybindings.md) · [managed services](services.md)

## open a workspace buffer

```lua
wraith.commands.create("notes", function()
  local buffer = wraith.buffers.create({
    name = "review notes",
    editable = true,
    lines = { "scope", "", "findings" },
  })
  wraith.buffers.set_keymap(buffer, "buffer.normal", "<Space>f", { keys = "G" })
  wraith.windows.open(buffer, { position = "right", width = 48, focus = true })
end, "open review notes")
```

open another window with the same buffer id to share text and undo history. cursor, scroll, search, mode and selection belong to each window. default Vim splits preserve that relationship. closing a window gives the keys back to where they were before it had them, the prompt included; a closed shell always gives them to the prompt. closing a window keeps its buffer; deleting a buffer closes every view of it.

read-only buffers accept motions, search, visual selection and yank. editable buffers also accept insertion, deletion, replacement and undo. buffer mappings inherit conversation mappings outside insert mode. local mappings take precedence. mouse clicks focus the topmost view and place its rune cursor when mouse support is enabled.

## buffers

| API | result |
| --- | --- |
| `buffers.create(options)` | opaque buffer id; options: `name`, `editable`, `lines`, `spans` |
| `buffers.list()` | metadata: id, owner, name, revision, text revision, line and byte counts |
| `buffers.get(id)` | detached text, styles, effective mappings and metadata |
| `buffers.get_lines(id, start, stop)` | bounded page with `lines`, `start`, `next` and metadata |
| `buffers.set_lines(id, start, stop, lines, revision)` | replace a line range; return new revision |
| `buffers.set_spans(id, spans, revision)` | replace the caller's style layer; return new revision |
| `buffers.delete(id, revision)` | delete the buffer and its views |
| `buffers.native("prompt")` | native prompt projection id, or `nil` before activation |
| `buffers.native("conversation")` | native transcript projection id, or `nil` before activation |

`get(id)` returns the whole stored buffer; use `get_lines` when bounded reads matter. setters also apply the shared Lua argument limits: 32 levels, 16,384 values and 1 mib of string data per argument. build larger buffers through bounded incremental edits.

all names above are under `wraith`. indexes are zero-based. line ranges are half-open: `[start, stop)`. use `-1` for the current end. an empty replacement deletes that range. a buffer always retains at least one line. `get_lines` returns at most 1 mib of complete lines; continue at `next` until reaching the requested end or `line_count`.

`revision` is optional. omitting it uses the revision visible to that callback. supply a saved revision when applying a result computed from earlier text. a mismatch rejects the edit instead of replacing newer work. replacing the whole text without a revision, with `0` and `-1`, always goes ahead in a buffer the user cannot edit, and so do the styles set after it in the same callback: a page drawn twice in a row shows the later drawing. text, styles and local mappings advance the buffer revision; `text_revision` advances only when text changes.

user edits update the canonical store and all visible views. cursor positions after an external edit rebase through the changed range. insertions at an anchor leave that anchor before the inserted text; deleted anchors clamp to the replacement start. overlapping visual selections collapse. external text replacements reset incompatible undo history; unchanged text and style updates retain it.

### local mappings

```lua
wraith.buffers.set_keymap(buffer, "buffer.normal", "r", function()
  wraith.notify("refresh requested")
end, "refresh this view")
wraith.buffers.set_keymap(buffer, "buffer.normal", "x", { keys = "dd" })
wraith.buffers.del_keymap(buffer, "buffer.normal", "r")
```

`set_keymap(id, mode, keys, target, description, revision)`, behind `wraith.capabilities.buffer_keymaps`, accepts an action name, callback or `{keys = "native sequence"}`. `del_keymap(id, mode, keys, revision)` hides local overrides for that sequence. use `noop` to consume a built-in binding. a mapping for `<C-c>` replaces what that key does while the window has the keyboard, except in a shell, where it always interrupts the program. the actual native prompt and transcript use `prompt.*` and `chat.*` modes. generic windows use `buffer.*` modes, including windows opened on a native projection.

mapping and decoration layers belong to the caller, even when another package created the buffer. unloading the caller reveals earlier live layers. unloading a referenced callback owner removes mappings targeting it. text edits clear decorations because their old ranges no longer describe the same text.

### the output of a job

behind `wraith.capabilities.job_buffers`, a buffer created with the whole id of a job shows that job's output under its own lines, and wraith keeps it the same as the output while a window shows it:

```lua
local buffer = wraith.buffers.create({ name = "output", job = job.id, lines = { "$ " .. job.command } })
local window = wraith.windows.open(buffer, {
  kind = "float", position = "center", width = 88, height = 20, focus = true, follow = true,
})
```

- the user reads, searches and copies it as any read-only buffer, with private values as they were printed. the package does not get the text: `lines` are its own, and it can change them. [`jobs.output`](workspace.md#commands-and-output) reads lines of an output.
- the newest 8 MiB are shown. of an output longer than wraith keeps that is its start and its end, with a note of how much is missing between them, while the job runs as well as after it.
- `follow = true` in a window keeps the cursor at the end. any motion of the user ends it, and `windows.configure` starts it again. otherwise the line under the cursor stays where it is, also when the start of a long output moves on. text that is being selected stays as it is until the selection ends.
- its keys are those of any buffer, and its modes `buffer.normal`, `buffer.visual` and `buffer.search`.

### native projections

read native ids from a `ready` callback or later. the prompt projection supports revision-checked text edits. the conversation projection is read-only; it contains role labels and message text rather than the styled transcript. opening either projection in another window uses the generic buffer renderer.

native projections are bounded to the latest 1 mib, 100,000 lines and 64 kib per line. unsupported controls are removed. `truncated = true` means the projection is incomplete or lossy; an incomplete prompt cannot be edited through this API. native projections cannot be deleted. presentation regions can replace native prompt and welcome rendering without replacing their input ownership.

## styles and text

```lua
wraith.buffers.set_spans(buffer, {
  {
    start = { line = 0, column = 0 },
    ["end"] = { line = 0, column = 5 },
    style = { foreground = "accent", bold = true },
  },
})
```

columns count Unicode runes, not bytes or terminal cells. spans are half-open and must stay within existing text. rendering expands partial combining or joined grapheme ranges to whole display cells. later overlapping spans take precedence. tabs occupy four-column stops while the canonical text retains its tab rune.

styles support `foreground`, `background`, `bold`, `italic` and `underline`. colors accept `#rrggbb`, `default` or `"0"` to `"15"` for the terminal's own, an empty inherited value, or these theme keys:

`bg`, `fg`, `muted`, `accent`, `second`, `border`, `warn`, `variable`, `hint_quit`, `hint_refresh`, `hint_cancel`.

as a foreground, `bg` is what text on a color is drawn in, also where the theme draws no background of its own. text whose style names no background stands on the one of the theme.

buffer lines must contain valid UTF-8. newlines separate lines; tabs are allowed within them. raw terminal escape sequences and other controls are rejected. managed process and filesystem APIs preserve bytes. call `wraith.ui.decode(bytes)` explicitly before displaying binary output; it replaces invalid UTF-8 and removes controls except tabs and newlines. it does not interpret terminal escape sequences as styling.

## windows

| API | behavior |
| --- | --- |
| `windows.open(buffer, options)` | reserve an opaque owned view id |
| `windows.get(id)` | detached owned view configuration and cursor |
| `windows.configure(id, options, revision)` | merge options into an owned view |
| `windows.focus(id, revision)` | focus an owned view |
| `windows.close(id, revision)` | close an owned view |
| `windows.list()` | native snapshot views and owned views |

owned window ids are strings. existing native conversation ids are numbers. `windows.split("horizontal" or "vertical")`, numeric `windows.focus(id)` and numeric or omitted `windows.close(id)` retain their native behavior. use an opaque id with `get` and `configure`. without a revision an owned view is configured, focused or closed as it is when the host takes that in, and closing one that is gone already does nothing: a key pressed twice in a row closes the page and is no error. what `configure` does not name stays as it is by then, such as a cursor the user moved meanwhile.

window options:

| field | meaning |
| --- | --- |
| `kind` | `split` or `float`; default `split` |
| `position` | `right`, `left`, `above`, `below` for a split, default `right`; `center` for a float, behind `wraith.capabilities.window_center`, which the host keeps in the middle of the conversation body at any terminal size, ignoring `row` and `column` |
| `relative_to` | another live tiled owned window; omitted means current tiled view |
| `width`, `height` | cell dimensions; zero gives automatic split sizing; a float needs each, or its ratio |
| `width_ratio`, `height_ratio` | behind `wraith.capabilities.window_ratios`, a share of the conversation body between 0 and 1: a float keeps that share at any terminal size, a split takes it when it is placed and keeps what the user resizes it to |
| `area` | behind `wraith.capabilities.window_area`, what a float is measured in and centred on: `conversation`, the default, or `screen`, the whole screen, where the float is drawn over the prompt and the rows under it as well |
| `row`, `column` | nonnegative floating offsets within the conversation body, or within the screen for a float of that area |
| `title` | frame label; otherwise use the buffer name |
| `focus` | request focus for this operation |
| `follow` | keep the cursor at the end of [the output of a job](#the-output-of-a-job) |
| `cursor` | `{line = 0, column = 0}` in rune coordinates |
| `mode` | `normal` or `insert`; insertion requires an editable buffer |
| `buffer_id` | change the displayed buffer with `configure` |

opening a view or changing its buffer applies the requested cursor and mode with fresh selection, search and scroll state. another view of that buffer shares text and undo, not navigation. configuring the same buffer preserves its transient view state unless cursor or mode changes.

changing kind or placement moves the existing view. requested split sizes adjust the nearest matching divider and respect minimum visible sizes. terminal resize clips floats and may hide split branches until space returns. user divider changes update owned window geometry. `focus` is an operation request, not persistent focus state. window `mode` records normal versus insertion cursor behavior; visual selection and search remain transient state in each view.

questions about a call, editors and modal dialogs retain input ownership. focus requests that would replace them fail. regions do not take keyboard focus; their links dispatch existing actions on a completed mouse click.

## presentation regions

```lua
local header = wraith.regions.create({
  slot = "header",
  lines = { "review workspace" },
})
wraith.regions.set(header, { lines = { "review workspace · ready" } })
```

`regions.create(options)` returns an id. `regions.get(id)` returns its frame. `regions.list()` returns metadata. `regions.set(id, options, revision)` merges frame fields; `regions.delete(id, revision)` removes it. without a revision both apply to the region as it is when the host takes them in, so a frame drawn by a timer and a removal made by an event cannot reject one another; a frame that arrives after the removal is dropped. pass a revision only to refuse the edit when the region changed since you read it.

| slot | placement |
| --- | --- |
| `header` | the complete first application row; one line. replaces the native header, including its model and the [status values](workspace.md#the-status) at its right end |
| `footer` | the bottom row, below the prompt, reserved only while a footer owner exists, including an empty publication. key tips and command or search entry use a separate row above the prompt when active. [the status](workspace.md#the-status) has the title and the id for an extension that draws them elsewhere |
| `status` | the right corner of the compact native header, replacing editing status. only the first published line appears; a second is accepted for compatibility. status values published for the header remain visible and model visibility follows `appearance.header_model` |
| `sidebar` | right edge of the conversation body; `width` from 1 to 120 |
| `body` | passive overlay with positive `width` and `height`, optional `row` and `column` |
| `welcome` | centered within empty native conversation views; optional `width` |
| `prompt` | up to four published presentation lines between the host prompt borders; input stays native. published blank rows keep their positions, with at least one editable row reserved. lines beyond the effective prompt row cap (`appearance.prompt_max_lines`, including its adaptive default and screen constraints) are clipped; native overflow controls are hidden until the region unloads. `appearance.prompt_border` controls the borders for native and plugin content alike |
| `context` | behind `wraith.capabilities.context_region`, up to one full-width line beneath the header. `{ "" }` reserves one blank row, and empty `lines = {}` none |
| `activity` | behind `wraith.capabilities.activity_region`, up to six lines between the conversation and the prompt; the conversation gives up as many rows as the region has lines, and gets them back when the lines go |

`wraith.capabilities.compact_header` identifies the one-row header layout. a footer alone does not hide the native model; publish a complete header to control that row.

frames use `lines` and the same typed `spans` as buffers. the newest live region wins a replacement slot; removing it reveals the previous owner. body overlays compose in creation order. sidebar width reduces conversation space without shrinking the prompt. frames clip to available space and remain below dialogs and floating windows.

behind `wraith.capabilities.region_links`, clickable region text uses `links = { { start = 0, ["end"] = 5, action = "message.jump", argument = id } }`. header, footer and context accept at most 32 nonoverlapping links on their single line. positions are zero-based, half-open rune columns and must fall on whole grapheme boundaries. the action must already be registered and fit 128 UTF-8 bytes; its argument is at most 8192 UTF-8 bytes without NUL. omitted links remain on a patch; `links = {}` clears them. changing text must leave retained ranges valid, or clear/update the links in the same patch. links have their own bounded payload, separate from the text-byte limit. clicks act on release at the pressed cell. movement, changed frames or commands, switching conversations, resizing, unloads and covering dialogs cancel the click. only visible source cells are clickable, including expanded tabs; padding and clipped glyphs are not. `appearance.mouse` gates links, and command completion or a modal retains input priority.

## pictures in text

behind `wraith.capabilities.images`, `wraith.images.create({ data, columns, rows })` places a small picture, such as a logo, in the text of a region or a buffer. `data` is base64 of a png of at most 64 kib and 1024 by 1024; `columns` and `rows` are the cells it is drawn across and down, 1 to 8, and `rows` is 1 unless given. the answer has `text`, the cells that stand for the picture's first row, `lines` for every row, and `foreground`: put the cells in your text and draw them with a span in that color, which is how the terminal knows which picture they are.

```lua
local picture = wraith.images.create({ data = logo, columns = 2 })
local mark = picture and picture.text or "◇"
wraith.regions.create({ slot = "footer", lines = { mark .. " claude" }, spans = picture and {
  { start = { line = 0, column = 0 }, ["end"] = { line = 0, column = 6 }, style = { foreground = picture.foreground } },
} or {} })
```

the answer is nil in a terminal that draws no pictures, so draw a glyph there. wraith draws pictures in kitty and ghostty, through the kitty graphics protocol and its unicode placeholders, and not under tmux; `WRAITH_IMAGES=1` turns them on in another terminal that supports both, `WRAITH_IMAGES=0` turns them off. a cell of a picture is three characters, the placeholder and two marks, so a span over two cells covers six. the same picture at the same size is kept once, and a workspace holds at most 32.

## select and input

```lua
wraith.ui.select({
  { id = "ports", label = "ports", detail = "review service exposure" },
  { id = "http", label = "http", detail = "review application behavior" },
}, { title = "work area" }, function(ctx)
  if not ctx.data.cancelled then
    wraith.notify(ctx.data.item_id)
  end
end)

wraith.ui.input({ title = "review note", initial = "" }, function(ctx)
  if not ctx.data.cancelled then
    wraith.notify(ctx.data.value)
  end
end)
```

select items can also be strings. explicit ids must be unique. `j/k` or arrows move; `/` filters labels and details; Enter accepts the first matching item without an extra confirmation. the callback receives `value`, `item_id` and the original one-based `index` in `ctx.data`.

input starts in insert mode. Escape enters normal mode, then cancels when pressed again. Enter or Ctrl+S accepts. native Vim editing, search, selection and yank use the buffer input scopes. picker native-input mappings use `picker`. dialog callbacks receive `cancelled = true` on cancellation, optionally with a `reason` such as `busy`.

requests resolve once. callbacks run only while their runtime and owner remain alive. unloading or replacing the owner closes its dialog and discards its callback. opening a dialog while another modal owns input returns a cancelled result instead of stealing focus. ordinary workspace actions cannot submit or alter the hidden conversation draft while a dialog owns input.

### a dialog of a call

inside a [gate](extensions.md#gates), a tool's `prepare` or a tool that is answered in place, a dialog is a question of the conversation that made the call, behind `wraith.capabilities.dialog_questions`. it is not refused with `busy` while the user types: it waits until input is free or `/pending` opens it, covers the rest of the screen, and is shown with the name of the agent when an agent made the call.

```lua
wraith.gates.add("ask_first", function(ctx)
  local id = ctx.invocation.id
  wraith.ui.select({
    { id = "allow", label = "allow" },
    { id = "reject", label = "reject", detail = "end the turn" },
  }, { title = "allow " .. ctx.data.tool .. "?", label = "tool approval", safe = "reject" }, function(answer)
    if answer.data.item_id == "allow" then
      wraith.invocation.finish(id, { decision = "allow", asked = true })
    else
      wraith.invocation.finish(id, { decision = "stop", asked = true })
    end
  end)
end)
```

- `label` is what the status line and `/pending` call it, the title without one.
- `row` lets it wait as a line of the conversation instead of opening by itself.
- `safe` is the item it starts on when it had to wait and opens by itself, so that a key meant for something else decides nothing.
- `body = { lines, spans }` is what the choice is about, with the [spans](#styles-and-text) of a buffer. it is drawn above the items, wrapped without losing a character, and cut with a count of what is missing where the screen has no room. private values in it are colored as such.
- `view = { title, text }` on an item shows a text in full, with search and selection, when the item is chosen. leaving it returns to the item. your callback does not hear of it.
- `edit = { text, language }` on an item, behind `wraith.capabilities.editor_open`, opens a text of at most 512 KiB in the user's editor when the item is chosen. a changed text answers the dialog with the item and `ctx.data.text`. when nothing was changed or the editor failed, the dialog stays and your callback does not hear of it. an item has a `view` or an `edit`, and the texts of a dialog take at most 1 MiB together.
- `view = { title, change = true }` and `edit = { change = true }`, behind `wraith.capabilities.tool_change`, are for a call whose tool [named the file it changes](extensions.md#looking-before-a-call-is-decided-on). the first shows the file before and after side by side. the second opens the new text, up to 1 MiB, in a file with the extension of the real one; when it was changed the dialog is answered with `edited = true`, and the workspace keeps the text until a gate takes it with `change = true`. only a gate can ask that: once the call runs its change is allowed as it is. for any other call the dialog is cancelled with a `reason`.
- `enter` names an item with a `view` or an `edit` that enter on the `row` chooses at once.
- `hint` replaces the line that says what the keys do.

items with the ids `yes` and `no` are also chosen with `y` and `n`, wherever the cursor is.

show what the user decides on: a dialog that only says `allow?` asks for a decision nobody can make. all of these are for a dialog of a call: anywhere else the dialog is cancelled with a `reason`. a conversation asks one thing at a time, so a second dialog of the same call is cancelled as `busy`. one opened by the callback of the first takes its place at once. only the user's keys reach such a dialog, as `config.yaml` and `init.lua` map them: a mapping of another package counts for nothing while an item is chosen, and `wraith.input.feed` never does.

the dialog goes with the call: when the turn is stopped, the packages are loaded again, a gate is gone or the time of the tool is over, it closes and its callback does not run. waiting for the user does not stop the clock, so a tool that asks should be `long`. a callback that raises an error ends the call's question too, and a gate that failed refuses the call.

## lifecycle, errors and limits

setup can create buffers, windows and regions. creation reserves ids immediately but becomes visible only after configuration and host layout validation succeed. setup dialogs are scheduled after activation. explicit native projections become available at `ready`.

within a callback, reads include its own staged changes and what earlier callbacks sent that is not on screen yet, so a page can be drawn again or closed right after it was opened. changes to one page are taken in as the callbacks ran: one that gets to the host ahead of an earlier one waits for it, and is dropped when the page is refused. what a callback does after a command that takes long, such as `commands.run("model")`, comes late, and so do later changes to the same page; closing a window and a new frame of a region do not wait. errors discard uncommitted changes and reservations. after a successful callback, the host applies effects in order. each mutation checks runtime ownership and its expected revision. an earlier effect that has already committed is not rolled back if a later host effect fails. unrelated typing and cursor movement do not invalidate explicit surface edits; stale target revisions still do, and moving the cursor in a window makes a new revision of that window, which rejects only an edit that names an older one.

objects belong to their creating package instance. unloading it closes its windows, buffers, regions and dialogs and restores a live native view when needed. trusted packages can read or edit another package's explicitly supplied ids. these are lifetime guards, not a security sandbox.

| resource | limit |
| --- | --- |
| owned buffers | 64; 4 mib each; 16 mib total |
| buffer lines | 100,000; 64 kib per line |
| owned windows | 64, also subject to the workspace window cap |
| regions | 32; 256 kib and 200 lines per frame; narrower slot limits apply |
| select items | 1,024; 256 kib total; label and detail each 4 kib |
| input text | 64 kib |
| body of a select | 200 lines; 256 kib |
| views of a select | 1 mib together |
| pending callbacks | 128 shared with scheduled callbacks |

release unused objects explicitly. surface storage does not consume managed process, HTTP or timer worker slots.

## text change events

`wraith.events.on("buffer_changed", callback)` receives `ctx.data.buffers`, the complete current metadata index. compare `id` and `text_revision` with your previous index. missing ids were removed. this is a resynchronization event, not an edit log; several edits may become one delivery. styling and mappings do not trigger text events. the host retains the latest index when the callback queue is full and retries on the next update. there is no source attribution or promise to deliver each intermediate edit.

`ctx.surfaces` contains the current buffer, window and region metadata indexes. the compatibility `ctx.prompt` mirror is limited to 32 kib, with `ctx.prompt_truncated` marking an incomplete prefix. `ctx.argument` is limited to 8 kib with `ctx.argument_truncated`. recent message content shares a 64 kib budget. native buffers provide paged access to their bounded projections. an explicit prompt replacement over 1 mib is rejected before the actual draft changes.

startup registration accepts at most 128 surface mutations and 8 mib of encoded mutation data in total, including metadata and repeated replacements. accepted startup records and their preview are released after installation, including when the plugin registers no callbacks. live buffers and windows remain available.
