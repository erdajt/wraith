---@meta

wraith = wraith or {}

---@class Wraith.QueryError
---@field code 'cancelled'|'deadline'|'not_found'|'withheld'|'wrong_directory'|'stale_revision'|'limit'|'io'|'held'|'provider'|'failed'|'too_large'|'refused'|'busy'
---@field message string
---@class Wraith.QueryResult<T>
---@field id string query handle
---@field kind string
---@field ok boolean
---@field result? T present on success
---@field error? Wraith.QueryError present on failure
---@class Wraith.CatalogPage<T>
---@field items T[]
---@field errors {id: string, message: string}[]
---@field next string opaque single-use cursor; empty when complete
---@field complete boolean an empty filtered page may still be incomplete
---@field examined integer
---@class Wraith.CatalogResult<T>
---@field page Wraith.CatalogPage<T>
---@field active T[] captured live records on the first page only

---@class Wraith.ConversationRunRecord
---@field by string the package that asked for the work
---@field id string
---@field reason? 'replied'|'ended'|'failed'|'stopped' missing while it works and when it was cut off
---@field error? string why it did not reply
---@class Wraith.SessionMetadata
---@field children? {id: string, name: string}[] the conversations it started
---@field run? Wraith.ConversationRunRecord the last work a package gave it
---@field id string
---@field title string
---@field directory string
---@field model string
---@field provider string
---@field created string timestamp
---@field updated string timestamp
---@field message_count integer
---@field draft_bytes integer
---@field revision string transcript revision
---@field parent string session that started this one; empty for the user's own
---@field label string short name given by whoever started it
---@class Wraith.StoredMessageInfo
---@field index integer zero-based
---@field id string
---@field role string
---@field preview string at most 1 kib
---@field content_bytes integer
---@field thinking_bytes integer
---@field edited boolean
---@field interrupted boolean
---@class Wraith.MessagesPage
---@field items Wraith.StoredMessageInfo[]
---@field revision string
---@field next integer
---@field complete boolean
---@class Wraith.MessageText
---@field revision string
---@field text string
---@field next integer utf-8 byte offset
---@field complete boolean
---@class Wraith.MessageQuery
---@field id? string current session when omitted
---@field revision string required expected transcript revision
---@field index integer zero-based message index
---@field field? 'content'|'thinking'
---@field from? integer utf-8 byte boundary
---@field limit? integer default 16384, maximum 65536

---@class Wraith.SessionsAPI
wraith.sessions = wraith.sessions or {}
---@param options {session?: string, directory?: string, cursor?: string, limit?: integer}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.CatalogResult<Wraith.SessionMetadata>>>)
---@return string query_id
function wraith.sessions.list(options, callback) end
---@param options {id?: string, directory?: string}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.SessionMetadata>>)
---@return string query_id
function wraith.sessions.get(options, callback) end
---@param options {id?: string, revision?: string, from?: integer, limit?: integer}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.MessagesPage>>)
---@return string query_id
function wraith.sessions.messages(options, callback) end
---@param options Wraith.MessageQuery
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.MessageText>>)
---@return string query_id
function wraith.sessions.message(options, callback) end
---@class Wraith.UserWords private values are references
---@field words string[] the first thing the user wrote and the last ones, each cut to what fits
---@field skipped integer how many are left out after the first
-- what the user asked for where a gate decides on a call. behind wraith.capabilities.sessions_words.
---@param options {}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.UserWords>>)
---@return string query_id
function wraith.sessions.words(options, callback) end

---@class Wraith.JobMetadata
---@field id string
---@field session string
---@field directory string
---@field command string
---@field title string what the assistant called the step, or empty
---@field tool string the model tool whose call this job is, or empty
---@field label string one short line naming the job: the title, the tool and its subject, or the start of the command
---@field waiting? boolean on a running job from jobs.list: a turn is waiting for it to finish
---@field shell string
---@field source string
---@field owner string the package that started the job, or empty
---@field data? any what that package wrote down about it; never given to a call of the assistant
---@field started string timestamp
---@field finished string timestamp
---@field status string
---@field exit_code integer
---@field error string
---@field stopped string who stopped the job: user, model, extension, decline or quit; empty when nobody did
---@field background boolean
---@field agent boolean
---@field share_output boolean
---@field output_hidden boolean
---@field observed_bytes integer
---@field captured_bytes integer
---@field truncated boolean
---@field revision string
---@field output_file? string from jobs.get, the file with the whole output of a job that shares it; behind wraith.capabilities.jobs_file
---@class Wraith.OutputStats
---@field observed_bytes integer
---@field prefix_bytes integer
---@field tail_bytes integer
---@field retained_lines integer
---@field matched_lines integer
---@field last_line? integer number of the last line read
---@field elapsed_ms integer
---@field gap_from_byte? integer
---@field gap_to_byte? integer
---@class Wraith.OutputPage
---@field stats Wraith.OutputStats
---@field lines {line: integer, text: string}[] native output line numbers
---@field next? integer
---@field capture_truncated boolean
---@class Wraith.JobOutput
---@field revision string
---@field page Wraith.OutputPage
---@field record Wraith.JobMetadata
---@class Wraith.JobStart
---@field command string below 128 KiB; wraith::NAME is filled in and quoted for the shell
---@field shell? string defaults to the configured shell
---@field directory? string defaults to the directory commands run in, and is relative to it
---@field environment? table<string, string> added to the usual environment
---@field title? string one short line naming the job
---@field timeout_ms? integer at most 24 hours; defaults to 10 minutes
---@field share_output? boolean the assistant may read the output; false by default
---@field own? boolean a command the user runs by hand; behind wraith.capabilities.jobs_own
---@field data? any at most 2 KiB of json, given back with the job
---@field writes? string[] up to 16 files the command writes, kept for wraith.files.restore; behind wraith.capabilities.jobs_writes
---@class Wraith.JobStop
---@field stopped boolean the job was running and was asked to stop
---@field record Wraith.JobMetadata the job as it ended, or still running when it took more than eight seconds
---@class Wraith.JobQuery
---@field id string native 24-character lowercase hexadecimal job id; with session, its first six characters or more, or the session id of a conversation that one started
---@field session? string the conversation the job must belong to
---@class Wraith.OutputQuery
---@field id string native 24-character lowercase hexadecimal job id; with session, its first six characters or more, or the session id of a conversation that one started
---@field session? string the conversation the job must belong to
---@field revision? string rejects changed status or output extent
---@field from? integer minimum native line number; 0 starts at the beginning
---@field pattern? string literal by default
---@field regex? boolean bounded go regex
---@field ignore_case? boolean
---@field before? integer 0..10
---@field after? integer 0..10
---@field limit? integer default 80, maximum 200
---@field shared? boolean read what the assistant of the session may read; behind wraith.capabilities.jobs_shared

---@class Wraith.JobsAPI
wraith.jobs = wraith.jobs or {}
---@param options {session?: string, directory?: string, all?: boolean, cursor?: string, limit?: integer} choose a session, a directory or, behind wraith.capabilities.jobs_all, all
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.CatalogResult<Wraith.JobMetadata>>>)
---@return string query_id
function wraith.jobs.list(options, callback) end
---@param options {id: string, session?: string, all?: boolean} all, behind wraith.capabilities.jobs_all, finds a job of any conversation and directory
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.JobMetadata>>)
---@return string query_id
function wraith.jobs.get(options, callback) end
-- starts a command as a job of the conversation and answers with its id. behind wraith.capabilities.jobs_start.
---@param options Wraith.JobStart
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{id: string, share_output: boolean}>>)
---@return string query_id
function wraith.jobs.start(options, callback) end
-- settles an ended job of the package that nobody is to be told about. behind wraith.capabilities.jobs_start.
---@param options {id: string}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{id: string}>>)
---@return string query_id
function wraith.jobs.forget(options, callback) end
-- gives the assistant of the conversation on screen the output of an ended job, because the user asked for it. refused
-- inside a call. behind wraith.capabilities.jobs_share.
---@param options {id: string}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{id: string, status: 'sharing'|'known'}>>)
---@return string query_id
function wraith.jobs.share(options, callback) end
-- stops a running job and answers once it has ended. behind wraith.capabilities.job_stop.
---@param options Wraith.JobQuery
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.JobStop>>)
---@return string query_id
function wraith.jobs.stop(options, callback) end
-- trusted local reads can inspect hidden output but never change model sharing flags.
---@param options Wraith.OutputQuery
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.JobOutput>>)
---@return string query_id
function wraith.jobs.output(options, callback) end

---@class Wraith.VariableInfo
---@field name string
---@field description string private values in descriptions are redacted
---@class Wraith.VariableInventory
---@field items Wraith.VariableInfo[] values are never included
---@field directory string
---@field session string
---@field scope string
---@class Wraith.EnvironmentAPI
wraith.environment = wraith.environment or {}
---@param options table empty options table
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.VariableInventory>>)
---@return string query_id
function wraith.environment.list(options, callback) end

---@class Wraith.TerminalInfo
---@field id string the terminal buffer's id
---@field buffer string the same id
---@field name string
---@field owner string
---@field index integer
---@field generation integer how often the shell was restarted
---@field visible boolean a window shows the buffer
---@field focused boolean the keys go to it
---@field started integer when its program started, in milliseconds; the same after a reload that kept the shell
---@field running boolean
---@field exited boolean the program ended by itself
---@field width integer
---@field height integer
---@field error string
---@class Wraith.TerminalOptions
---@field name? string
---@field command? string[] the configured shell when omitted
---@field directory? string
---@field scrollback? integer lines kept above the screen, at most 100000
---@class Wraith.TerminalText
---@field buffer string
---@field lines? string[] what the shell has printed, the newest lines when it is long
---@field text? string in place of the lines with shared = true: the newest of what the assistant may read that a notice holds
---@field truncated boolean
---@field generation integer
---@class Wraith.TerminalsAPI
wraith.terminals = wraith.terminals or {}
---@param options table empty options table
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{items: Wraith.TerminalInfo[]}>>)
---@return string query_id
function wraith.terminals.list(options, callback) end
-- a buffer that shows a shell; a window on it gives the shell its size and the keys. behind wraith.capabilities.terminals.
---@param options? Wraith.TerminalOptions
---@return string buffer_id
function wraith.terminals.open(options) end
---@param options {buffer: string, shared?: boolean}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.TerminalText>>)
---@return string query_id
function wraith.terminals.text(options, callback) end
-- ends the buffer's program and starts it again.
---@param buffer_id string
function wraith.terminals.restart(buffer_id) end
-- types text into the program; refused while a text is being placed.
---@param buffer_id string
---@param text string
function wraith.terminals.send(buffer_id, text) end
---@class Wraith.Pasted
---@field status 'inserted'|'occupied'|'cancelled'|'failed'|'manual'|'sent'
---@field reason? string why it failed
-- puts a text on the empty line of a shell without running it. a shell that cannot tell whether its line is empty
-- answers manual, or gets the text all the same with direct. behind wraith.capabilities.terminals_paste.
---@param options {buffer: string, text: string, direct?: boolean}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.Pasted>>)
---@return string query_id
function wraith.terminals.paste(options, callback) end

---@class Wraith.CodeBlock
---@field id string names the block to blocks.get until the answer changes
---@field number? integer the number the conversation draws beside it, which only a command for a shell has
---@field language string
---@field first string its first line, at most 200 columns
---@field lines integer
---@field message integer zero-based index of the answer it stands in
---@field answer integer the turn that answer belongs to, as the conversation counts them
---@field selected boolean the answer is the one selected in the conversation
---@class Wraith.BlocksAPI
wraith.blocks = wraith.blocks or {}
-- the newest 500 code blocks of the assistant's answers, oldest first. behind wraith.capabilities.blocks.
---@param options table empty options table
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{items: Wraith.CodeBlock[]}>>)
---@return string query_id
function wraith.blocks.list(options, callback) end
-- the text of a block. behind wraith.capabilities.blocks_get.
---@param options {id: string}
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{id: string, language: string, text: string}>>)
---@return string query_id
function wraith.blocks.get(options, callback) end

---@class Wraith.AskMessage
---@field role 'system'|'user'|'assistant' only the first can be from the system, and the last is from the user
---@field content string
---@class Wraith.Ask
---@field messages Wraith.AskMessage[] 1 to 64, at most 256 KiB together
---@field max_tokens integer 1 to 4096, for the answer; chatgpt and claude-cli do not keep to it
---@field format? 'json' asks for json, which not every provider can promise
---@field timeout_ms? integer 30000 when left out, at most 120000
---@class Wraith.Asked
---@field text string what the model answered, with private values as references; can be empty
---@field cut boolean the answer ended at max_tokens
---@class Wraith.ModelAPI
wraith.model = wraith.model or {}
-- asks the model beside the conversation, with no tools and nothing saved. behind wraith.capabilities.model_ask.
---@param options Wraith.Ask
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.Asked>>)
---@return string query_id
function wraith.model.ask(options, callback) end

---@class Wraith.EditText
---@field text string at most 512 KiB of utf-8
---@field language? string chooses the extension of the file, like the label of a code block
---@class Wraith.EditorAPI
wraith.editor = wraith.editor or {}
-- opens a text in the user's editor, once it may take the terminal. refused inside a call: give an item of its dialog
-- an edit. behind wraith.capabilities.editor_open.
---@param options Wraith.EditText|{buffer: string} a buffer, behind wraith.capabilities.editor_buffer, is only shown: its result is empty
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{text: string, saved: boolean, changed: boolean}>>)
---@return string query_id
function wraith.editor.open(options, callback) end

---@class Wraith.RestoredFiles
---@field back string[] files that hold what they held before the turn, named as the conversation shows them
---@field left string[] files left alone, because they changed again since
---@class Wraith.FilesAPI
wraith.files = wraith.files or {}
-- puts back what the last recorded turn of the conversation on screen changed. refused inside a tool, hook or gate.
-- behind wraith.capabilities.files_restore.
---@param options {} there is nothing to choose
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<Wraith.RestoredFiles>>) error codes: busy, refused, unfinished, cancelled
---@return string query_id
function wraith.files.restore(options, callback) end

---@class Wraith.StatusAPI
wraith.status = wraith.status or {}
-- publishes a value as ctx.status.values[package][key]. behind wraith.capabilities.status_values.
---@param key string
---@param value Wraith.StatusValue at most 1 KiB
function wraith.status.set(key, value) end
---@param key string
function wraith.status.clear(key) end

---@class Wraith.WorkspaceAPI
wraith.workspace = wraith.workspace or {}
-- closes owned pending work and its unconsumed cursor; cancel the latest page's query id.
---@param query_id string
function wraith.workspace.cancel(query_id) end
