# lua services

[configuration and plugins](../plugins.md) explains loading, mappings, commands and trust. these services use the same runtime and package ownership. the [package manager](packages.md) uses them for git processes, private staging files and atomic publication.

[asynchronous event matching](event-patterns.md#asynchronous-batches) uses this resource lifecycle to compile and test bounded glob batches outside the Lua VM.

## resource lifecycle

`wraith.capabilities.managed_resources` reports the handles described here. asynchronous calls return an opaque resource id. setup reserves work; the host activates it after installing the configuration. callback-created work starts after preceding host actions succeed. rejected setup, rejected registration changes and abandoned action chains discard their reservations.

resource callbacks receive the current workspace snapshot plus:

| field | value |
| --- | --- |
| `ctx.resource.id` | resource handle |
| `ctx.resource.kind` | resource kind or progress event name |
| `ctx.resource.sequence` | increasing event sequence |
| `ctx.resource.revision` | resource revision |
| `ctx.resource.final` | whether this is a terminal event |
| `ctx.data` | detached event data |

terminal data contains `state`, `done`, `result` and optional `error`. successful worker output is under `ctx.data.result`. progress data uses `ctx.data` directly. `done` reports whether the worker has returned; cancellation can be reported before a blocking operating-system call returns.

| API | behavior |
| --- | --- |
| `wraith.resource.status(id)` | inspect retained state, result, error and dropped progress count |
| `wraith.resource.cancel(id)` | request cancellation; repeated cancellation is harmless |
| `wraith.resource.release(id)` | discard the handle after preceding callback effects; cancel outstanding work |

handles belong to the runtime and package that created them. callbacks run under that owner. another package cannot use the handle through these APIs. unload and reload cancel owned resources. completed handles remain queryable until released; release handles you no longer need.

Lua exceptions in a resource callback cancel its remaining work and disable that callback for queued events. `callback_error` remains available in status and terminal data. all Lua callbacks run on the VM owner, never on worker goroutines. terminal events remain deliverable when progress notifications fill their queue. progress may coalesce; a sequence gap does not imply a missing terminal result.

a runtime retains at most 128 handles and admits at most 32 reserved or unfinished workers. cancellation does not free worker capacity until the worker returns. progress queues allow up to 256 events and 8 mib of accounted payload; one event in delivery and terminal results are separate. capture notifications coalesce or report dropped progress; protocol events apply backpressure. a single progress event larger than the byte budget is rejected. retained results and process output have their own per-operation bounds; these are not a total Lua memory limit.

resource callbacks have a 250 ms cooperative Lua deadline. raw native calls can outlast it. event dispatch stays ordered, but nested or deferred host actions may finish after a later event callback. explicit resource updates survive unrelated typing and focus changes; stale implicit draft or current-window edits are discarded. keymap registration conflicts are checked independently.

managed lifecycle is not a sandbox. plugins have the user's account authority through trusted Lua libraries. synchronous filesystem calls run immediately and are not rolled back. cancellation checks prevent queued work from starting, but cannot undo a completed rename or interrupt every kernel call.

## json

```lua
local json = wraith.json
local value = json.decode('{"items":[],"selection":null}')
assert(value.selection == json.null)

local encoded = json.encode({
  items = json.array(),
  metadata = json.object(),
  selection = json.null,
})
```

| API | behavior |
| --- | --- |
| `json.encode(value, options?)` | return a JSON string, with optional limits and indentation |
| `json.decode(text, options?)` | return a Lua value, preserving nulls and container kinds, with optional limits |
| `json.null` | explicit null singleton; use it instead of `nil` |
| `json.array(table)` | mark a table as an array; omitted table creates an empty array |
| `json.object(table)` | mark a table as an object; omitted table creates an empty object |

decoded arrays retain null elements. unmarked empty tables encode as objects. nonempty consecutive integer-keyed tables encode as arrays; string-keyed tables encode as objects. constructors mark the supplied table in place.

encoding rejects cyclic, mixed or sparse tables, functions, unsupported userdata, nonfinite numbers and invalid utf-8 strings or keys. decoding rejects invalid utf-8, unmatched surrogate escapes, malformed JSON and trailing values. strings preserve embedded nul, newline and valid Unicode characters. repeated object keys use the last value.

numbers use Lua's floating-point representation. integers beyond its exact range can lose precision; store identifiers and large counters as strings. JSON is text, not a binary transport. filesystem, HTTP and process payloads carry exact byte strings separately.

default limits: 1 mib input and encoded output, depth 32 and 16,384 traversal nodes. the root has depth zero and counts as a node. each value and object key counts as a node; object keys also count toward the string-byte budget. decoding or encoding errors raise Lua errors and can be caught with `pcall`.

object keys are written in order, and `<`, `>` and `&` as they are. `{ indent = 2 }`, behind `wraith.capabilities.json_indent`, writes one value to a line for people to read, with 1 to 8 spaces for each level.

encoding accepts limits when `wraith.capabilities.json_encode_limits` is true, decoding when `json_large` is:

```lua
local snapshot = json.encode(value, {
  max_depth = 16,
  max_nodes = 4096,
  max_bytes = 128 * 1024,
})
```

| limit | default | maximum | measurement |
| --- | --- | --- | --- |
| `max_depth` | 32 | 32 | nesting depth from the root at zero |
| `max_nodes` | 16,384 | 131,072 | values and object keys, including the root |
| `max_bytes` | 1,048,576 | 8,388,608 | total utf-8 bytes in strings and keys, and the bytes of the document |

each supplied limit must be a positive finite integer within its maximum. omitted fields, `nil` options and an empty options table use the defaults. unknown fields, numeric strings, fractions and extra arguments raise errors. `json_large` reports the maximums above the defaults, for a file of your own that may grow; what is passed to other calls keeps its own limits. native traversal rejects oversized values before returning a string; callers can retain that string and decode it later without copying tables in Lua.

## text

`wraith.text.hash(text)`, behind `wraith.capabilities.text_hash`, is the sha256 of a text as 64 lower-case hex digits.

`wraith.text.diff(before, after)`, behind `wraith.capabilities.text_diff`, compares two texts of at most 1 MiB line by line. it returns `{ text, added, removed }`: the unified hunks with three lines around each change, as the change of a file is shown, and how many lines were added and removed. `text` is empty when nothing differs, and names no file.

## shell source

`wraith.capabilities.shell_source` reports these two. they tell a package what a shell command would run without running it, and let it put text into one. wraith reads commands the same way itself to put private values into them, and the approval package does in [auto mode](../execution.md).

```lua
local known = { ls = true, pwd = true }
local source, why = wraith.shell.parse(text)
if not source then return ask(why) end
for _, command in ipairs(source.commands) do
  local program = command.words[1]
  if not program or not known[program.text or ""] then return ask("it runs something else") end
  if #command.redirects > 0 or #command.assignments > 0 then return ask("it may write a file or change how it runs") end
end
```

`shell.parse(source)` returns `{ simple, commands }`, or `nil` and a reason. it takes less than 128 KiB with up to 4,096 words, and reads it as bash does. `commands` has an entry for everything that has words, assignments or redirects of its own, in the order it is written: in a pipe, a loop, a function or inside another word. `simple` says that there is nothing but commands joined by `;`, a new line, `&&`, `||` and pipes, none left running behind.

`shell.outline(source)`, behind `wraith.capabilities.shell_outline`, returns the same and does not stop at what a shell may read in another way: a carriage return, more words, a line continued after `$` or a `coproc`. source with more than 16384 words and commands is refused. use it to see which files a command names, never to decide whether it may run.

`shell.writes(source)`, behind `wraith.capabilities.shell_writes`, lists the files a command names as places it writes to: by a redirection, `tee` or `sed` in place. an unquoted `~` at the start of one is written out as the home directory. it is for `writes` in [`jobs.start`](workspace.md). a path the shell computes is left out, and so is a relative one after the command changed its directory. it is what the command says and not all that it does, so never decide by it whether a command may run.

| field of a command | meaning |
| --- | --- |
| `words` | the program and its arguments; empty for a redirect or assignment alone. `export` and the like are programs here |
| `assignments` | `{ name, value }`; an array and an element of one have no `value` |
| `redirects` | `{ op, target }`, where `op` leaves out the descriptor, so `2>&1` has `>&`, and the target of `<<` is its end mark |
| `inner` | it runs to make a word of another command, as in `$(...)`, backticks and `<(...)` |

a word, the value of an assignment and the target of a redirect are `{ first, last, text, pattern }`:

- `first` and `last` are byte positions, so `source:sub(word.first, word.last)` is the word as it is written, quotes included.
- `text` is there only when the shell makes exactly this one word of it. compare names and paths with `text`.
- `pattern` still has `$NAME`, wildcards and a leading `~` in it, and is there when nothing is run to get the word. without either, the shell decides what the word is.

treat what you cannot tell as the worst case. a source that a shell may read in another way than the parser is refused with a reason: a carriage return, for example, a line continued after a dollar sign, or a coprocess. another shell than bash can differ in more: zsh puts the path of `ls` in place of `=ls`.

`shell.quote(text)` returns the text as one word for sh, bash and zsh, or `nil` and a reason for a null byte. fish reads a backslash between single quotes differently. to put text in place of a word, replace it from `first` to `last`, the last word first, and never in an `inner` command: inside backticks a quote does not protect what it holds.

## whether a path fits a glob

```lua
if wraith.paths.match("src/**/*.{ts,tsx}", "src/ui/app.tsx") then return check() end
```

`paths.match(pattern, path)`, behind `wraith.capabilities.paths_match`, tells whether a path written with slashes is one a glob stands for, as `files` of a [search](#searching) does: `*` and `?` stay within a folder, `**` goes through folders, `{a,b}` is either and `[a-z]` one of these. a pattern without a slash is compared with the name, at any depth; one that begins with a slash or `./` is not, and starts where the path does. nothing is looked up. it returns `nil` and a reason for a pattern that is none, or is longer than 1,024 bytes or too large, and for a path of more than 4,096 bytes.

## what wraith keeps to itself

```lua
if wraith.paths.secret(path) == "in" then return refuse("that is where wraith keeps private values, keys and sign-ins") end
```

`paths.secret(path, options)`, behind `wraith.capabilities.paths_secret`, tells whether a path leads to a file that holds what the assistant is not given: the private values, `config.yaml` with its earlier copies, and the sign-ins. it returns `"in"` for such a file and for everything below such a folder, `"above"` for a folder with one somewhere below it, and nothing for any other path. links are followed, except one that only a wildcard finds, and the file need not exist. with `pattern = true` the path has the wildcards of a shell in it, and a part with a `$` may be anything. it says nothing about secrets elsewhere, such as an ssh key.

## filesystem

```lua
local fs = wraith.fs
local root = wraith.paths.stdpath("data") .. "/packages"
fs.mkdir(root, { parents = true })
fs.write(root .. "/lock.json", wraith.json.encode({}), {
  overwrite = true,
  mode = 384,
})

fs.read_async(root .. "/lock.json", function(ctx)
  if ctx.data.state == "completed" then
    local lock = wraith.json.decode(ctx.data.result.data)
    wraith.notify("lock loaded")
  else
    wraith.notify(ctx.data.error or ctx.data.state)
  end
  wraith.resource.release(ctx.resource.id)
end)
```

synchronous methods return a result table or raise an error. every method but `lock` and `search_async` also has an `_async` variant with the same arguments followed by a callback; it returns a resource id. options may be omitted or `nil`. async operation failures arrive in terminal event data.

| method | options | result |
| --- | --- | --- |
| `fs.read(path, opts)` | `offset=0`, `max_bytes=1048576`, `token=false` | `path`, exact `data`, `offset`, `next_offset`, `truncated`, and with `token=true` `token` |
| `fs.write(path, data, opts)` | `overwrite=false`, `mode=384` | `path`, bytes written |
| `fs.stat(path, opts)` | `follow=false`, `missing_ok=false` | `path`, `exists=true`, `size`, `mode`, `type`, `modified_ms`, and with `follow=true` `resolved`, the path with every link followed; absent paths with `missing_ok=true`: `path`, `exists=false` |
| `fs.list(path, opts)` | `offset=0`, `limit=1024` | `path`, `entries`, `next_offset`, `truncated` |
| `fs.mkdir(path, opts)` | `parents=false`, `mode=448` | `path` |
| `fs.remove(path, opts)` | `recursive=false` | `path` |
| `fs.rename(source, destination, opts)` | `overwrite=false` | source `path` |

paths resolve against the process working directory when the call is made. paths must be nonempty, contain no nul and fit within 4,096 bytes. `~` and environment substitutions are not expanded. use `paths.stdpath` for application directories.

reads require regular files and follow file symlinks. `max_bytes` accepts 1 through 4,194,304, and a longer file is read in parts. read offsets are byte offsets, including positions inside a utf-8 sequence. read data preserves every byte. writes accept at most 8 mib.

`token = true`, behind `wraith.capabilities.file_tokens`, reads a whole file of at most 1 MiB, without `offset` or `max_bytes`, and adds a `token` for the state it is in: its content, times and mode and the file itself, behind any links. a tool that [changes the file](extensions.md#a-file-the-call-changes-or-reads) hands it back, so that nothing saved in between is lost.

writes create a private temporary file in the destination directory, write and sync its contents, then install it atomically. `overwrite=false` never replaces an existing entry, including a symlink. `overwrite=true` replaces the destination entry rather than following a destination symlink. failures before installation preserve the old destination and remove the temporary file. replacement uses the requested mode, not the old file's permissions. the directory is not synced, so this API does not promise crash durability.

`fs.lock(path, work)`, behind `wraith.capabilities.file_locks`, keeps two running wraiths out of the same files while one reads and writes them. it calls `work` while it holds the lock of `path`, a file it creates when there is none, and returns what `work` returns:

```lua
local root = wraith.paths.stdpath("data")
wraith.fs.lock(root .. "/counter.lock", function()
  local path, count = root .. "/counter", 0
  if wraith.fs.stat(path, { missing_ok = true }).exists then
    count = tonumber(wraith.fs.read(path).data)
  end
  wraith.fs.write(path, tostring(count + 1), { overwrite = true })
end)
```

the lock ends with `work`, also when it raises an error. when another program keeps the lock for longer than 100 ms, `fs.lock` raises an error and `work` is not called. it is an advisory `flock`, so it only holds back programs that lock the same file. lock a file of its own, not one that is replaced by `fs.write`. it has no `_async` variant.

modes are decimal permission bits: `384` is `0600`, `420` is `0644`, `448` is `0700` and `493` is `0755`. values above `511` are rejected. parent directories created by `mkdir` use the requested mode, subject to the process umask.

listing entries contain `name` and `type`; types are `file`, `directory`, `symlink` or `other`. `limit` accepts 1 through 1,024. each returned page is sorted by name. children removed before their metadata is read are skipped. `next_offset` counts scanned entries, including skipped children. offsets refer to the underlying directory enumeration, not a globally sorted snapshot. directory changes between pages can duplicate or skip entries.

`stat` inspects the symlink itself unless `follow=true`. with `missing_ok=true`, absent paths and paths beneath a nondirectory return `exists=false` without metadata. a final regular file still exists. a dangling symlink exists unless followed. permission errors, symlink loops and other filesystem failures still raise, or fail the async resource. both variants check cancellation after the stat syscall before classifying its result; a kernel call cannot be interrupted by this check.

recursive removal does not follow symlinks to their targets. rename uses an atomic no-replace operation by default; unsupported filesystems return an error. cross-filesystem moves are not copied automatically.

errors include the operation and path. sync calls can block the VM on slow filesystems. async calls check cancellation around reads and before atomic installation; filesystem operations already inside the kernel may finish after cancellation.

### searching

`fs.search_async(path, opts, callback)`, behind `wraith.capabilities.files_search`, looks through the files below a folder, or through one file, and leaves the program free meanwhile. with a `pattern` it finds lines, without one the files themselves:

```lua
wraith.fs.search_async(root, { pattern = [[func \w+Key]], files = "**/*.go", limit = 50 }, function(ctx)
  if ctx.data.state == "completed" then
    for _, match in ipairs(ctx.data.result.matches) do
      print(match.path .. ":" .. match.line .. ": " .. match.text)
    end
  end
  wraith.resource.release(ctx.resource.id)
end)
```

| option | default | meaning |
| --- | --- | --- |
| `pattern` | none | an [RE2 expression](https://github.com/google/re2/wiki/Syntax), compared with one line at a time |
| `files` | all | a glob the path of a file has to fit, from the folder that is searched. `*` and `?` stay within a folder, `**` goes through folders, `{a,b}` is either and `[a-z]` one of these. without a slash it is compared with the name, at any depth |
| `ignore_case` | `false` | for the `pattern` |
| `context` | 0 | up to 10 lines before and after each match, in `before` and `after` |
| `sort` | `"path"` | `"modified"` puts the files changed last first |
| `offset`, `limit` | 0, 1000 | the page: up to 100,000 matches or files to pass over, and at most 1,000 to return |
| `ignored` | `false` | look into what git ignores too |

the result has the `path`, `files` or `matches` with `{ path, line, text, before, after }`, whose paths start at the folder that was searched, and `skipped`, how many files and folders could not be read or hold more than 4 MiB. `next_offset` is there when more was found, and `truncated` says what ended the search: the `limit`, 256 KiB of text (`bytes`), 100,000 files (`files`) or 20 seconds (`time`). after the last two, search a smaller folder.

git does not have to be there. the `.gitignore` files of the folder, of those in it and of those above it up to the repository, `.git/info/exclude` and the user's own excludes file are read, and hold outside a repository too; that a file was added to git all the same is not known. a `.git` folder is never gone through and no link is followed. a path that is ignored itself is searched when it is the one you name. files that are not text have no lines to find.

what the assistant must not see is not found: the places [`wraith.paths.secret`](#what-wraith-keeps-to-itself) names are passed over, and private values are [references](extensions.md#private-values) before anything is compared, counted or cut, in names too. so a pattern cannot test for a value, and `wraith::NAME` finds where one stands. a value of several lines counts as one line.

## http

```lua
wraith.http.request({
  url = "https://example.com/status",
  method = "GET",
  headers = { Accept = "application/json" },
  timeout_ms = 5000,
  max_bytes = 65536,
}, function(ctx)
  local response = ctx.data.result
  if response and response.status then
    wraith.notify("status " .. response.status)
  end
  if ctx.data.error then
    wraith.notify(ctx.data.error)
  end
  wraith.resource.release(ctx.resource.id)
end)
```

`wraith.http.request(options, callback)` reserves an asynchronous request and returns its resource id.

| option | default and limits |
| --- | --- |
| `url` | required absolute http or https URL; at most 8 kib |
| `method` | `GET`; valid HTTP token, at most 32 bytes |
| `headers` | string-to-string table; at most 128 entries and 64 kib combined |
| `body` | empty exact byte string; at most 4 mib |
| `timeout_ms` | `30000`; integer from 1 through 300000 |
| `max_bytes` | `1048576`; integer from 1 through 4194304 |
| `redirects` | `0`; integer from 0 through 10 |

request headers reject control characters and malformed names. the host header comes from the URL. ordinary TLS certificate verification stays enabled. redirects are disabled by default; when enabled, HTTPS-to-HTTP redirects and non-HTTP schemes are rejected. proxy environment variables follow Go's default HTTP transport.

the result contains `status`, final `url`, `headers`, exact byte `body`, `truncated` and `complete`. header values are arrays so repeated response headers survive. non-2xx statuses are HTTP results, not transport errors.

responses stop at `max_bytes`; `truncated=true` and `complete=false` identify a bounded prefix. transport failures after response headers retain the available status and partial body under `result`, with the cause in `ctx.data.error`. redirect-policy failures may contain headers without a body. explicit cancellation can report immediately before the worker has a partial response to retain. response headers are capped at 64 kib.

## timers

```lua
wraith.timer.start(1000, function(ctx)
  if ctx.resource.final then
    wraith.resource.release(ctx.resource.id)
    return
  end
  wraith.notify("tick " .. ctx.data.tick)
end, { repeat_ms = 1000 })
```

`wraith.timer.start(delay_ms, callback, options)` returns a resource id. omit `repeat_ms` for a one-shot timer. delay and repeat interval must be integer milliseconds from 1 through 86,400,000. zero-delay busy loops are rejected.

a one-shot timer reports one terminal completion, with `tick=1` and `elapsed_ms` under `ctx.data.result`. a repeating timer emits progress events with `ctx.resource.kind="tick"` and `tick`, `elapsed_ms` directly under `ctx.data`. elapsed time starts at activation.

ticks coalesce when the host falls behind. the counter records emitted ticks, so callbacks may observe gaps. repeats schedule the next interval after emitting the current tick; this is not a wall-clock scheduler. cancel through `wraith.resource.cancel(id)`, then release when no longer needed. callback errors cancel repeating timers; unload and reload cancel them as well.

## processes

```lua
local id = wraith.process.start({
  argv = { "git", "status", "--short" },
  cwd = "/path/to/project",
  timeout_ms = 10000,
}, function(ctx)
  if ctx.resource.final then
    local output = wraith.process.output(ctx.resource.id)
    wraith.notify(output.data)
    wraith.resource.release(ctx.resource.id)
  end
end)
```

`process.start(opts, callback)` reserves a process and returns its resource id. this is a trusted plugin API, separate from model command approvals. no terminal input or output is inherited. default stdin is closed.

| option | default | behavior |
| --- | --- | --- |
| `argv` | required unless `shell` is set | consecutive array of 1 through 256 strings; 64 kib total |
| `shell` | unset | explicit shell command; cannot be combined with `argv` |
| `shell_path` | `/bin/sh` | absolute shell executable; requires `shell` |
| `cwd` | application working directory | child working directory; relative paths resolve when reserved |
| `env` | `{}` | string overrides; `false` removes a variable; up to 128 overrides |
| `clear_env` | `false` | start with an empty child environment |
| `stdin` | `false` | keep an input pipe open for `process.write` |
| `timeout_ms` | `0` | no deadline; otherwise 1 through 86,400,000 milliseconds |
| `max_output_bytes` | `262144` | retained tail per stream; 1,024 through 4,194,304 bytes |
| `mode` | `"capture"` | capture notifications or lossless `"protocol"` chunks |

arguments are passed directly to the executable. quoting and shell expansion apply only when `shell` is set. executable names without a path use the application's `PATH`; `env.PATH` changes the child's environment, not executable lookup. use an absolute executable path when overriding lookup matters. environment size is bounded to 1 mib. arguments, paths and environment values reject nul bytes.

`started` arrives before stdout or stderr events and includes `ctx.data.pid`. each stream event includes `stream`, `offset`, `next_offset` and `earliest_offset`. offsets count bytes independently for stdout and stderr; event sequence numbers order notifications across the handle.

capture mode retains a bounded tail and coalesces change notifications. query the bytes you need:

```lua
local page = wraith.process.output(id, {
  stream = "stderr",
  offset = 0,
  max_bytes = 65536,
})
```

`stream` defaults to `stdout`. `offset` defaults to zero. `max_bytes` defaults to 64 kib and accepts 1 through 1,048,576. results contain exact `data`, actual `offset`, `next_offset`, `earliest_offset`, `observed_bytes`, `truncated` and `more`. `truncated=true` means the requested prefix was already evicted. querying a completed process remains valid until release. cancellation before activation can finish without creating output streams; `process.output` then reports that the process has not started. use terminal status to distinguish this case from a running process with an empty output page.

protocol mode includes exact `ctx.data.data` bytes in each stream event. it preserves nul, invalid utf-8, partial Unicode sequences and framing bytes. operating-system reads can split or combine protocol frames. chunks are at most 32 kib. backpressure pauses producers when the event queue fills; it does not silently drop protocol bytes. parse protocol state in the event callback before deferring UI actions. callbacks dispatch in event order, but a nested UI action or editor can finish after a later event callback.

```lua
wraith.process.start({
  argv = { "/path/to/language-server", "--stdio" },
  stdin = true,
  mode = "protocol",
}, function(ctx)
  if ctx.resource.kind == "started" then
    local body = wraith.json.encode({
      jsonrpc = "2.0", id = 1, method = "initialize", params = {},
    })
    wraith.process.write(ctx.resource.id,
      "Content-Length: " .. #body .. "\r\n\r\n" .. body)
  elseif ctx.resource.kind == "stdout" then
    -- append bytes to your protocol parser here.
  end
end)
```

`process.write(id, bytes)` queues bytes and returns the accepted byte count. it does not wait for the child to read them. each write accepts at most 64 kib; pending input is bounded to 1 mib and 32 requests. full queues raise an error so the caller can retry later. `process.close_stdin(id)` queues EOF after earlier writes and rejects subsequent writes. both require a started process with `stdin=true`.

pipe failures produce a `stdin` event with `written` and `error`; terminal results also include `stdin_error` when present. a process's terminal result contains `pid` and `exit_code`; launch, timeout and nonzero-exit errors appear in terminal `error`. inspect lifecycle with `resource.status`, stop with `resource.cancel`, and discard with `resource.release`.

cancellation kills the process group and reaps the direct child. ordinary descendants are also stopped when the parent exits. descendants that create a separate session or process group can escape this cleanup. cancellation notification can precede reaping; `resource.status(id).done` distinguishes them. managed processes cannot detach from their owner.
