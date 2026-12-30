# request hooks, providers and model tools

[plugin setup](../plugins.md) · [managed services](services.md) · [buffers and views](surfaces.md) · [providers](../providers.md) · [execution](../execution.md) · [workspace queries](workspace.md) · [example packages](examples.md) · [package manager](packages.md)

`wraith.capabilities.hooks`, `gates`, `standins`, `providers`, `model_tools`, `invocations` and `workspace_queries` report these API families.

register extensions from `init.lua` or a package's `setup` function. runtime registrations become visible after their callback succeeds and the host accepts the new registry. failed setup, callback errors and rejected publications restore the previous registrations.

## request hooks

```lua
local hook = wraith.hooks.add("before_request", function(ctx)
  local request = ctx.request
  request.options.temperature = 0.2
  return { request = request }
end, { priority = 10, purposes = { "chat" } })

-- remove only a hook owned by this package
wraith.hooks.remove(hook)
```

hooks run in ascending priority, then registration order. priority ranges from `-10000` to `10000`. `purposes` defaults to `{ "chat" }`; opt into `"extract"` and `"audit"` for compaction work. request hooks run once before repair attempts. retries reuse the transformed base and add host-generated correction instructions. token estimation does not run hooks.

`ctx` contains immutable `kind`, `phase`, `purpose`, `id`, `session_id` and `directory`, plus the replaceable `request`:

| request field | value |
| --- | --- |
| `model` | nonempty model name |
| `messages` | array of `{ role, content, reference? }` |
| `think` | boolean, string or omitted |
| `options` | model options, including `num_ctx`, `num_predict`, `temperature` and `num_thread`. `num_predict` is absent while no reply limit is set: the reply is then given what the context has left once the hook has returned, and a hook that sets a count limits it |

return `nil` to leave the request unchanged. return `{ request = replacement }` to replace the complete mutable request. return `{ decision = "deny", reason = "..." }` to stop it. unknown fields, invalid types, errors and timeouts fail the request.

protected command evidence appears as an opaque `reference` with empty `content`. a hook may omit evidence; when keeping it, retain its original role and reference. references cannot be invented, duplicated or given replacement content. the host restores the original evidence and reapplies output-sharing rules, private-variable redaction and context limits after transformation. the system message a hook is given holds what each feature says of itself, which it may change or leave out; that changes what the assistant is told, not what needs your approval. how a call is written, the private variables and the list of tools are added after the hook, so they are not in `ctx.request.messages`. hooks cannot change the execution mode or the tool catalog through this DTO.

`think` strings name provider/model thinking levels. private-value collisions in thinking metadata fail before transport; the host does not replace them with variable tokens. boolean and omitted values retain their types.

## command hooks

```lua
wraith.hooks.add("before_command", function(ctx)
  if ctx.command.directory ~= ctx.directory then
    return { decision = "deny", reason = "command directory changed" }
  end
  return { command = ctx.command }
end)
```

`ctx.phase` distinguishes preview from execution. the mutable command contains:

| field | value |
| --- | --- |
| `command` | complete shell command |
| `directory` | working directory |
| `shell` | executable shell |
| `environment` | ordered array of `NAME=value` entries |
| `timeout` | positive Go duration string, such as `"30s"` or `"1.5ms"` |
| `background` | boolean |

approval applies to that exact tuple. saving an edited command approves the saved text once. a subsequent hook transformation or hook registry change requires renewed approval before execution. a denial stops execution. hooks receive local resolved values as trusted code; provider requests still pass through privacy filtering.

hooks return data. they cannot call host actions, register callbacks, start managed work, open dialogs, mutate buffers or print notices. `wraith.json` remains available for value conversion. catching a forbidden call with `pcall` does not make the hook valid. raw `io`, `os` and other trusted Lua facilities still have local process authority; this restriction is not a security sandbox.

## gates

a gate decides whether a call of the assistant runs. every call passes every gate, whatever its kind: a command, a tool that runs as a job and one that is answered in place. a command you run yourself does not.

```lua
wraith.gates.add("office_hours", function(ctx)
  local answer = { decision = "allow" }
  if ctx.data.tool == "request_command" and ctx.data.details.directory:match("^/srv") then
    answer = { decision = "deny", text = "commands in /srv are off limits here" }
  end
  wraith.invocation.finish(ctx.invocation.id, answer)
end, { priority = 10 })

wraith.gates.remove("office_hours")
```

gates are asked one after the other, in ascending priority, then in registration order, and before the approval. a name is unique among all packages. a gate answers through its [invocation](#invocation-replies-and-cancellation), at once or later. it has no deadline, because it may [ask the user](surfaces.md#a-dialog-of-a-call); the status line names it meanwhile, and stopping the turn ends it.

`ctx.data` holds the `id`, `tool` and `arguments` of the call, the `session` that made it and its `directory`. `approval` is how the tool was registered, `"none"` for one that is [answered in place](#tools-answered-in-place) unless it asks for more, so a gate that asks the user can leave those alone. a tool of a package comes with the `package` that registered it and its `description`. `changed` names who changed the call since the assistant made it. `turn` is the same for every call until the user sends another prompt: keep it to allow something for the rest of a turn. a command adds `details` with `kind = "command"`, `text`, `directory`, `shell`, `timeout` and `background`, read before the first gate and kept until it runs. a tool that [looks first](#looking-before-a-call-is-decided-on) adds what it found. private values are references such as `wraith::NAME` everywhere in it. a [`before_command`](#command-hooks) hook runs after the gates, and what it changes is not put before them again. use `ctx.data.session`: `ctx.session` is the conversation on screen.

| `decision` | effect |
| --- | --- |
| `allow` | the next gate is asked; after the last one the call runs |
| `deny` | the call does not run. the assistant reads `text` and goes on |
| `stop` | the call does not run and the turn ends. calls behind it are dropped |
| `replace` | `arguments` take the place of those of the call, are checked against its schema, and pass every gate again, at most three times |

`shown` is what the row says to the user when it should differ from `text`. each is cut at 2000 characters. `asked = true` says that the user decided on the call, so it does not count toward `execution.tool_calls`.

a gate that puts calls to the user is registered with `{ attended = true }`, behind `wraith.capabilities.gate_attended`. the user follows the turn then: it has no limit of calls, and a conversation that is full asks before it is compacted, as the settings say. where all gates decide by themselves `execution.tool_calls` holds and the conversation is compacted without a question. a gate that starts or stops asking registers itself again, which puts waiting calls to it anew.

`{ shares = true }`, behind the same capability, says that the assistant is given what a command prints that the user runs by hand. while no gate says so the output stays with the user, who can share it.

`allow` with `hidden = true`, behind `wraith.capabilities.gate_hidden`, lets a command or a tool that runs as a job go ahead without showing the assistant what it returns: it reads only how the job ended, and the user can still share the output later. `ctx.data.hides` tells whether that is possible for the call: a tool [answered in place](#tools-answered-in-place) has to be made for it.

`allow` with `rest = true`, behind `wraith.capabilities.tool_rest`, lets the turn wait for the user after the call, as a tool can do [itself](#a-call-the-turn-waits-after).

`replace` with `asked = true`, behind `wraith.capabilities.gate_edits`, says that the user changed the call. they may do so as often as they like, and the row names them. the new arguments pass every gate again. your gate then finds `edited = true` in `ctx.data` as long as the call is exactly what they saved, with the settings and private values they saw, so there is nothing to ask a second time. when what they wrote cannot run, for example because it names an unknown variable, the call stays as it was and your gate is asked again at once: `ctx.data.unfit` has the `reason` and, unless its private values could not be hidden, the `arguments` they wrote. show them that and let them go on from there.

`replace` with `asked = true` and `change = true` in place of `arguments`, behind `wraith.capabilities.tool_change`, takes the text the user saved from an item with [`edit = { change = true }`](surfaces.md#a-dialog-of-a-call) for the file the tool would write. `details` shows the new difference to every gate, and `edited` is true. a text equal to what the file holds ends the call without a write. when the file is another by then, nothing is written, the assistant is told and the user's text is kept in a file.

`stop` with `asked = true` may carry a `prompt`: what the user typed in place of a decision, such as how to do it differently. it is sent as their next prompt once the turn has ended, in the conversation that made the call, and leaves what they were writing alone. when they stop the turn first it goes back to them as unsent text. pass only what the user typed, because the assistant takes it for their word.

an error, an answer that is none of these, or a gate that is gone while a call waits refuses the call. register gates while `init.lua` runs, so that a reload finds them in place. a gate that is added or loaded again meanwhile sends the call back to the first gate, at most eight times.

## before a request

`wraith.requests.before(name, callback, { priority })`, behind `wraith.capabilities.requests_before`, is asked before every request of a turn what the package adds to the conversation: a file that changed, the state of something it watches.

```lua
wraith.requests.before("branch", function(ctx)
  local head = io.open(".git/HEAD")
  local notices = {}
  if head then
    local now = head:read("*l")
    head:close()
    notices[1] = { text = "the repository is at " .. now, key = now }
  end
  wraith.invocation.finish(ctx.invocation.id, { notices = notices })
end)
```

`ctx.data` holds the `session` that makes the request, its `parent` when it is an agent's, `on_screen`, `direct` (the user writes to a working agent) and `continues`: false when the request begins with a new prompt, true when the turn goes on with what a call came to. it is asked once for each request, not for compaction, titles or `model.ask`.

up to 8 `notices` are saved with the conversation, as rows of their own. the assistant reads `text`, cut to what the output of a command may take of the context; the user sees `shown`, of up to 2000 characters, in its place when it is given. they stand before the new prompts, or behind them with `after = true`; in a turn that goes on they come last. one with a `key` is told once in a conversation, under the same keys as [`conversations.tell`](workspace.md#tell-a-conversation). give one whenever the words must not stand there twice: packages are asked again when a request has to be made anew. private values are hidden before the save.

a package cannot hold a request back here: after 2 seconds, or an error, the request goes on without its notices and the status line names it. to change what is sent without saving it, use a [`before_request`](#request-hooks) hook. `wraith.requests.remove(name)` ends it. names and priorities work as those of gates.

## instructions

`wraith.instructions.add(id, text, { order })`, behind `wraith.capabilities.instructions`, adds a text to what the assistant is told with every chat request, in every conversation, those of agents too:

```lua
wraith.instructions.add("notes", "The user keeps notes in ~/notes, one file a day.")
```

the texts follow wraith's own instructions, by `order` (0 to 1000, 100 when left out), then by package and id. the instructions of the provider and of the user come after them. no lua runs when a request is made: a package whose text depends on something adds it again under the same `id`, which replaces it, and adding what is there already changes nothing. a text goes when its package is unloaded or removes it with `wraith.instructions.remove(id)`. one text holds up to 16 KiB, and all packages together 32 texts and 64 KiB; more raises an error. they take room in every request: `/context` says how much for each package.

add rules, never text from a file, a tool or the web: the assistant follows what stands here. like other registrations, one made in a callback is dropped when the key mappings changed while the callback ran; add it again on the next event when the text must not stay old.

## private values

`wraith.standins.hide({ { name, text } })`, behind `wraith.capabilities.standins`, keeps a text from every provider, in every conversation:

```lua
wraith.standins.hide({ { name = "TOKEN", text = "what nobody else may read" } })
```

from then on `wraith::TOKEN` stands wherever the text would have been sent: in messages, answers of tools, titles and compactions. so does it for the forms wraith itself writes a text in, such as an escape of JSON, a URL or a shell. the text is hidden before the call returns, so hide first and use it then. it stays hidden until wraith exits, also after a reload and after the package is unloaded; nothing shows it again. hiding fills nothing in: a command that names `wraith::TOKEN` is refused unless a value of that name is set.

a name is up to 64 capital letters, digits and underscores and starts with no digit. a text holds up to 16 KiB, and may have several lines. one name may stand for several texts. a word that is common in ordinary text is replaced there too. wraith hides up to 10000 texts; more raises an error.

### saying which values a conversation has

`wraith.standins.provide(callback)` makes a package the one that says which private values there are. they are hidden like the texts above, and filled in where the assistant or the user writes their reference:

```lua
wraith.standins.provide(function(ctx)
  wraith.invocation.finish(ctx.invocation.id, {
    values = { { name = "TOKEN", text = "what nobody else may read" } },
    instructions = "wraith::TOKEN is the key of the test server. write it as it stands here.",
  })
end)
```

`ctx.data` holds the `session` that asks, its `parent`, which is empty unless it is an agent, and the `directory` its commands run in. the callback answers through its [invocation](#invocation-replies-and-cancellation), at once or within 10 seconds. each value is one line and is given to shells and commands as an environment variable of its name. a name stands for one value in an answer. `instructions` are what the assistant is told of the values, up to 32 KiB, with every chat request; leave them out to tell it nothing. nothing but these words tells it that a name exists.

a conversation is asked for when it opens, before every chat request and compaction, and before every call of the assistant is prepared. nothing is sent and no command starts until the answer is there. an error, a late answer or one that is not valid keeps the prompt, and `/retry` asks again. what an error says is shown to the user, so name no value in it. everything else, such as copying a block or sharing output, uses the last answer. before the first one it is refused, and a shell waits for it.

`wraith.standins.refresh()` says that something changed: every answer is old then, also one that is on its way, and a call that waits to be decided on does not run with it. the question is put again up to 5 times within the 10 seconds, so do not call it in every answer.

an answer holds up to about 5000 values and 1 MiB, and so does one call to `wraith.standins.hide`.

### filling them in

`wraith.standins.fill({ text, language }, callback)` is a [workspace query](workspace.md#queries) that writes the values into a text:

```lua
wraith.commands.create("reveal", function(ctx)
  wraith.standins.fill({ text = ctx.argument, language = "sh" }, function(filled)
    wraith.notify(filled.data.ok and filled.data.result.text or filled.data.error.message)
  end)
end, "show a command with its private values", { arguments = true })
```

`language` is the label of a code block. with one of a shell, each value is written as the word the shell has to read at that place, and a place where that is not certain is refused. without it the text is filled in as it stands. a reference without a value is refused too, with the code `refused`. in a gate or a tool the values are those the call was prepared with, elsewhere those of the conversation on screen.

`bare`, behind `wraith.capabilities.standins_bare`, is the first name in shell source that stands there without `wraith::`, where its value was probably meant. it is only pointed out: `echo TARGET` may be what somebody wants.

the result holds private values. it is for the user: their editor, their shell, their screen. it is hidden again wherever it would be sent, but not in a file you write or in a request a package makes itself.

### one package at a time

one package provides at a time, and another one raises an error. `/env` is off as soon as one does, and after its first answer until wraith starts again. when the package is unloaded, nothing is filled in and what was hidden stays hidden.

## custom providers

```lua
wraith.providers.register("local_example", {
  description = "example transport",
  models = function(ctx)
    wraith.invocation.finish(ctx.invocation.id, {
      { name = "example-model", size = 0 },
    })
  end,
  show = function(ctx)
    wraith.invocation.finish(ctx.invocation.id, {
      context_window = 32768,
      capabilities = { "completion" },
    })
  end,
  chat = function(ctx)
    local id = ctx.invocation.id
    wraith.invocation.emit(id, { content = "ready" })
    wraith.invocation.finish(id, { reason = "stop" })
  end,
})
```

select the registration through an explicit provider profile:

```lua
wraith.config.setup({
  providers = {
    local_example = { kind = "plugin", model = "example-model" },
  },
  provider = "local_example",
  model = "example-model",
})
```

model and context selections save a minimal `kind: plugin` profile in YAML when the profile exists only in Lua. unrelated Lua values, including credentials, are not copied. explicit values in `init.lua` still override YAML on reload; resumed sessions restore their saved model.

all three callbacks are required. `ctx.invocation` contains `id`, `kind`, `name` and `method`. `ctx.data` contains the method request. the host supplies a fresh workspace snapshot when dispatching the callback.

| callback | input | final result |
| --- | --- | --- |
| `models` | `{}` | array of `{ name, size?, label?, context_window?, thinking? }` |
| `show` | `{ model = "selected-model" }` | `{ context_window, capabilities, thinking? }` |
| `chat` | prepared request described below | final text, tool calls and usage metadata |

the chat request contains `model`, `messages`, `options`, `stream` and `keep_alive`, plus `think`, `tools` and `format` when applicable. messages use the native request shape; options use the fields listed under [request hooks](#request-hooks). tool entries contain `type = "function"` and `function = { name, description, parameters }`. transport callbacks receive the request after host instructions and privacy filtering.

a provider registered with `calls = true` reads the conversation's earlier calls as calls: the assistant message that made one carries `call = { id, name, arguments }`, and wraith's answer follows as a message with `role = "tool"` and `call = { id, name }`. without the option the same history arrives as the stored text, with the answer as a user message.

discovery callbacks finish once without streaming. `models` returns an array, including `wraith.json.array({})` for no models; names must be unique and sizes nonnegative, with at most 1024 entries. an entry may say what the model picker shows beside the name: a `label`, the `context_window` the model takes and its `thinking = { values = { ... } }` levels, which are then chosen sideways on the model's row. `show` returns an object with nonnegative `context_window`, up to 32 capability strings and optional `thinking = { values = { ... }, default = ... }`; thinking values are boolean or text. a model that names the capability `tools` is offered function calls; any other writes its requests as text, which wraith takes out of the answer. null or a wrong container type is rejected.

chat emits `{ content = "...", thinking = "..." }` deltas. either field may be omitted. its final result may contain `content`, `thinking`, `calls`, `reason`, `prompt_tokens`, `output_tokens` and `duration_ns`. `calls` contains `{ name, arguments }` entries. `reason` is `"stop"` or `"length"`. chat results must be objects. at most one final call is accepted, with an object argument payload of at most 256 KiB; a `"length"` result cannot contain a call. total content and thinking are limited to 16 MiB across all deltas and the final result. usage counts and duration must be nonnegative. the host validates provider results before they enter the conversation pipeline.

behind `wraith.capabilities.provider_drafts`, chat deltas and the final result may also contain `draft = { name = "...", arguments = "..." }`. these are appended fragments for the single native call: `arguments` is JSON text, possibly unfinished, not a Lua table. send nonempty fragments only when the request advertises tools. omitted, empty or `wraith.json.null` fields add nothing; a null draft is also ignored. the combined name is limited to 128 bytes and arguments to 256 KiB. the [invocation limits](#limits-and-failures) also apply.

a draft is display-only and may end without a final call. forward each available fragment once; the final `calls` object remains independently validated and approved, and need not use the same JSON key order or whitespace. once any draft text was sent, the host does not append the final object's encoding to it. providers that only return a final call still get one complete-object preview when tools were advertised. a `"length"` result may include unfinished draft text, but no final call.

use managed HTTP or process callbacks for transport work. return from the initial callback, then emit or finish from a later callback. do not block the Lua actor waiting for a callback that needs the same actor.

## model tools

```lua
wraith.tools.register("describe_workspace", {
  description = "describe a named workspace area",
  preview = { subject = "/area" },
  approval = "required",
  parameters = {
    type = "object",
    properties = { area = { type = "string", maxLength = 80 } },
    required = { "area" },
    additionalProperties = false,
  },
  run = function(ctx)
    wraith.invocation.finish(ctx.invocation.id, {
      area = ctx.data.arguments.area,
      description = "local workspace metadata",
    })
  end,
})
```

`approval` defaults to `"required"`. `"read_only"` is a declaration for host policy; current host policy requires approval for both values. `"none"`, behind `wraith.capabilities.tool_approval_none`, starts the call without a dialog: use it for a tool whose call is not itself a decision, because whatever it goes on to start asks for its own approvals. there is no separate argument-approval question. the names of the request format are reserved: `request_command`, `extension`, `run`, `command`, `output`, `poll`, `read_output`, `wraith-run` and `wraith-tool`. model tools enter the agent and blocks tool catalogs; compaction does not advertise them. the handler receives `{ arguments, job_id, directory }` in `ctx.data`. arguments contain resolved local values after approval. streamed and final results become output in the tracked job.

`preview = { subject = "/path", text = "/content", before = "/old_string" }`, behind `wraith.capabilities.tool_previews`, describes a tool's live preview. each field is optional: `subject` selects its label, `text` its proposed content, and `before` the fragment being replaced. `before` requires `text`; the two fragments do not represent a computed whole-file diff. the host never reads or resolves the subject as a file path. these hints change neither execution nor approval.

selectors are JSON pointers relative to the tool's arguments. `/a~1b/~0` selects key `~` inside key `a/b`; array indices use decimal positions. `*` is an ordinary key, with no wildcard meaning. missing or nonstring values fall back to the arguments preview. empty selectors mean omitted; invalid selectors, unknown fields, wrong types and explicit `wraith.json.null` are rejected. selectors are limited to 15 path segments and 4 KiB of combined UTF-8 bytes. registration copies them as values; it does not call Lua while rendering or send these hints to the model. plugins can expose their choice of selectors through their own configuration.

`background = true` registers a delegated task. the model gets a receipt at once and the result with the completion notice, so it does not wait or poll. the call may stay open for up to 24 hours, is not stopped when its turn is, and does not count toward `max_jobs`; `task_stop`, `/jobs` and unloading the owner still end it. a text result is written to the job output as plain text.

### looking before a call is decided on

`prepare = function(ctx)`, behind `wraith.capabilities.tool_prepare`, lets a tool find out what a call would do before its [gates](#gates) are asked: the diff of an edit, for example. it receives `{ id, arguments, session, directory, budget }` in `ctx.data`, where `budget` is the room for the reply of a tool answered in place, and finishes within 30 seconds with `{ details, state }`, both optional:

- `details = { kind, text, path }`, where `kind` is `"text"`, `"diff"`, `"read"` or `"command"`, is what the gates see as `ctx.data.details`, with private values as references, and what `view full request` shows. `path` is absolute, or relative to `directory`. a gate decides by what stands here, so say everything the call would do.
- `kind = "command"`, behind `wraith.capabilities.tool_commands`, says that the tool would run `text` in a shell. add `timeout_ms` and `background` where they differ from the user's settings and from waiting. the gates see it as they see any command, with the `directory` and the `shell` a [job of the call](#a-call-that-runs-a-command) gets. start exactly this text then.
- `change = { path, content, expect }` in place of `details`, behind `wraith.capabilities.tool_change`, is for a tool answered in place that writes a file. the workspace compares it with the file, and the gates see `{ kind = "diff", path, text, added, removed }` with the real path. a change that cannot be made refuses the call before anybody is asked. the workspace writes exactly this text once every gate allowed it and `run` has finished without an error; if the checks changed by then it writes nothing and the turn stops. `/undo` takes it back. `text` ends after 64 KiB and `cut` is true then, so a gate that judges by it has to ask or refuse.
- `state` is any json value. `run` receives it as `ctx.data.state`.

`prepare` must change nothing: the call may still be refused. it runs again when arguments, a private value or a check change before the call runs. a call whose `prepare` fails is refused and the assistant is told why. `run` still has to check that the world is as `prepare` found it. arguments and details, or arguments and state, together stay below 1 MiB.

`ctx.data.changed`, behind `wraith.capabilities.tool_changed`, names who changed the arguments after the assistant wrote them: `the user`, a check, or both. it is empty when nobody did. a tool [answered in place](#tools-answered-in-place) is told in `run` too. what the assistant said about its call, such as a title, may not fit the changed one.

### tools answered in place

```lua
wraith.tools.register("lookup", {
  description = "look up a key in the notes",
  inline = true,
  parameters = {
    type = "object",
    properties = { key = { type = "string" } },
    required = { "key" },
    additionalProperties = false,
  },
  run = function(ctx)
    wraith.invocation.finish(ctx.invocation.id, {
      text = "value of " .. ctx.data.arguments.key,
      summary = "looked up " .. ctx.data.arguments.key,
    })
  end,
})
```

`inline = true`, behind `wraith.capabilities.tool_inline`, registers a tool that is answered in place. the call asks for no approval and is no job itself, so it leaves nothing in `/jobs` unless it [starts one](#a-call-that-runs-a-command): the handler's final result is the reply, stored in the conversation, and the assistant reads it and goes on. use it for a quick lookup or a small act on something the conversation already owns, never for work the user should decide on. it excludes `background`. a tool that does more than that says `approval = "required"`: wraith's own approval cannot ask about a tool answered in place and refuses it, so such a tool needs a package with a [gate](#gates) that decides.

the handler receives `{ arguments, session, directory, budget }` in `ctx.data`: `session` is the conversation that made the call, and `budget` is the number of bytes it has room for. the final result is text, or `{ text, summary }`, where `summary` is one line of at most 200 characters that names the call on its row in the transcript; without one the row shows the tool's name and its first argument. behind `wraith.capabilities.row_details` it may add `detail`, a text of up to 64 KiB the user sees in place of `text` when they open the row, and `facts`, up to 16 short lines under it. the assistant is sent neither. streamed results are ignored. the reply must arrive within 30 seconds, unless the tool is `long`. the host writes private values in the reply as references again, then cuts text beyond the budget, so keep the reply inside it and say where the rest is. job queries made inside the handler are [made for the assistant](workspace.md#queries-made-for-the-assistant): the host keeps them to the calling conversation and to output the user shares. a failed call, or one whose arguments do not fit the schema, is answered with the failure, so the assistant can correct itself.

each call counts toward `execution.tool_calls` for the turn, not toward `max_jobs`; a call past the limit is not made and ends the turn. when the context has no room for a reply, the conversation compacts first, or asks to. the handler is called once: a reply that arrives to a context that has filled up meanwhile is kept through the compaction, and shortened if it still does not fit.

### a call the turn waits after

a tool answered in place that finishes with `rest = true`, behind `wraith.capabilities.tool_rest`, needs nothing more from the assistant now: the reply is stored and the turn waits instead of asking the model again. use it when the next word is the user's, or when a job of yours tells the rest later. the turn is not stopped. the other calls of the same answer still run, and the assistant goes on at once when one of them did not rest, failed or was refused. otherwise it reads the reply when the user sends a prompt or shares output, or when a package [tells](workspace.md#tell-a-conversation) the conversation something that wakes it.

### a call that runs a command

a tool answered in place can [start a job](workspace.md#commands-and-output) and answer with how it ended. register it with `long = true`, and with `references = true` when the assistant writes the command: the workspace fills private values in and quotes them for the shell.

```lua
local waits = {}
wraith.tools.register("check", {
  description = "run the project's checks",
  inline = true,
  long = true,
  parameters = { type = "object", additionalProperties = false },
  run = function(ctx)
    local id = ctx.invocation.id
    wraith.jobs.start({ command = "make check", share_output = true }, function(started)
      if not started.data.ok then
        wraith.invocation.fail(id, started.data.error.message)
        return
      end
      local job = started.data.result.id
      wraith.tools.meanwhile(id, { text = "the checks run on as job " .. job, after_ms = 120000 })
      waits[job] = wraith.invocation.defer(id, function()
        wraith.invocation.finish(id, { text = "the checks ended", job = job })
      end)
    end)
  end,
})
wraith.events.on("jobs_changed", function(ctx)
  for _, job in ipairs(ctx.data.items) do
    if waits[job.id] and job.waiting and not job.running then
      wraith.invocation.resume(waits[job.id])
      waits[job.id] = nil
    end
  end
end)
```

the job belongs to the call. in `jobs_changed` it is `waiting` as long as the call is out, also once it ended. stopping the turn stops it. the call is never made a second time, so the command runs once even when a private value changes meanwhile; both values are written as references in the reply. a reply that names an ended job of the package in `job` settles it in the same save, so nobody is told twice. with `share_output`, the files it named in `writes` follow the reply as rows with their diff. a job no reply names stays in `jobs_changed` with `waiting = false`.

`wraith.tools.meanwhile(id, { text, summary, detail, facts, after_ms })`, behind `wraith.capabilities.tools_meanwhile`, leaves the answer the call gets if the turn has to go on before the job ended: after `after_ms` milliseconds when it is given, on `/background`, when the user sends a prompt or shares output, and on `/reload`. the job runs on, its item in `jobs_changed` is no longer `waiting`, and the callbacks of the call are not run any more. a call that has a job and left no such answer is answered with the id of the job. the row of a call with one job gives way to the row of the message that tells how it ended. without a job, the turn waits for the tool.

### a change to a file

a tool answered in place does not write a file of the user's itself. behind `wraith.capabilities.tool_changes` it finishes with the change and leaves it to the workspace:

```lua
wraith.tools.register("mark_checked", {
  description = "note in a file that it was checked",
  inline = true,
  parameters = {
    type = "object",
    properties = { path = { type = "string" } },
    required = { "path" },
    additionalProperties = false,
  },
  run = function(ctx)
    local path = ctx.data.arguments.path
    wraith.invocation.finish(ctx.invocation.id, {
      text = "marked " .. path .. " as checked",
      summary = "mark " .. path,
      change = { path = path, content = "checked\n" },
    })
  end,
})
```

`path` is absolute or relative to `ctx.data.directory`, the directory the assistant's commands run in, and `content` is the whole file as it would be, at most 1 MiB. the workspace reads the file, works out the diff and decides who is asked by the [mode](../execution.md#changes-to-files): the user with the diff in front of them, or nobody. `expect`, behind `wraith.capabilities.file_tokens`, is the `token` that [`fs.read`](services.md#filesystem) gave for the text the change was made from, or `"missing"` for a file that must not exist yet. without it, what is saved while the tool works is overwritten. a change that is made is written atomically over exactly the file the diff was made from, with the file's mode kept, 0644 for a new file and missing directories made. `text` is then the reply the assistant reads, and the row shows `summary` with the lines added and removed and keeps the diff. a change that cannot be made, because the file changed meanwhile or is not as expected, is not a regular file, is too large or already holds the text, is answered as a failed call with the reason. a change the user declines ends the turn. the handler is not called again for any of this, and the 30 seconds end when it finishes, not when the user decides.

`scope = "own"`, behind `wraith.capabilities.tool_scope`, keeps a tool to the user's own conversation: one it started, such as an agent, is not offered it, and a call there is refused as if there were no such tool.

`free_text = true`, behind `wraith.capabilities.tool_free_text`, is for a tool whose arguments carry text that is not the model's own, such as a file's. references to the user's variables are resolved in its arguments as in any other tool's, but `wraith::NAME` with no such variable is left as written, where any other call is refused for it: in a file it is text like any other.

`references = true`, behind `wraith.capabilities.tool_references`, gives an inline tool its arguments as they were written, in `prepare` and in `run`: `wraith::NAME` stays a reference, and one to a variable nobody set still refuses the call. it is for a tool that hands the text on to something that fills the values in itself.

`long = true`, behind `wraith.capabilities.tool_long`, lets an inline tool take up to 24 hours to answer instead of 30 seconds. the turn waits for it, and stopping the turn ends the call. `prepare` keeps its 30 seconds.

`hides = true`, behind `wraith.capabilities.tool_hides`, is for an inline tool whose answer holds output the user may want to keep from the assistant. a [gate](#gates) can then allow the call and hide what comes of it: `run` gets `ctx.data.hidden = true`, and every [job](workspace.md#commands-and-output) it starts is hidden whatever it asks for. your answer is what the assistant reads, so say there how it ended and nothing it printed.

schemas use the [supported, bounded subset of JSON Schema draft 2020-12](tool-schemas.md). the root must describe an object. remote references, recursive references and unsupported keywords are rejected at registration. a schema is limited to 32 KiB and the arguments of a call to 256 KiB. use `wraith.json.array({})`, `wraith.json.object({})` and `wraith.json.null` when empty container types or null values matter. integer values must fit the exact JSON-to-Lua number range, from `-9007199254740991` through `9007199254740991`.

### a file the reply holds

a tool answered in place whose reply gives the assistant a file of the user's names the file: it finishes with `{ text = text, summary = row, read = { path = path } }`, behind `wraith.capabilities.tool_reads`. where [reads ask](../execution.md#what-the-assistant-is-given-unasked) the workspace keeps the reply until the user allows it, shows them the text on request, and ends the turn with nothing shared when they decline. where reads do not ask, the reply goes on as any other. a reply that names no file is never held, so name it also when the reply only says the file is missing or lists a directory. the handler is not called again, and its 30 seconds end when it finishes.

## conversations beside the screen

```lua
wraith.tools.register("agent", {
  description = "hand a task to another conversation",
  background = true,
  parameters = {
    type = "object",
    properties = { prompt = { type = "string" }, label = { type = "string", maxLength = 40 } },
    required = { "prompt" },
    additionalProperties = false,
  },
  run = function(ctx)
    wraith.conversations.run(ctx.invocation.id, {
      prompt = ctx.data.arguments.prompt,
      label = ctx.data.arguments.label,
    })
  end,
})
```

`wraith.conversations.run(id, options)` runs a prompt in a conversation of its own, beside the one on screen, on behalf of the tool call. it is accepted once per invocation, only from a tool registered with `background = true`, and only when the conversation on screen made the call. a conversation started this way cannot start another, even after you open it on screen. up to 8 run at once.

| option | meaning |
| --- | --- |
| `prompt` | required first user message |
| `label` | one line of at most 40 characters, shown on approvals and the status line |
| `notice` | a row written before the prompt in wraith's own voice |
| `fork` | start from a copy of the calling conversation's saved history up to this tool call, instead of an empty one |
| `resume` | session id of a conversation the caller started earlier, or the id of the job that runs it while it works; excludes the other options except `prompt` and `interrupt` |
| `interrupt` | with `resume`: end what a working conversation is doing and put the prompt in its place, instead of queueing behind it |

the conversation uses the workspace's provider, model, private values, approvals and command limits. its requests for approval are shown over the current view, named with the label, and act only on that conversation. it never asks about context: it compacts when it must.

private values the host resolved in the tool's arguments are stored in the conversation as references again, never as values.

`wraith.conversations.stop(name)`, behind `wraith.capabilities.conversation_stop`, stops a working agent of the user's own conversation from any callback: by its name, its conversation id, the id of the job it works under, or the start of an id. it is what the user's own stop does, so the agent's commands stop with it; an agent at rest has nothing to stop and the user is told so.

the job's output names the conversation as soon as it starts, so the id is there even when the call is stopped. the conversation ends at its final rest, when it owes no model call and none of its commands run, or when a step fails. the host then finishes the invocation with a plain-text report, so the calling model gets it with the completion notice:

```text
conversation 0123456789abcdef01234567 started
┆ ran nmap -sV 10.0.0.5 · exit 0 · 4.2s
conversation 0123456789abcdef01234567 replied

the final reply
```

between the two, the conversation writes one line led by `┆` for each step it takes: a request it made, a result it got, a prompt it was sent. the lines are there for `task_output`, `task_search` and `/jobs` to read while it works. they are capped at 200 characters, come only from what the conversation stored, so private values stay references and withheld output stays out, and they are left out of the completion notice, which carries the report.

the report line names the session and `replied`, `ended`, `failed` or `stopped`, followed by the status notice unless it replied. a reply is reported only when this run produced one. the session id is what `resume` takes, and only the conversation that started it may use it. resuming a conversation that is still working queues the prompt for it and finishes the new call at once. with `interrupt`, the reply it is writing is cut off, a request waiting for approval is dropped and the commands of its current step are stopped; the prompt is then sent ahead of anything already queued. stopping the tool call, with `task_stop`, `/jobs`, a reload or unloading the owner, stops the conversation and its commands; what it wrote stays saved. started conversations stay out of `/resume` and appear in `sessions.list` only with `session` set to their parent.

## replacement and ownership

provider and tool names use lowercase letters, digits, `_` and `-`, beginning with a letter, up to 64 characters. pass `replace = true` to cover an existing definition. unregistering with `wraith.providers.unregister(name)` or `wraith.tools.unregister(name)` removes the caller's definition and reveals any earlier live owner.

an invocation already bound to a definition keeps that implementation when another definition replaces it. new calls use the accepted replacement. unloading the original owner cancels its existing calls. a rejected unload leaves them running.

## invocation replies and cancellation

| API | behavior |
| --- | --- |
| `wraith.invocation.emit(id, value)` | queue a stream delta |
| `wraith.invocation.finish(id, value)` | queue the terminal result |
| `wraith.invocation.fail(id, message)` | queue a terminal error |
| `wraith.invocation.cancelled(id)` | test whether the call can still accept work |

replies are host effects. they become visible only after earlier effects in that callback succeed. the current callback must belong to the same invocation to emit, finish or fail. returning without a reply leaves the invocation pending until a continuation replies or the deadline expires.

managed resources, scheduled callbacks, dialog callbacks, workspace query callbacks and explicitly nested host callbacks inherit their originating invocation. continuations receive `ctx.invocation.id`; resource callbacks also retain their normal `ctx.resource` and `ctx.data` fields. finishing, failing, cancellation, owner unload or runtime close stops managed children and invalidates later effects. cancellation requests process termination; it does not claim that an operating-system process has already been reaped.

`wraith.schedule(callback, {detached = true})` opts a scheduled callback out of that inheritance after the host accepts its scheduling effect. use it for shared work, not for replying to the original request. it retains plugin ownership and ordinary input checks. [detached scheduling](../plugins.md#deferred-callbacks) documents cancellation and delivery boundaries.

raw `os.execute`, unmanaged subprocesses and arbitrary external side effects are outside this cleanup mechanism. use [managed services](services.md) for owned asynchronous work.

## deferred invocations

check `wraith.capabilities.deferred_invocations` before using these functions. defer keeps a provider or tool request pending while another callback prepares its continuation. it does not extend the request deadline or block the Lua actor.

| API | behavior |
| --- | --- |
| `wraith.invocation.defer(id, callback, options?)` | retain the current request and return an opaque handle |
| `wraith.invocation.resume(handle)` | queue the held callback once; return whether it was queued |
| `wraith.invocation.cancel_deferred(handle)` | stage cancellation of held or queued work; return whether it changed |

defer accepts exactly two or three arguments: the current invocation id as a string, a function and optional options. options must be a plain table containing only `cleanup = function`; omitted options, `nil` and `{}` install no cleanup. resume and cancel_deferred each accept exactly one string. numbers are not converted to strings.

handles belong to their creating plugin and runtime. missing, terminal or already consumed handles return false; using a live handle from another owner raises an error. resuming an already queued handle returns false. canceling a queued handle removes its pending receipt. do not parse, persist or pass handles between runtimes.

these functions require runtime callbacks. initial configuration, pure hooks, module metadata and teardown cannot call them. package setup reached from a live runtime callback can defer work transactionally. only one continuation may be held for an invocation at a time, with at most eight accepted captures over its lifetime. held continuations and pending cleanup share the 128-slot scheduler limit with ordinary schedules.

### resuming after shared work

```lua
local function hold_request(ctx)
	local id = assert(ctx.invocation).id
	local handle = wraith.invocation.defer(id, function(current)
		wraith.invocation.finish(current.invocation.id, {
			directory = current.session.directory,
		})
	end, {
		cleanup = function(reason)
			wraith.notify("request stopped: " .. reason)
		end,
	})

	wraith.schedule(function()
		-- shared work can resume this request without inheriting its cancellation.
		wraith.timer.start(100, function()
			wraith.invocation.resume(handle)
		end)
	end, { detached = true })
end
```

use `hold_request` as a model-tool callback. replace the timer with managed shared work when needed. the resumed callback receives the original immutable native request in `ctx.data`, its original `ctx.invocation` identity, and a fresh workspace snapshot. editing the earlier Lua `ctx.data` does not change the retained request. a different invocation may queue the resume, but the resumed callback belongs to the original request.

defer, resume and cancellation take effect only after the host accepts their registration transaction. rejection restores prior accepted reservations. captured Lua tables and upvalues remain mutable; changes to them are not rolled back with host registrations. a resumed callback consumes its reservation before it runs; an error or rejected registration cannot restore that consumed callback. capturing again creates a new reservation. a terminal reply and deferred transition for the same invocation in one transaction are rejected. do not rely on stream effects after a cancellation that ends their parent.

### cleanup and cancellation

cleanup belongs to a pending reservation, not the whole invocation. starting the resumed callback consumes it; completing or failing the resumed callback does not run that old cleanup. while work remains held or queued, native completion, failure, cancellation, timeout or release can queue cleanup once. its only argument is `"completed"`, `"failed"`, `"canceled"`, `"expired"` or `"released"`. releasing the native Go invocation handle can produce `"released"`; closing the runtime discards all pending cleanup.

cleanup has no original invocation authority, request payload or context argument. workspace APIs read its fresh dispatch snapshot. it can schedule managed work owned by its plugin, subject to ordinary callback and input checks. changed input may reject UI mutations. unloading the creator or closing the runtime prevents pending cleanup from running. cleanup errors, timeouts and rejected registration changes do not retry the consumed callback. direct filesystem or process effects from trusted Lua cannot be rolled back.

cleanup is asynchronous. keep critical resource ownership in [managed services](services.md), and use cleanup for pending-request bookkeeping. it is not a guaranteed shutdown hook.

## limits and failures

| item | limit |
| --- | --- |
| hooks | 32 per kind |
| gates | 32 |
| hidden texts | 10000 of 16 KiB each |
| hook payload | 1 MiB, 4096 messages |
| hook callback | 100 ms cooperative execution |
| hook chain | 1 second including queue wait |
| provider names | 32 |
| tool names | 64 |
| replacement layers | 32 per name |
| live invocations | 32, gates not counted |
| retained invocation handles | 128 |
| deferred captures | 8 per invocation, one pending continuation |
| pending schedules, continuations and cleanup | 128 shared slots |
| queued stream output | 64 chunks and 1 MiB per invocation |
| invocation payload | 1 MiB, depth 32, 16384 values |
| default discovery deadline | 30 seconds |
| default chat deadline | 10 minutes |
| model tool deadline | `execution.command_timeout` |
| Go host invocation deadline | 1 millisecond through 24 hours; defaults to 10 minutes for tools |

the explicit invocation deadline belongs to the Go host API; provider and tool registrations do not expose a Lua timeout option.

stream overflow ends the call with an error and cancels its children. the terminal result remains available after queued deltas. consuming a delta releases its queue charge; closing the host handle releases retained results and any unclaimed start. callback errors fail the invocation and roll back its uncommitted registrations and reservations. effects already accepted by the host are not undone.

cooperative deadlines interrupt Lua bytecode. a blocking native Lua function can still occupy the actor until it returns. callers can cancel and release their waits independently; managed asynchronous services avoid this blocking path.
