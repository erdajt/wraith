# workspace services

[Lua configuration](../plugins.md) · [buffers and views](surfaces.md) · [managed services](services.md) · [example packages](examples.md) · [package manager](packages.md)

workspace queries read native conversations, commands and metadata without blocking the interface. callbacks run on the Lua worker with a fresh workspace snapshot. these APIs are for trusted local plugins. reading command output does not share it with the model, with one exception the host polices itself: a query made [for the assistant](#queries-made-for-the-assistant).

## queries

```lua
local query = wraith.jobs.list({ limit = 40 }, function(ctx)
  if not ctx.data.ok then
    wraith.notify(ctx.data.error.message)
    return
  end
  for _, job in ipairs(ctx.data.result.page.items) do
    wraith.notify(job.status .. ": " .. job.command)
  end
end)

wraith.workspace.cancel(query)
```

all methods take an options table and callback, then return an opaque query ID. invalid options raise a Lua error before work starts. setup-time queries wait for `ready`; callback-time queries start after their effect reaches the host.

| method | options | result |
| --- | --- | --- |
| `sessions.list` | `session`, `directory`, `cursor`, `limit` | paged session metadata and current session |
| `sessions.get` | `id`, `directory` | one session's metadata |
| `sessions.messages` | `id`, `revision`, `from`, `limit` | message summaries |
| `sessions.message` | `id`, `revision`, `index`, `field`, `from`, `limit` | one message text window |
| `sessions.words` | none | [what the user asked for](#ask-the-model), inside a gate |
| `jobs.list` | `session`, `directory`, `all`, `cursor`, `limit` | paged command metadata and live jobs |
| `jobs.get` | `id`, `session`, `all` | one command's metadata |
| `jobs.output` | `id`, `session`, `revision`, `from`, `pattern`, `regex`, `ignore_case`, `before`, `after`, `limit`, `shared` | bounded output page and command metadata |
| `jobs.start` | `command`, `shell`, `directory`, `environment`, `title`, `timeout_ms`, `share_output`, `own`, `data`, `writes` | the id of the job it started |
| `jobs.forget` | `id` | the id of an ended job of the package that nobody is to be told about |
| `jobs.share` | `id` | `sharing`, or `known` when the assistant has the output already |
| `conversations.tell` | `session`, `text`, `shown`, `detail`, `facts`, `wake`, `asked`, `key` or `job` | `told` or `known`, once the conversation is saved with it |
| `conversations.create` | `parent`, `label`, `text`, `copy`, `notice` | the `id` of the conversation it started and of its `run` |
| `conversations.send` | `session`, `text`, `interrupt` | what the prompt met and the id of the `run` it belongs to |
| `conversations.stop` | `session`, `asked` | `stopping`, or `resting` when it did nothing |
| `jobs.stop` | `id`, `session`, `asked` | whether a running job was asked to stop, and its metadata once it ended |
| `standins.fill` | text, language | a text with [private values](extensions.md#filling-them-in) in it |
| `terminals.list` | none | every shell's buffer, name, dimensions and status |
| `terminals.text` | `buffer`, `shared` | what a shell has printed, as lines |
| `blocks.list` | none | the code blocks of the assistant's answers |
| `blocks.get` | `id` | the text of one |
| `model.ask` | `messages`, `format`, `max_tokens`, `timeout_ms` | what the model answered |
| `editor.open` | `text`, `language` | what the user made of a text |
| `terminals.paste` | `buffer`, `text`, `direct` | whether a shell has a text on its line |

prefix each method with `wraith.`. pass `{}` when no options are needed. unknown fields are rejected. session and command IDs use the native 24-character lowercase hexadecimal format. omission of a session ID selects the current conversation; command IDs are required for direct command reads.

callbacks receive either:

```lua
ctx.data = { id = query_id, kind = "jobs.list", ok = true, result = result }
ctx.data = { id = query_id, kind = "jobs.list", ok = false,
  error = { code = "stale_revision", message = "..." } }
```

error codes include `cancelled`, `deadline`, `not_found`, `withheld`, `wrong_directory`, `stale_revision`, `limit`, `busy` and `io`. `busy` says that as many queries run as can at once: ask again a little later. [`model.ask`](#ask-the-model) adds `held` and `provider`, and [`editor.open`](#a-text-in-the-users-editor) `failed`, `too_large` and `refused`. [`terminals.paste`](#a-text-on-the-line-of-a-shell) uses `refused` and `busy`. [`conversations.*`](#run-a-conversation) adds `resting`, `loading`, `refused`, `busy` and `draft`. inspect the message for the failed record or bound. unreadable catalog records appear in `page.errors`; they do not silently disappear or stop later pages.

## catalog pages

`sessions.list` defaults to the current directory and leaves out conversations that another conversation started; pass `session` to list the ones that session started instead. `jobs.list` defaults to the current session, including its commands executed in other directories. explicit `session` and `directory` filters are mutually exclusive. an explicit directory selects commands by their execution directory, and `all = true`, behind `wraith.capabilities.jobs_all`, every command there is. comparisons resolve directory aliases when possible.

```lua
{
  page = {
    items = {}, errors = {}, next = "opaque cursor", complete = false, examined = 4,
  },
  active = {},
}
```

`active` contains captured live records on the first page only. merge by `id`, preferring live records over persisted records. records come the last written first, and those of one page are sorted by the time they started or, for conversations, were updated.

`limit` defaults to 40 and allows 1 through 100. a page ends when it has that many items, is 160 KiB large or took half a second, so one with fewer items, or none, can still have `next`: continue until `complete`.

continuation tokens are single-use and bind the runtime, package owner, provider invocation, and filter. they expire after two idle minutes. the first page settles which records there are: one saved later is not listed, one removed meanwhile is passed over.

`workspace.cancel(query_id)` cancels a pending query and closes its unconsumed continuation. after a cursor advances, ownership moves to the next query ID. cancelling an older page does not close the newer page. use this when a view stops loading early. foreign owners cannot cancel each other's queries. unloading the owner or closing its provider invocation also closes its queries and continuations.

## conversations

session metadata contains `id`, `title`, `directory`, `model`, `provider`, `created`, `updated`, `message_count`, `draft_bytes` and `revision`. the revision identifies transcript content, roles, edits and interruption flags. it does not track unrelated title or draft changes. a conversation started by another one has that one's id in `parent` and its name in `label`; the one that started it lists `children`, each with `id` and `name`. `run` is the last work [a package gave it](#run-a-conversation).

`sessions.messages` uses a zero-based message index in `from`, with 40 entries by default and 100 maximum. its result contains `items`, `revision`, `next` and `complete`. each item has `index`, `id`, `role`, `preview`, `content_bytes`, `thinking_bytes`, `edited` and `interrupted`. a role is `user`, `assistant` or `notice`; a notice is a row wraith wrote itself, such as a job receipt, a command result, a decline or a terminal snapshot. previews are at most 1 KiB. append-only updates preserve existing message identities; edits and compaction can replace them.

wraith's `message.jump` action accepts an item's `id` and focuses that exact message in the shown conversation, using the current conversation pane or the first available one. it preserves draft text and holds the position while that pane has the cursor; navigation or returning to the end resumes following. stale addresses and messages without a visible row leave navigation unchanged. it never opens another conversation. these addresses fingerprint content at a session and index; identical replacements at the same index are indistinguishable and are not an operation-ownership token.

`message.edit` accepts the same ID for an actual user prompt and opens the native draft/editor fork choices, including restoring files to that prompt when its checkpoint allows it. it preserves the original conversation and requires explicit confirmation before replacing a nonempty draft. the edit request also captures conversation, input and archive ownership, then revalidates after stopping a response. saving a historical prompt in the configured editor keeps a durable, unsent draft; changed input or ownership rejects the result and retains saved text at the reported editing path. no prompt is sent automatically. this operation belongs to the user's own conversation, with no tracked agents remaining beside it (retry after they finish); watched agent prompts cannot be branched. see [conversation keys](../keybindings.md#conversation).

`sessions.message` requires the expected `revision` and a zero-based `index`. `field` is `content` by default or `thinking`. `from` is a UTF-8 byte offset; `limit` defaults to 16 KiB and allows up to 64 KiB. its result is `{ revision, text, next, complete }`. offsets must fall on UTF-8 boundaries. chunks end on complete runes. a limit too small for the next character returns an error.

stored session reads enforce the active directory. `sessions.get` can explicitly select another directory. native resume behavior and its directory checks are unchanged by these read APIs.

## commands and output

command metadata includes `id`, `session`, `directory`, `command`, `shell`, `source`, `started`, `finished`, `status`, `exit_code`, `error`, `stopped`, `background`, `agent`, `share_output`, `output_hidden`, `observed_bytes`, `captured_bytes`, `truncated` and `revision`. metadata excludes captured output and private environment assignments. `jobs.get` adds `output_file`, behind `wraith.capabilities.jobs_file`, the path of the file with the whole output, for a job that shares it: the assistant may be told where to look for what a page left out.

`jobs.get` and `jobs.output` resolve live jobs before saved records. commands belonging to the current session remain readable when their execution directory differs. other-session commands must match the active directory, unless `jobs.get` is given `all = true`, behind `wraith.capabilities.jobs_all`.

pass `session` to name the conversation a job must belong to; any other job answers `not_found`. the `id` may then be the first six characters or more of the job's id, which the host completes when exactly one job of that conversation begins with them, or the session id of a conversation that one started, which stands for the job that conversation works for.

`jobs.start`, behind `wraith.capabilities.jobs_start`, runs a command as a job and answers with `{ id, share_output }` once it started. the job belongs to the conversation whose call the tool is answering. started anywhere else, also in a gate or an event handler, it belongs to the one on screen. a `prepare` cannot start one, as its call may still be declined. it is listed in `/jobs`, keeps its output in a file, counts toward `execution.max_jobs`, goes on after `/reload` and ends when wraith quits. use `wraith.process.start` for a process that belongs to the package and its load instead.

```lua
wraith.jobs.start({ command = "go test ./...", title = "test everything",
  data = { purpose = "check" } }, function(ctx)
  if ctx.data.ok then wraith.notify("started " .. ctx.data.result.id) end
end)
```

`wraith::NAME` in `command` is filled in and quoted by the workspace, so the package does not need the value. what is left out comes from the settings, or from what the call was prepared with. `data` is at most 2 KiB of json: it is saved with the job and comes back as `data`, beside `owner`, the name of the package. the assistant can read the output only with `share_output = true`, and it never sees `data`. nobody is asked before the command runs: a package is code you trust, and a tool runs only after its call passed the [gates](extensions.md#gates).

`own = true`, behind `wraith.capabilities.jobs_own`, says that the user runs this command by hand, for example one they picked from a reply. it is the user's job then and not the package's: wraith shows its output, says how it ended, and gives the output to the assistant only where the package that decides on requests says so with `shares`. there is nothing to settle, and `share_output`, `data` and `writes` are refused. inside a call it is refused too, since what the assistant asked for is not the user's own. start one only for something the user did: a timer or an event handler is not kept from it.

`writes`, behind `wraith.capabilities.jobs_writes`, names up to 16 files the command writes, so that [`files.restore`](#the-files-of-a-turn) and going back to an earlier prompt can put them back:

```lua
wraith.jobs.start({ command = "sort -o names.txt names.txt", writes = { "names.txt" } }, function(ctx)
  if not ctx.data.ok then wraith.notify("not sorted: " .. ctx.data.error.message) end
end)
```

a relative path starts at the job's directory, `wraith::NAME` is filled in as plain text and `~` is an ordinary character. what the files hold is saved before the command runs, so the callback may come later than for other jobs: it waits for other work on the [file history](../execution.md#changes-to-files). the job does not start, and the callback says why, when a file is no regular text file, is reached through a link or `..`, does not fit into the history, or is still being written by another job, and when the call that asked for it is over, the user has sent a new prompt or the conversation was replaced meanwhile. such a job is `running` in `jobs_changed` until its files were looked at, whatever `jobs.get` says, and can be settled only then. a change to a file the package did not name cannot be undone.

wraith says nothing about how such a job ended: that is the package's to word. the ended job stays in every `jobs_changed` with `owner`, `data`, `status` and `exit_code` until the package settles it, also after `/reload`, and it comes back when its conversation is opened again after wraith quit. `jobs.forget({ id }, callback)` settles one that needs no word; it is refused for a job that still runs, for one of another package and while its conversation is not open. a package that leaves 64 jobs unsettled in one conversation cannot start another there.

```lua
wraith.events.on("jobs_changed", function(ctx)
  wraith.schedule(function()
    for _, job in ipairs(ctx.data.items) do
      if job.owner == "checks" and not job.running then
        wraith.notify(job.label .. " ended with " .. job.exit_code)
        wraith.jobs.forget({ id = job.id }, function() end)
      end
    end
  end)
end)
```

`jobs.share`, behind `wraith.capabilities.jobs_share`, gives the assistant of the conversation on screen the output of an ended job of any conversation. call it only when the user asked for it: it is the user's permission, is saved as such, and is `refused` inside a tool, a hook or a gate. it answers at once. `sharing` can still wait for a reply, and the notice and a row in the conversation say what came of it. a job that has not ended answers `running`, and `busy` says that file history has work of its own to finish first: ask again.

`jobs.stop`, behind `wraith.capabilities.job_stop`, asks a running job to stop and answers when it has ended: `{ stopped, record }`. `stopped` is false for a job that was not running, and `record` then says how it ended earlier. a job that takes more than eight seconds to end is answered while `record.status` is still `running`; its completion is reported the usual way. without `session`, the job must belong to the conversation on screen or have run in the active directory. the saved record names who stopped it in `stopped`: `model` when a tool that is [answered in place](extensions.md#tools-answered-in-place) asked on the assistant's behalf, `user` with `asked = true`, behind `wraith.capabilities.stop_asked`, for a key or a command of yours that the user stops it with, and `extension` otherwise. the assistant and the user read it that way.

```lua
wraith.jobs.output({ id = command_id, pattern = "error", ignore_case = true,
  before = 2, after = 2, limit = 40 }, function(ctx)
  if not ctx.data.ok then return end
  local result = ctx.data.result
  for _, line in ipairs(result.page.lines) do
    wraith.notify(tostring(line.line) .. ": " .. line.text)
  end
end)
```

output pages use native line numbers. `from = 0` starts from the beginning; `next` continues the window. patterns match literals by default or bounded RE2 expressions with `regex = true`. `before` and `after` allow 0 through 10 lines; `limit` defaults to 80 and allows up to 200. returned text is capped at 16 KiB. the page reports matching, retained and observed output statistics, truncation and continuation. captured prefix/tail gaps remain gaps; a plugin cannot retrieve discarded bytes.

`revision` is optional for output reads. provide a previously received command revision to reject a changed status or output extent. trusted local reads may inspect hidden output, but never change sharing flags, insert model evidence or resume an agent. [native output sharing](../execution.md) remains separate.

### tell a conversation

`conversations.tell`, behind `wraith.capabilities.conversations_tell`, gives the assistant of an open conversation a message of the package, for example how its job ended. it goes in once, however often you send it:

```lua
wraith.events.on("jobs_changed", function(ctx)
  wraith.schedule(function()
    for _, job in ipairs(ctx.data.items) do
      if job.owner == "checks" and not job.running then
        wraith.conversations.tell({
          session = job.session, job = job.id, wake = true,
          text = "the checks ended with exit " .. job.exit_code, shown = "checks ended",
        }, function() end)
      end
    end
  end)
end)
```

| option | meaning |
| --- | --- |
| `session` | the id of the conversation: the user's own or an agent that works |
| `text` | what the assistant reads, at most 256 KiB. it is cut to what the output of a command may take of the context, and says so |
| `shown` | what the user sees in its place, at most 4 KiB. without it they see the text |
| `detail`, `facts` | behind `wraith.capabilities.row_details`: what the user sees when they open the row, a text of up to 64 KiB and up to 16 short lines under it. the assistant is sent neither. without a `detail` they see `text` |
| `wake` | the assistant answers it, also when it was at rest, with a fresh allowance of tool calls. after the user stopped the turn nothing is woken |
| `continues` | with `wake`, behind `wraith.capabilities.conversations_own_rest`: the assistant goes on with the turn that ended, so its tool calls count on |
| `asked` | with `wake`, behind `wraith.capabilities.tell_asked`: the user asked for this message, for example with a key that shares something. it is answered also after they stopped the turn and in a conversation that has not begun. inside a call it is `refused` |
| `key` | one line of up to 128 bytes that names the message. the package cannot tell the same conversation two messages with one key. it is saved as it is, so put no private value in it |
| `job` | instead of `key`, the id of an ended job of the package: the message answers the call that started it, the files it wrote are shown with it, and the job is settled. its row takes the place of the one that said the job goes on |

the callback runs when the conversation is saved with the message: `result.status` is `told`, or `known` when it was told before. until then the message waits as long as it takes: while a reply or a dialog is under way, while saving fails, and while the user is in another conversation. it outlives the call it was sent in. it is lost when the package is unloaded, on `/reload` and when wraith quits, so send it again with the same key; a job that is not settled comes back by itself. up to 32 messages can wait for one conversation.

a conversation that is not open answers `resting`. tell it when the user opens it, on `session_changed`. an agent stays open while a job it started has ended and your package has not said how, and one that was stopped waits three seconds for that: settle each of your jobs with `tell`, with the answer of the call or with `jobs.forget`. private values in all of it are hidden before it is saved.

### run a conversation

behind `wraith.capabilities.conversations_create`, a package runs conversations beside the user's own, for example as agents. the package keeps no list of them: what it needs is saved with the conversation.

```lua
wraith.conversations.create({
  label = "scout", text = "find where the log level is set",
  notice = { text = "you work for another conversation. answer briefly.", shown = "works for your conversation" },
}, function(ctx)
  if ctx.data.ok then
    wraith.notify("started " .. ctx.data.result.id)
  end
end)
```

`conversations.create` starts one with its first prompt and answers once it is saved:

| option | meaning |
| --- | --- |
| `label` | its name, one line of at most 40 characters. two may have the same one, so give each its own |
| `text` | the first prompt, at most 256 KiB |
| `notice` | a row before the prompt in wraith's own voice: `text` is what the assistant reads, at most 64 KiB, and `shown` what the user sees instead, at most 4 KiB |
| `copy` | it starts with everything its parent said. made inside a call, the copy ends with that call |
| `parent` | the user's conversation it belongs to. it has to be the open one, which is the default |

`conversations.send` gives it another prompt, whatever it is doing. `result.status` says what the prompt met: `started` when it was at rest, `queued` when it works and takes the prompt with its next request. with `interrupt` it answers the prompt at once: `interrupted` when that cut off its work, `withdrawn` when a request that waited for the user was dropped, and `deciding` when the user has a dialog of it open, which goes first. the user's own conversation takes prompts from the user alone.

`conversations.stop` ends what it is doing, with its commands; `asked = true` says that the user did it, as for `jobs.stop`. prompts it had not taken yet stay with it as unsent text.

a `run` is the work from a package's prompt until the conversation rests. it is saved with the conversation and `sessions.get` returns it: `by` is the package, `id` its id, `reason` one of `replied`, `ended`, `failed` and `stopped`, and `error` why it did not reply. a run without a `reason` in a conversation that is not working was cut off, for example because wraith quit. when the user writes to a conversation at rest, that is no run of a package and `run` stays as it was. use the run's id as the `key` of [`conversations.tell`](#tell-a-conversation) to report each run once.

a conversation goes on when its package is unloaded. wraith tells the user of one that failed only when the package that asked for the work is not loaded.

| code | why |
| --- | --- |
| `resting` | the conversation it belongs to is not open |
| `not_found` | there is no such conversation here |
| `loading` | the model is still loading |
| `limit` | eight run already, or too many prompts wait for this one |
| `draft` | the user has unsent text for it in the prompt |
| `busy` | it is being stopped, or the user has an editor open over it |
| `refused` | the user's own conversation, or a conversation started by another one that wants to start one |

### queries made for the assistant

behind `wraith.capabilities.assistant_queries`, a job query made inside a tool that is [answered in place](extensions.md#tools-answered-in-place) is made for the assistant, because the tool's reply is what the model reads. the host holds such a query to what the assistant may read, whatever options it was given:

- it reaches only jobs of the conversation that made the call. `session` and `directory` are replaced with that conversation.
- `jobs.output` of a job whose output the user withheld answers `withheld`, before anything is read.
- private values come back as references, in the output lines and in the record's `command`, `title`, `label`, `error` and `directory`.
- a pattern is matched against the lines as the assistant is shown them, after private values became references. a reference in the pattern finds its lines, and a pattern cannot test a guess at a private value.

a callback that outlives the call, such as one fired by a timer after the tool has answered, is an ordinary local read again. add `shared = true` to `jobs.output`, behind `wraith.capabilities.jobs_shared`, when what you read there is for the assistant all the same, for example to [tell](#tell-a-conversation) it how a job ended. name the `session`: the read is then held to the same rules for that conversation, which has to be open.

## ask the model

`model.ask`, behind `wraith.capabilities.model_ask`, puts a question of the package to the model, beside the conversation: a gate can have a call judged, or a package can have something named. it has no tools, nothing of it is saved, and the conversation neither waits for it nor sees it.

```lua
wraith.model.ask({
  messages = {
    { role = "system", content = "name the subject in three words" },
    { role = "user", content = text },
  },
  max_tokens = 32,
}, function(ctx)
  if ctx.data.ok and not ctx.data.result.cut then
    wraith.notify(ctx.data.result.text)
  end
end)
```

it goes to the provider and model of the conversation whose call it is made in, inside a [gate](extensions.md#gates), a `prepare` or a tool answered in place, and to those of the conversation on screen anywhere else. it uses the user's account and tokens like any other request.

- `messages` are 1 to 64, 256 KiB together, each with a `role` and `content`. only the first can be from `system`, and the last is from `user`.
- `max_tokens` is required, 1 to 4096, and counts the answer. a model that cannot answer without thinking gets 1024 more for that. the `chatgpt` and `claude-cli` providers take no such limit: ask for a short answer in the text too.
- `format = "json"` asks for json. not every provider can promise it, so check what comes back.
- `timeout_ms` is 30 seconds when left out and at most two minutes. a local server that is busy lets the request wait, and that time counts.

the result is `{ text, cut }`. `cut` says that the answer ended at the limit, so what it says may be half of it; an answer can also be empty. private values are sent as references and come back as references, in answers and in errors. nothing is tried again: the package decides what no answer means.

- `held` means that wraith sends nothing at the moment, because the configuration or a required package has not loaded.
- `provider` means that the provider refused or failed, with its message.

a check of a call needs to know what the user wants. `wraith.sessions.words({}, callback)`, behind `wraith.capabilities.sessions_words`, answers inside a gate or a `prepare` with `{ words, skipped }`: the first thing the user wrote in that conversation, up to 4000 bytes, and the last ones, up to 2000 bytes each and 8000 together. `skipped` counts those left out between them. for an agent they are the words of the conversation it works for, because its own prompt was written by the assistant. notices, answers and what commands printed are never among them, and private values are references. anywhere else it is `refused`.

a request ends with the call it was made in: when the turn is stopped or a gate is gone, it is closed and the callback does not run. `wraith.workspace.cancel` closes it too, and the callback hears `cancelled`.

## a text in the user's editor

`editor.open`, behind `wraith.capabilities.editor_open`, opens a text of the package in the configured editor and hears what the user made of it:

```lua
wraith.editor.open({ text = note, language = "markdown" }, function(ctx)
  if ctx.data.ok and ctx.data.result.changed then
    note = ctx.data.result.text
  end
end)
```

`wraith.editor.open({ buffer = buffer }, callback)`, behind `wraith.capabilities.editor_buffer`, shows a buffer of the package in the editor, as large as it is and with everything that is kept of a [job's output](surfaces.md#the-output-of-a-job). it is a copy: what the user changes in it is lost, and `result` is empty.

this is not `wraith.action("editor.open")`, which edits the message or draft in focus and tells the package nothing.

- `text` is at most 512 KiB of utf-8, and `language` chooses the extension of the file, like the label of a code block. the text goes to the file as it is: a reference stays a reference, so do not fill in private values.
- the result is `{ text, saved, changed }`. `saved`, behind `wraith.capabilities.editor_saved`, says that the user wrote the file, also when the text is the same. a line end the editor added at the end of the text is left out.
- the editor takes the terminal. it opens after everything else the callback asked for, and waits for a reply that is being written and for a dialog that is open. the user may take as long as they like.
- `cancelled` means that a newer text of any package took its place while it waited, that the conversation on screen changed, or that `wraith.workspace.cancel` was called. `failed` is an editor that could not start or ended with an error, or a text that is not utf-8, `too_large` an edit that does not fit a callback.

an edit the package does not get stays in its file, and the status line names it until the next key. so does one whose callback fails, or whose effects are dropped because the workspace changed. when the package is gone, its callback does not run.

inside a call this is `refused`: a decision must not be left without a dialog. offer an [`edit` on an item](surfaces.md#a-dialog-of-a-call) instead.

## the files of a turn

`files.restore`, behind `wraith.capabilities.files_restore`, puts back what the last recorded turn of the conversation on screen changed: the files its tools wrote with a [change](extensions.md#a-file-the-call-changes-or-reads), and those a job named in `writes`.

```lua
wraith.commands.create("restore", function()
  wraith.files.restore({}, function(ctx)
    if not ctx.data.ok then return wraith.notify(ctx.data.error.message) end
    wraith.notify(#ctx.data.result.back .. " files put back, " .. #ctx.data.result.left .. " left alone")
  end)
end)
```

`back` lists the files that hold what they held before, `left` those that changed again since and were left alone. both are empty when nothing is left to put back; an earlier turn is never taken instead. the paths are named as the conversation shows them, with private values as references. the workspace tells the assistant which files were put back, so a package words only what the user reads.

the call waits for a reply that is being written, and touches no file when its package is gone by then. it is refused inside a tool, a hook or a gate, and answers `busy` while a command runs, a call waits or other work on the files goes on. `unfinished` says that a step failed: what was started is settled with `/file-recovery` or `/retry`, and the package hears no more of it. `cancelled` says that the conversation was replaced meanwhile, and which files were put back before that.

## terminals

behind `wraith.capabilities.terminals`, a shell is a buffer. `wraith.terminals.open({ name, command, directory, scrollback })` returns the id of a buffer that shows a shell; every option is optional and the configured shell and directory are the defaults. show it with [`wraith.windows.open`](surfaces.md#windows) like any buffer: the window gives the shell its size, and while the window has the keyboard the mode is `terminal` and every key goes to the program. deleting the buffer ends the shell; closing its window does not. a terminal buffer takes no text or spans, at most eight exist at once, and a shell outlives a reload when a buffer of the same owner and name is opened again.

| call | effect |
| --- | --- |
| `terminals.list({}, callback)` | `{ items }`; each item has `id` and `buffer` (the buffer's id), `name`, `owner`, `index`, `generation`, `visible`, `focused` (the keys go to it), `started` in milliseconds, `running`, `exited`, `width`, `height` and `error` |
| `terminals.text({ buffer }, callback)` | `{ buffer, lines, truncated, generation }`: what the shell has printed, the newest lines that fit 192 KiB. with `shared = true`, behind `wraith.capabilities.terminals_shared`, `text` in place of `lines`: what the assistant may read, the newest of it that a [notice](#tell-a-conversation) holds beside a line of your own, with private values hidden before anything is cut |
| `terminals.restart(buffer)` | ends the program and starts it again in the same buffer; `generation` grows |
| `blocks.list({}, callback)` | `{ items }`, the newest 500 closed code blocks of the assistant's answers on screen, the one being written included, oldest first. each has `id`, `language`, `first`, `lines`, `message`, `answer` and `selected`, and one in a shell's language also the `number` drawn beside it. behind `wraith.capabilities.blocks` |
| `blocks.get({ id }, callback)` | `{ id, language, text }`, behind `wraith.capabilities.blocks_get`. a block whose answer changed is `not_found` |
| `terminals.send(buffer, text)` | types up to 64 KiB into the program; refused while a text is being placed |
| `terminals.paste({ buffer, text, direct }, callback)` | puts a text on the empty line of a shell [without running it](#a-text-on-the-line-of-a-shell) |

a mapping in mode `terminal`, global or [local to the buffer](surfaces.md#local-mappings), runs when its keys complete. until then its keys are held back: when the next key does not belong to it, or `key_timeout` passes, the program gets them in the order they were typed. a program that draws the whole screen, such as an editor or a pager, gets each key at once, since it reads an escape that comes together with the next key as alt. a mapping that is also the start of a longer one runs when the key timeout passes without the next key. `terminals_changed` carries the same items as `terminals.list`. `terminals.send` and `terminals.restart` work on a buffer opened earlier in the same callback, and from a timer while a dialog is open. what a shell prints goes into a model request only through a package: [`conversations.tell`](#tell-a-conversation) or `requests.before`.

### a text on the line of a shell

`terminals.paste`, behind `wraith.capabilities.terminals_paste`, puts a command where the user can read it, change it and press enter. it also works in the callback that opened the terminal.

```lua
wraith.terminals.paste({ buffer = shell, text = "make test" }, function(ctx)
  if ctx.data.ok and ctx.data.result.status == "occupied" then
    wraith.notify("clear the line first")
  end
end)
```

the result is `{ status, reason }`:

| status | meaning |
| --- | --- |
| `inserted` | the text is on the line, and nothing ran |
| `occupied` | the user has something on that line, which stays as it is |
| `cancelled` | the shell showed no empty line within three seconds, the user pressed `esc`, or the package called `wraith.workspace.cancel`. the text was taken back, and you hear so when the shell shows its next line |
| `failed` | the shell ended or was started again, with the reason |
| `manual` | the shell cannot tell whether its line is empty, so nothing was written |
| `sent` | the text was written to such a shell with `direct = true` |

only zsh started as `zsh` or `zsh -i` can tell. for any other program ask the user before you paste with `direct = true`, because the text lands behind whatever is on the line. a text of several lines is then refused unless the program takes bracketed paste. zsh ignores `direct`.

`wraith.workspace.cancel` takes the text back but does not decide the answer: when the shell was faster you still hear `inserted`. private values are filled in and quoted as for [`jobs.start`](#commands-and-output), and a reference that cannot be filled in is `refused`, as is a text with control characters. a terminal takes one text at a time and is `busy` until then. until the shell answers its keys are held back, also from a program that runs in it: `ctrl+c` interrupts that program, and the shell answers. when the package is gone the text is taken back and the callback does not run.

## lifecycle events

```lua
wraith.events.on("jobs_changed", function(ctx)
  wraith.notify("job state changed: " .. tostring(ctx.data.sequence))
end)
```

### changed settings

`config_changed` names the settings that have another value than before in `ctx.data.changed`, and in `ctx.data.chosen` those of packages the user chose; see [settings of a package](packages.md#settings-of-a-package).

## the status

behind `wraith.capabilities.status`, every callback gets `ctx.status`: what a status line or any other display needs, without a query. who works beside the user's own conversation is told by [`conversations_changed`](#run-a-conversation).

| field | meaning |
| --- | --- |
| `mode`, `focus` | the editing mode as the top row names it (`INSERT`, `NORMAL`, `VISUAL`, `COMMAND` while something is typed after `:` or `/`, `TERMINAL`) and what has the focus |
| `provider`, `provider_kind`, `model`, `thinking` | the profile's name, its kind (`ollama`, `openai`, `anthropic`, `chatgpt`, `claude-cli`, `plugin`), the model and the thinking level |
| `connected`, `busy`, `phase`, `queued` | whether the provider answered, whether a reply is being written, what it is doing, and how many prompts wait |
| `working` | behind `latest_user`, the shown assistant has active model, compaction, policy, tool or waited-command work; false at rest, after stop and during permission or compaction decisions. detached jobs alone do not count |
| `activity` | behind `activity_status`, the shown conversation’s current phase, preparing request, running tool, waited job title or approval wait. plain, redacted and at most 256 UTF-8 bytes; operation and approval wording survive long subjects. `working` distinguishes active work from a stationary approval. an empty value is authoritative: do not fall back to `phase` on a capable host. detached jobs and stopped turns supply no activity |
| `latest_user` | behind `latest_user`, the latest actual sent user message in shown history, or nil: `{ id, text, truncated }`. `id` is the content address accepted by `message.jump`; `text` is at most 1024 UTF-8 bytes with no private variable expansion. notices and queued drafts do not count; archived messages are not guessed |
| `tokens`, `context` | what the conversation on screen takes of its context, estimated, and the limit |
| `label` | behind `status_label`, the name of the conversation on screen, and empty in the user's own |
| `conversation`, `session`, `title` | the id of the user's own conversation, and the id and the title of the one on screen |
| `commands_running`, `commands_waited` | commands that still run, and those of them a turn of the assistant waits for |
| `width`, `tips` | the terminal's columns, and whether the user wants keys named on screen |
| `palette`, `background` | the colors that are shown (`bg`, `fg`, `muted`, `accent`, `second`, `border`, `warn`, `variable`), for a display that mixes its own from them, and `theme` or `inherit`: whether the theme's background is drawn or the terminal's is kept. each is `#rrggbb`, or `default` or `0` to `15` for one of the terminal's own, which cannot be mixed. `bg` is the theme's background also where the terminal's is kept, and `0` for a theme that has none: draw text on a color in it, and no background while `background` is `inherit` |
| `values` | behind `wraith.capabilities.status_values`, what packages published: `values[package][key]` is `{ text, data, header }` |

a package publishes something for others to show with `wraith.status.set(key, { text, data })` and takes it back with `wraith.status.clear(key)`:

```lua
wraith.status.set("build", { text = "tests failed", data = { failed = 3 } })
```

`text` is one line and `data` any json. private values in both are replaced by their references and control characters are left out. a value holds up to 1 KiB, a package up to 8 keys and all packages together 8 KiB, because every callback gets them; what finds no room is left out with a notice. a value set during setup is there from `ready` on, and all values of a package go when it is unloaded or the configuration is loaded again. setting what is there already changes nothing.

with `header = "second"` or `header = "warn"`, behind `wraith.capabilities.status_header`, the text also stands at the right end of the native header, in that color of the theme. use it for what the user must see whatever draws the status. several stand there, warnings first, then by package and key, and share a quarter of the width.

`status_changed` is sent when any of it changes; the count of tokens moves in steps of 256, so a reply being written does not announce every word. a display draws from `ctx.status` on `ready`, `session_changed` and `status_changed`. `ctx.status.tips` is there for an extension that lets the user tie its own key hints to the setting; the shipped ones name their keys by default and follow it only when asked.

`jobs_changed` and `terminals_changed` provide bounded resynchronization data in `ctx.data`: `sequence`, `items`, `session`, `directory` and `resync = true`. job changes include removed IDs when known. events omit command output.

behind `wraith.capabilities.job_event_labels`, each item of `jobs_changed` also says enough to draw the job without a query: `label` (its title, a tool call's name and subject, or the start of the command, on one line of at most 96 characters), `command` (the start of a shell command; absent for a tool call), `tool`, `running`, `waiting` (a turn is waiting for it to finish) and `started_ms` (unix milliseconds). a job a package [started](#commands-and-output) also has `owner`, `exit_code` and `data`.

`conversations_changed` comes with `wraith.capabilities.conversations_create` and has the same fields. its `items` are the open conversations, the user's own and those beside it:

| field | meaning |
| --- | --- |
| `id`, `parent`, `label`, `title` | which one it is. the user's own has no `parent` |
| `state` | `working`, `asking` while something of it waits for the user, or `resting` |
| `phase` | what it is doing in a few words, or empty |
| `on_screen` | whether the user is looking at it |
| `messages` | how many messages it has |
| `started_ms` | when a conversation beside the user's own began what it does now, in unix milliseconds |

`rested` lists each conversation beside the user's own that came to rest since the last event: `id`, `parent`, the `run` it did for a package, `reason` and `error` as they are [saved](#run-a-conversation), `answered` when it ended with a reply, `messages`, and `elapsed_ms` since it was opened. with `wraith.capabilities.conversations_own_rest` the user's own is listed too, without `parent`, each time nothing of it goes on by itself: `reason` is `replied`, `stopped` by the user, `declined` when they refused a call, or `ended`, `running` counts what the assistant started and still runs, and `turn` names the prompt it worked on, also after a compaction. one that rested twice is listed twice. a conversation at rest is no item unless it is on screen. at most 128 ends are kept, and none while the package is unloaded or across `/reload`: what a run became is saved with its conversation.

```lua
wraith.events.on("conversations_changed", function(ctx)
  wraith.schedule(function()
    for _, ended in ipairs(ctx.data.rested) do
      if ended.run then
        wraith.conversations.tell({
          session = ended.parent, key = ended.run, wake = true,
          text = "the agent " .. ended.id .. " " .. ended.reason,
        }, function() end)
      end
    end
  end)
end)
```

updates can coalesce while callbacks are busy. they are not a lossless audit log. event order describes accepted host observations, not every process write. use saved command records for durable history, and query current state after an event. rendering does not wait for these callbacks.

## bounds and failure handling

| bound | value |
| --- | --- |
| pending queries, including replies waiting for Lua | 16 per runtime, and 12 questions to the model besides |
| retained scan iterators | 16 per runtime; a new one takes the place of the one left alone longest |
| query work deadline | 10 seconds; a question to the model has its own |
| concurrent source readers through result projection | 2 |
| decoded direct source | 64 MiB per record |
| decoded catalog source | 16 MiB per record |
| one page of a listing | 160 KiB or half a second |
| detached callback result | 256 KiB |

source budgets bound concurrent decoded input to 128 MiB, excluding JSON allocations, intermediate copies and captured live state. they are not a process memory limit. command metadata sidecars avoid decoding large captures for catalog reads. missing or stale sidecars fall back to bounded payload reads. old oversized records return a limit error with page continuation; direct output reads have a separate 64 MiB source limit.

callbacks resolve once while their owner is alive. explicit cancellation delivers a cancelled result when the callback remains available; unload, reload and provider cancellation discard dead callbacks. queue pressure retains bounded replies until Lua can accept them. filesystem operations that block inside the kernel can delay cleanup despite the cooperative deadline.
