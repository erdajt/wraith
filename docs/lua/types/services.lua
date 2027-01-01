---@meta

wraith = wraith or {}

---@class Wraith.JSONLimits
---@field max_depth? integer positive depth limit, at most 32; root depth is zero
---@field max_nodes? integer positive traversal limit, at most 131072; 16384 when omitted; values and object keys count
---@field max_bytes? integer positive byte limit, at most 8388608; 1048576 when omitted; raw strings and the document are bounded

---@class Wraith.JSONEncodeLimits: Wraith.JSONLimits
---@field indent? integer 1..8 spaces for each level, one value to a line. behind wraith.capabilities.json_indent

---@class Wraith.JSONAPI
---@field null userdata explicit json null sentinel; distinct from absent nil fields
wraith.json = wraith.json or {}
wraith.json.null = newproxy(false)
---@param value Wraith.JSON
---@param limits? Wraith.JSONEncodeLimits
---@return string json
function wraith.json.encode(value, limits) end
---@param json string
---@param limits? Wraith.JSONLimits behind wraith.capabilities.json_large
---@return Wraith.JSON value
function wraith.json.decode(json, limits) end
---@generic T
---@param value? T[]
---@return T[] array tagged, including an empty array
function wraith.json.array(value) end
---@generic T
---@param value? table<string, T>
---@return table<string, T> object tagged, including an empty object
function wraith.json.object(value) end

---@alias Wraith.ResourceState 'reserved'|'running'|'completed'|'failed'|'cancelled'
---@class Wraith.ResourceCompletion<T>
---@field state Wraith.ResourceState
---@field done boolean true only when the worker has finished
---@field result? T
---@field error? string
---@field callback_error? string

---@class Wraith.ResourceStatus<T>: Wraith.ResourceCompletion<T>
---@field id string
---@field kind string
---@field revision integer
---@field sequence integer
---@field dropped integer coalesced or omitted capture notifications

---@class Wraith.TextAPI
wraith.text = wraith.text or {}
-- the sha256 of a text in lower-case hex. behind wraith.capabilities.text_hash.
---@param text string
---@return string
function wraith.text.hash(text) end
-- what turns one text into another. behind wraith.capabilities.text_diff.
---@param before string at most 1 MiB
---@param after string at most 1 MiB
---@return { text: string, added: integer, removed: integer } difference unified hunks without file names, empty when nothing differs, and the lines added and removed
function wraith.text.diff(before, after) end

---@class Wraith.ShellWord
---@field first integer byte position in the source, counted from one
---@field last integer
---@field text? string there only when the shell makes exactly this one word of it
---@field pattern? string the word with $NAME, wildcards and a leading ~ still in it; missing when something runs to get it
---@class Wraith.ShellAssignment
---@field name string
---@field value? Wraith.ShellWord missing for an array and an element of one
---@class Wraith.ShellRedirect
---@field op string
---@field target Wraith.ShellWord
---@class Wraith.ShellCommand
---@field inner boolean it runs to make a word of another command
---@field words Wraith.ShellWord[] the program first; can be empty
---@field assignments Wraith.ShellAssignment[]
---@field redirects Wraith.ShellRedirect[]
---@class Wraith.ShellSource
---@field simple boolean nothing but commands joined by ; a new line, &&, || and pipes
---@field commands Wraith.ShellCommand[] every command the source holds, in the order it is written
---@class Wraith.ShellAPI
wraith.shell = wraith.shell or {}
-- reads what a shell command would run, without running it. behind wraith.capabilities.shell_source.
---@param source string below 128 KiB
---@return Wraith.ShellSource? source nil when nothing certain can be said
---@return string? reason
function wraith.shell.parse(source) end
-- reads source like parse, also where a shell may read it in another way. it serves to see what a command names, never to
-- decide on it or to change it. behind wraith.capabilities.shell_outline.
---@param source string below 128 KiB
---@return Wraith.ShellSource? source nil when it is no shell source
---@return string? reason
function wraith.shell.outline(source) end
-- lists the files a command names as places it writes to. behind wraith.capabilities.shell_writes.
---@param source string
---@return string[] paths
function wraith.shell.writes(source) end
-- writes text as one word for sh, bash and zsh. behind wraith.capabilities.shell_source.
---@param text string
---@return string? word nil for a null byte
---@return string? reason
function wraith.shell.quote(text) end

---@class Wraith.ResourceAPI
wraith.resource = wraith.resource or {}
-- owner-scoped; at most 32 unfinished workers/reservations and 128 retained handles.
---@param id string
---@return Wraith.ResourceStatus
function wraith.resource.status(id) end
---@param id string
function wraith.resource.cancel(id) end
-- ordered release invalidates the handle; release completed handles to recover capacity.
---@param id string
function wraith.resource.release(id) end

---@class Wraith.FilePathResult
---@field path string absolute source path
---@class Wraith.FileRead: Wraith.FilePathResult
---@field data string exact bytes, not necessarily utf-8
---@field offset integer
---@field next_offset integer
---@field truncated boolean
---@field token? string stands for the state the file is in; there when it was asked for
---@class Wraith.FileWrite: Wraith.FilePathResult
---@field bytes integer
---@alias Wraith.FileKind 'file'|'directory'|'symlink'|'other'
---@class Wraith.FileStat: Wraith.FilePathResult
---@field exists true
---@field size integer
---@field mode integer permission bits
---@field type Wraith.FileKind
---@field modified_ms integer
---@field resolved? string the path with every link on the way followed; with `follow=true`
---@class Wraith.FileMissing: Wraith.FilePathResult
---@field exists false
---@alias Wraith.FileStatResult Wraith.FileStat|Wraith.FileMissing
---@class Wraith.FileList: Wraith.FilePathResult
---@field entries {name: string, type: Wraith.FileKind}[]
---@field next_offset integer
---@field truncated boolean

---@class Wraith.FSReadOptions
---@field offset? integer zero-based byte offset
---@field max_bytes? integer 1..4194304; default 1048576
---@field token? boolean default false; a whole file of at most 1 MiB, without the other options
---@class Wraith.FSWriteOptions
---@field overwrite? boolean default false
---@field mode? integer permission bits; default 384 (0600)
---@class Wraith.FSStatOptions
---@field follow? boolean default false
---@field missing_ok? boolean default false; report absent paths instead of raising
---@class Wraith.FSListOptions
---@field offset? integer directory enumeration offset
---@field limit? integer 1..1024

---@class Wraith.FSSearchOptions
---@field pattern? string RE2, compared with one line at a time; without it the files are what is found
---@field files? string only files whose path fits this glob; one without a slash is compared with the name
---@field ignore_case? boolean default false
---@field context? integer 0..10 lines around each match; default 0
---@field sort? 'path'|'modified' the order of the files, or the last changed first; default path
---@field offset? integer 0..100000 matches or files to pass over; default 0
---@field limit? integer 1..1000; default 1000
---@field ignored? boolean default false; look into what git ignores too
---@class Wraith.FileMatch
---@field path string from the folder that was searched
---@field line integer counted from one
---@field text string the part around the match when the line is longer than 512 bytes
---@field before string[]
---@field after string[]
---@class Wraith.FileSearch: Wraith.FilePathResult
---@field files? string[] without a pattern
---@field matches? Wraith.FileMatch[] with a pattern
---@field next_offset? integer where the next page starts, when more was found
---@field truncated? 'limit'|'bytes'|'files'|'time' what ended the search before everything was seen
---@field skipped integer files over 4 MiB, and files and folders that could not be read

---@class Wraith.FSAPI
wraith.fs = wraith.fs or {}
-- synchronous operations return results or raise; native filesystem calls can block the vm.
---@param path string
---@param options? Wraith.FSReadOptions
---@return Wraith.FileRead
function wraith.fs.read(path, options) end
---@param path string
---@param data string at most 4 mib
---@param options? Wraith.FSWriteOptions
---@return Wraith.FileWrite
function wraith.fs.write(path, data, options) end
---@overload fun(path: string, options?: {follow?: boolean, missing_ok?: false}): Wraith.FileStat
---@param path string
---@param options? Wraith.FSStatOptions
---@return Wraith.FileStatResult
function wraith.fs.stat(path, options) end
---@param path string
---@param options? Wraith.FSListOptions
---@return Wraith.FileList
function wraith.fs.list(path, options) end
---@param path string
---@param options? {parents?: boolean, mode?: integer}
---@return Wraith.FilePathResult
function wraith.fs.mkdir(path, options) end
---@param path string
---@param options? {recursive?: boolean}
---@return Wraith.FilePathResult
function wraith.fs.remove(path, options) end
---@param source string
---@param destination string
---@param options? {overwrite?: boolean}
---@return Wraith.FilePathResult
function wraith.fs.rename(source, destination, options) end
-- calls work while no other program holds the lock of the file, and returns what it returns. raises when another one
-- keeps it for longer than 100 ms. behind wraith.capabilities.file_locks.
---@generic T
---@param path string
---@param work fun(): T
---@return T
function wraith.fs.lock(path, work) end

-- looks for files below a path, or for lines in them. behind wraith.capabilities.files_search.
---@overload fun(path: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileSearch>>)): string
---@param path string
---@param options Wraith.FSSearchOptions?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileSearch>>)
---@return string resource_id
function wraith.fs.search_async(path, options, callback) end

-- asynchronous operations reserve managed work and report errors in ctx.data.error.
---@overload fun(path: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileRead>>)): string
---@param path string
---@param options Wraith.FSReadOptions?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileRead>>)
---@return string resource_id
function wraith.fs.read_async(path, options, callback) end
---@overload fun(path: string, data: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileWrite>>)): string
---@param path string
---@param data string
---@param options Wraith.FSWriteOptions?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileWrite>>)
---@return string resource_id
function wraith.fs.write_async(path, data, options, callback) end
---@overload fun(path: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileStat>>)): string
---@param path string
---@param options Wraith.FSStatOptions?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileStatResult>>)
---@return string resource_id
function wraith.fs.stat_async(path, options, callback) end
---@overload fun(path: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileList>>)): string
---@param path string
---@param options Wraith.FSListOptions?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FileList>>)
---@return string resource_id
function wraith.fs.list_async(path, options, callback) end
---@overload fun(path: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FilePathResult>>)): string
---@param path string
---@param options {parents?: boolean, mode?: integer}?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FilePathResult>>)
---@return string resource_id
function wraith.fs.mkdir_async(path, options, callback) end
---@overload fun(path: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FilePathResult>>)): string
---@param path string
---@param options {recursive?: boolean}?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FilePathResult>>)
---@return string resource_id
function wraith.fs.remove_async(path, options, callback) end
---@overload fun(source: string, destination: string, callback: fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FilePathResult>>)): string
---@param source string
---@param destination string
---@param options {overwrite?: boolean}?
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.FilePathResult>>)
---@return string resource_id
function wraith.fs.rename_async(source, destination, options, callback) end

---@class Wraith.HTTPOptions
---@field url string absolute http or https url
---@field method? string default GET
---@field body? string exact request bytes, at most 4 mib
---@field headers? table<string, string> host header comes from url
---@field timeout_ms? integer 1..300000; default 30000
---@field max_bytes? integer 1..4194304; default 1048576
---@field redirects? integer 0..10; default 0
---@class Wraith.HTTPResult
---@field status integer non-2xx responses are still responses
---@field url string final url
---@field headers table<string, string[]>
---@field body? string exact bytes
---@field complete boolean
---@field truncated? boolean
---@class Wraith.HTTPAPI
wraith.http = wraith.http or {}
---@param options Wraith.HTTPOptions
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.HTTPResult>>)
---@return string resource_id
function wraith.http.request(options, callback) end

---@class Wraith.TimerTick
---@field tick integer
---@field elapsed_ms integer
---@class Wraith.TimerAPI
wraith.timer = wraith.timer or {}
-- one-shot results use ctx.data.result; repeating tick notifications use ctx.data directly.
---@param delay_ms integer 1..86400000
---@param callback fun(ctx: Wraith.Context<Wraith.TimerTick|Wraith.ResourceCompletion<Wraith.TimerTick>>)
---@param options? {repeat_ms?: integer}
---@return string resource_id
function wraith.timer.start(delay_ms, callback, options) end

---@class Wraith.ProcessOptions
---@field argv? string[] choose argv or shell, never both
---@field shell? string explicit shell command
---@field shell_path? string absolute shell executable; default /bin/sh
---@field cwd? string
---@field env? table<string, string|false> false removes an inherited name
---@field clear_env? boolean
---@field stdin? boolean enables managed writes
---@field mode? 'capture'|'protocol'
---@field timeout_ms? integer 0..86400000; 0 disables the process timeout
---@field max_output_bytes? integer 1024..4194304 retained per stream
---@class Wraith.ProcessResult
---@field pid integer
---@field exit_code integer
---@field stdin_error? string
---@class Wraith.ProcessChunk
---@field stream 'stdout'|'stderr'
---@field offset integer
---@field next_offset integer
---@field earliest_offset integer
---@field data? string present for protocol chunks; exact bytes
---@class Wraith.ProcessOutput: Wraith.ProcessChunk
---@field data string
---@field observed_bytes integer
---@field more boolean retained bytes remain after this page
---@field truncated boolean requested offset was evicted
---@alias Wraith.ProcessEvent Wraith.ProcessChunk|{pid: integer}|{written: integer, error: string}|Wraith.ResourceCompletion<Wraith.ProcessResult>
---@class Wraith.ProcessAPI
wraith.process = wraith.process or {}
-- trusted plugin processes do not use model-command approval. work starts after host acceptance.
---@param options Wraith.ProcessOptions
---@param callback fun(ctx: Wraith.Context<Wraith.ProcessEvent>)
---@return string resource_id
function wraith.process.start(options, callback) end
---@param id string
---@param data string
---@return integer accepted_bytes not a guarantee the child has read them
function wraith.process.write(id, data) end
---@param id string
function wraith.process.close_stdin(id) end
---@param id string
---@param options? {stream?: 'stdout'|'stderr', offset?: integer, max_bytes?: integer}
---@return Wraith.ProcessOutput
function wraith.process.output(id, options) end
