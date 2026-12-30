---@meta

wraith = wraith or {}

---@class Wraith.ModelOptions
---@field num_ctx integer
---@field num_predict integer
---@field temperature number
---@field num_thread? integer
---@class Wraith.HookMessage
---@field role 'system'|'user'|'assistant'
---@field content string empty for protected references
---@field reference? string opaque evidence reference; do not invent, duplicate or change its role
---@class Wraith.RequestData
---@field model string
---@field messages Wraith.HookMessage[]
---@field think? boolean|string
---@field options Wraith.ModelOptions
---@class Wraith.CommandData
---@field command string
---@field directory string
---@field shell string
---@field environment string[] ordered NAME=value entries
---@field timeout string exact go duration, such as 30s or 1.5ms
---@field background boolean
---@class Wraith.HookIdentity
---@field id string
---@field session_id string
---@field directory string
---@field purpose string
---@class Wraith.RequestHookContext: Wraith.HookIdentity
---@field kind 'before_request'
---@field phase 'prepare'
---@field purpose 'chat'|'extract'|'audit'
---@field request Wraith.RequestData
---@class Wraith.CommandHookContext: Wraith.HookIdentity
---@field kind 'before_command'
---@field phase 'preview'|'execute'
---@field command Wraith.CommandData
---@class Wraith.RequestHookResult
---@field request? Wraith.RequestData
---@field decision? 'allow'|'deny'
---@field reason? string
---@class Wraith.CommandHookResult
---@field command? Wraith.CommandData
---@field decision? 'allow'|'deny'
---@field reason? string
---@class Wraith.HookOptions
---@field priority? integer -10000..10000; lower runs first
---@field purposes? ('chat'|'extract'|'audit')[] defaults to chat
---@alias Wraith.RequestHook fun(ctx: Wraith.RequestHookContext): Wraith.RequestHookResult?
---@alias Wraith.CommandHook fun(ctx: Wraith.CommandHookContext): Wraith.CommandHookResult?
---@class Wraith.HooksAPI
wraith.hooks = wraith.hooks or {}
-- pure hooks allow json and events.matches; other host APIs remain unavailable, including captured references.
---@overload fun(kind: 'before_request', callback: Wraith.RequestHook, options?: Wraith.HookOptions): string
---@param kind 'before_command'
---@param callback Wraith.CommandHook
---@param options? Wraith.HookOptions
---@return string hook_id
function wraith.hooks.add(kind, callback, options) end
---@param id string
function wraith.hooks.remove(id) end

---@class Wraith.CommandDetails what a command would run with
---@field kind 'command'
---@field text string
---@field directory string
---@field shell string
---@field timeout string
---@field background? boolean true for a command that runs beside the turn
---@class Wraith.ChangeDetails what a prepared change does to its file. behind wraith.capabilities.tool_change
---@field kind 'diff'
---@field path string where the file really is
---@field text string the unified diff, at most 64 KiB of it
---@field cut? boolean text is not the whole diff
---@field added? integer lines
---@field removed? integer lines
---@class Wraith.GateData private values are references
---@field id string of the call
---@field tool string
---@field ["package"]? string that registered the tool; init.lua for one of the configuration
---@field description? string of a tool of a package
---@field arguments table
---@field approval 'required'|'read_only'|'none' how the tool was registered
---@field hides boolean allow may hide what comes of this call
---@field session string the conversation that made the call; ctx.session may be another one
---@field turn string the same for every call until the user sends another prompt
---@field directory string
---@field details? Wraith.CommandDetails|Wraith.PreparedDetails|Wraith.ChangeDetails
---@field changed? string who changed the call since the assistant made it: the name of a gate, or the user
---@field edited? boolean the call is exactly what the user saved with replace and asked
---@field unfit? { reason: string, arguments?: table } what the user saved last, which cannot run
---@class Wraith.GateDecision
---@field decision 'allow'|'deny'|'stop'|'replace'
---@field text? string what the assistant is told of a refusal
---@field shown? string what the row says instead of text
---@field arguments? table with replace
---@field change? true with replace and asked, in place of arguments: the text the user saved for the change of this call. behind wraith.capabilities.tool_change
---@field asked? boolean the user decided on this call
---@field hidden? boolean with allow: the assistant is not shown what the command or job returns
---@field rest? boolean with allow: the turn waits for the user after this call. behind wraith.capabilities.tool_rest
---@field prompt? string with stop and asked: what the user said instead, sent as their next prompt
---@class Wraith.GatesAPI
wraith.gates = wraith.gates or {}
---@param name string unique among all packages
---@param callback fun(ctx: Wraith.Context<Wraith.GateData>) answers with wraith.invocation.finish(ctx.invocation.id, Wraith.GateDecision)
---@param options? { priority?: integer, attended?: boolean, shares?: boolean } priority is -10000..10000, lower is asked first; attended says that the gate puts calls to the user, shares that the output of commands the user runs by hand is for the assistant, both behind wraith.capabilities.gate_attended
function wraith.gates.add(name, callback, options) end
---@param name string
function wraith.gates.remove(name) end

---@class Wraith.RequestData
---@field session string the conversation that makes the request; ctx.session may be another one
---@field parent string the conversation an agent works for, or empty
---@field on_screen boolean
---@field direct boolean the user writes to a working agent
---@field continues boolean the turn goes on without a new prompt
---@class Wraith.RequestNotice
---@field text string what the assistant reads
---@field shown? string what the user sees instead
---@field key? string told once in a conversation; one line of at most 128 bytes
---@field after? boolean behind the new prompts instead of before them
---@class Wraith.RequestsAPI
wraith.requests = wraith.requests or {}
-- asks what the package adds before every request of a turn. behind wraith.capabilities.requests_before.
---@param name string unique among all packages
---@param callback fun(ctx: Wraith.Context<Wraith.RequestData>) finishes within 2 seconds with { notices = Wraith.RequestNotice[] }, at most 8, or nothing
---@param options? { priority?: integer } -10000..10000; lower comes first
function wraith.requests.before(name, callback, options) end
---@param name string
function wraith.requests.remove(name) end

---@class Wraith.InstructionsAPI
wraith.instructions = wraith.instructions or {}
-- adds a text to what the assistant is told in every conversation, or replaces the package's own of that id. behind wraith.capabilities.instructions.
---@param id string unique within the package
---@param text string up to 16 KiB
---@param options? { order?: integer } 0..1000, 100 by default; lower comes first
function wraith.instructions.add(id, text, options) end
---@param id string
function wraith.instructions.remove(id) end

---@class Wraith.HiddenText
---@field name string up to 64 of A-Z, 0-9 and _, no digit first
---@field text string up to 16 KiB
---@class Wraith.StandinsAPI
wraith.standins = wraith.standins or {}
-- sends wraith::NAME in place of each text to every provider until wraith exits. behind wraith.capabilities.standins.
---@param texts Wraith.HiddenText[]
function wraith.standins.hide(texts) end
---@class Wraith.ValuesData
---@field session string the conversation that asks; ctx.session may be another one
---@field parent string the conversation an agent belongs to, or empty
---@field directory string
---@class Wraith.Values
---@field values? Wraith.HiddenText[] one line each, every name once
---@field instructions? string what the assistant is told of them, up to 32 KiB
-- says which private values a conversation has. asked before every request and call; one package at a time.
---@param callback fun(ctx: Wraith.Context<Wraith.ValuesData>) answers with wraith.invocation.finish(ctx.invocation.id, Wraith.Values) within 10 seconds
function wraith.standins.provide(callback) end
-- asks again before anything else is sent or started.
function wraith.standins.refresh() end
-- writes the values into a text for the user's own editor, shell or eyes. in a call these are the values it runs with.
---@param options {text: string, language?: string} the label of a code block; values are quoted for a shell
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{text: string, bare?: string}>>) bare is a name in shell source without wraith::, behind wraith.capabilities.standins_bare; refused when a reference has no value
---@return string query_id
function wraith.standins.fill(options, callback) end

---@class Wraith.Schema
---@field type? string|string[]
---@field properties? table<string, Wraith.Schema|boolean>
---@field patternProperties? table<string, Wraith.Schema|boolean>
---@field dependentSchemas? table<string, Wraith.Schema|boolean>
---@field required? string[]
---@field dependentRequired? table<string, string[]>
---@field additionalProperties? Wraith.Schema|boolean
---@field unevaluatedProperties? Wraith.Schema|boolean
---@field propertyNames? Wraith.Schema|boolean
---@field items? Wraith.Schema|boolean
---@field unevaluatedItems? Wraith.Schema|boolean
---@field contains? Wraith.Schema|boolean
---@field prefixItems? (Wraith.Schema|boolean)[]
---@field allOf? (Wraith.Schema|boolean)[]
---@field anyOf? (Wraith.Schema|boolean)[]
---@field oneOf? (Wraith.Schema|boolean)[]
---@field not? Wraith.Schema|boolean
---@field if? Wraith.Schema|boolean
---@field then? Wraith.Schema|boolean
---@field else? Wraith.Schema|boolean
---@field enum? Wraith.JSON[]
---@field const? Wraith.JSON
---@field minimum? number
---@field maximum? number
---@field exclusiveMinimum? number
---@field exclusiveMaximum? number
---@field multipleOf? number
---@field minProperties? integer
---@field maxProperties? integer
---@field minItems? integer
---@field maxItems? integer
---@field minContains? integer
---@field maxContains? integer
---@field uniqueItems? boolean
---@field minLength? integer
---@field maxLength? integer
---@field pattern? string bounded go regex
---@field title? string
---@field description? string
---@field default? Wraith.JSON
---@field examples? Wraith.JSON[]
---@field deprecated? boolean
---@field readOnly? boolean
---@field writeOnly? boolean
---@field ['$schema']? string only draft 2020-12
---@field ['$comment']? string

---@class Wraith.ProviderModel
---@field name string
---@field size? integer
---@field label? string shown beside the name in the model picker
---@field context_window? integer
---@field thinking? {values?: (boolean|string)[], default?: boolean|string}
---@class Wraith.ProviderInfo
---@field context_window? integer
---@field capabilities? string[]
---@field thinking? {values?: (boolean|string)[], default?: boolean|string}
---@class Wraith.ProviderMessage
---@field role string
---@field content string
---@field thinking? string
---@field edited? boolean
---@field interrupted? boolean
---@field call? {id: string, name: string, arguments?: table<string, Wraith.JSON>} with calls = true: the call an assistant message made, or the one a tool message answers
---@class Wraith.ProviderRequest
---@field model string
---@field messages Wraith.ProviderMessage[] final private, policy-composed messages
---@field think? boolean|string
---@field options Wraith.ModelOptions
---@field stream boolean
---@field keep_alive string
---@field format? Wraith.JSON
---@field tools? {type: 'function', ['function']: {name: string, description: string, parameters: Wraith.Schema}}[]
---@class Wraith.ProviderDraft
---@field name? string|userdata appended name fragment; json.null means omitted
---@field arguments? string|userdata appended JSON text fragment; json.null means omitted
---@class Wraith.ProviderDelta
---@field content? string
---@field thinking? string
---@field draft? Wraith.ProviderDraft|userdata one native call preview; json.null means omitted
---@class Wraith.ProviderResult: Wraith.ProviderDelta
---@field calls? {name: string, arguments: table<string, Wraith.JSON>}[] at most one native call
---@field reason? 'stop'|'length'
---@field prompt_tokens? integer
---@field output_tokens? integer
---@field duration_ns? integer
---@class Wraith.ProviderRegistration
---@field description? string
---@field replace? boolean
---@field calls? boolean read earlier calls as calls, each followed by a tool message
---@field models fun(ctx: Wraith.Context<table>) finish with ProviderModel[]; no stream
---@field show fun(ctx: Wraith.Context<{model: string}>) finish with ProviderInfo; no stream
---@field chat fun(ctx: Wraith.Context<Wraith.ProviderRequest>) emit ProviderDelta, finish ProviderResult
---@class Wraith.ProvidersAPI
wraith.providers = wraith.providers or {}
---@param name string matches an explicitly selected kind=plugin provider profile
---@param options Wraith.ProviderRegistration
function wraith.providers.register(name, options) end
---@param name string removes the caller's layer; restores any covered definition
function wraith.providers.unregister(name) end

---@class Wraith.ToolInput
---@field arguments table<string, Wraith.JSON> resolved local values after approval
---@field job_id? string native background job id; absent for a tool answered in place
---@field directory string
---@field session? string for a tool answered in place: the conversation that made the call
---@field budget? integer for a tool answered in place: the bytes the conversation has room for in the reply
---@field state? Wraith.JSON what prepare left for this call
---@field hidden? boolean for a tool that hides: a gate keeps the output from the assistant
---@field rest? boolean for a tool answered in place: a gate lets the turn wait for the user after this call
---@field changed? string for a tool answered in place: who changed the call after the assistant made it, or empty
---@class Wraith.PrepareInput
---@field id string of the call
---@field arguments table resolved local values
---@field session string the conversation that made the call
---@field directory string
---@field changed string who changed the call after the assistant made it, or empty
---@field budget? integer for a tool answered in place: the bytes the conversation has room for in the reply. behind wraith.capabilities.tool_change
---@class Wraith.PreparedDetails
---@field kind 'text'|'diff'|'read'
---@field text string
---@field path? string
---@class Wraith.PreparedCommand a command the tool would run. behind wraith.capabilities.tool_commands
---@field kind 'command'
---@field text string
---@field timeout_ms? integer 1..86400000, the user's own setting by default
---@field background? boolean the assistant does not wait for it
---@class Wraith.PreparedChange a file the workspace writes once every gate allowed it and run has finished. behind wraith.capabilities.tool_change
---@field path string absolute, or relative to the directory of the call
---@field content string the whole new text, at most 1 MiB
---@field expect? string the state of the file the text was made from
---@class Wraith.PreparedCall
---@field details? Wraith.PreparedDetails|Wraith.PreparedCommand shown to the gates and in the full request
---@field change? Wraith.PreparedChange in place of details, for a tool answered in place
---@field state? Wraith.JSON given back to run as ctx.data.state
---@class Wraith.ToolPreview
---@field subject? string JSON pointer to the preview label
---@field text? string JSON pointer to proposed content
---@field before? string JSON pointer to the replaced fragment; requires text
---@class Wraith.ToolRegistration
---@field description? string
---@field replace? boolean
---@field approval? 'required'|'read_only'|'none' required and read_only ask before each call; none starts it without a dialog and is the default of an inline tool
---@field background? boolean a delegated task: outlives its turn for up to 24 hours and reports with its completion notice
---@field inline? boolean answered in place: asks for approval only when it says so and is no job itself; the final result, text or { text, summary, detail, facts, change, read, job, rest }, is the reply the model reads
---@field preview? Wraith.ToolPreview display-only selectors, at most 4 KiB combined
---@field free_text? boolean the arguments carry text that is not the model's own, such as a file's: a reference to a variable nobody set stays as written
---@field references? boolean an inline tool gets references to private values as they are written, not the values
---@field long? boolean an inline tool may take up to 24 hours to answer
---@field hides? boolean an inline tool answers without its output when a gate hides it. behind wraith.capabilities.tool_hides
---@field scope? 'own'|'any' own keeps the tool to the user's own conversation: one it started is not offered it. any by default. behind wraith.capabilities.tool_scope
---@field parameters Wraith.Schema object root required; references are unsupported
---@field prepare? fun(ctx: Wraith.Context<Wraith.PrepareInput>) looks at what a call would do before its gates are asked; finishes with Wraith.PreparedCall within 30 seconds and changes nothing
---@field run fun(ctx: Wraith.Context<Wraith.ToolInput>) emit and finish arbitrary bounded json
---@class Wraith.ToolsAPI
wraith.tools = wraith.tools or {}
---@param name string
---@param options Wraith.ToolRegistration
function wraith.tools.register(name, options) end
---@param name string
function wraith.tools.unregister(name) end
-- leaves the answer a call gets if its turn goes on before the job it started has ended. behind wraith.capabilities.tools_meanwhile.
---@param id string ctx.invocation.id
---@param answer {text: string, summary?: string, detail?: string, facts?: string[], after_ms?: integer}
function wraith.tools.meanwhile(id, answer) end

---@class Wraith.ConversationRun
---@field prompt string first user message, or the next one when resuming
---@field label? string one line of at most 40 characters, shown wherever the conversation needs the user
---@field notice? string row written before the prompt in wraith's own voice
---@field fork? boolean start from a copy of the calling conversation instead of an empty one
---@field resume? string a conversation the caller started earlier, by its name (the label it was started with, made unique), its session id, the id of the job it works under, or six or more leading characters of either id; excludes label, notice and fork
---@field interrupt? boolean with resume: end what a working conversation is doing and put the prompt in its place
---@class Wraith.ConversationTell
---@field session string the id of an open conversation
---@field text string what the assistant reads, at most 64 KiB
---@field shown? string what the user sees instead, at most 4 KiB
---@field detail? string what the user sees when they open the row, at most 64 KiB. behind wraith.capabilities.row_details
---@field facts? string[] up to 16 short lines under the detail
---@field wake? boolean the assistant answers it, unless the user stopped the turn
---@field key? string names the message, so that it is told once; one line of at most 128 bytes
---@field job? string instead of key: an ended job of the package, which this settles
---@class Wraith.ConversationCreate
---@field label string its name, one line of at most 40 characters
---@field text string the first prompt, at most 256 KiB
---@field notice? {text: string, shown?: string} a row before the prompt in wraith's own voice, and what the user sees of it
---@field copy? boolean start with everything the parent said, up to the call this is made in
---@field parent? string the open conversation of the user, which is the default
---@class Wraith.ConversationSend
---@field session string
---@field text string at most 256 KiB
---@field interrupt? boolean cut off what it is doing
---@class Wraith.ConversationsAPI
wraith.conversations = wraith.conversations or {}
-- only in the run callback of a tool registered with background = true; the conversation's report finishes the invocation.
---@param id string ctx.invocation.id
---@param options Wraith.ConversationRun
function wraith.conversations.run(id, options) end
-- stops a working agent of the user's own conversation; one at rest has nothing to stop.
-- with a table it answers a callback instead, behind wraith.capabilities.conversations_create.
---@overload fun(options: {session: string}, callback: fun(ctx: Wraith.Context<Wraith.QueryResult<{status: 'stopping'|'resting'}>>)): string
---@param name string the agent's name, its conversation id, the id of the job it works under, or the start of an id
function wraith.conversations.stop(name) end
-- starts a conversation beside the user's own. behind wraith.capabilities.conversations_create.
---@param options Wraith.ConversationCreate
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{id: string, run: string}>>)
---@return string query_id
function wraith.conversations.create(options, callback) end
-- gives a conversation beside the user's own another prompt. behind wraith.capabilities.conversations_create.
---@param options Wraith.ConversationSend
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{status: 'started'|'queued'|'interrupted'|'withdrawn'|'deciding', run: string}>>)
---@return string query_id
function wraith.conversations.send(options, callback) end
-- gives an open conversation a message once and answers when it is saved. behind wraith.capabilities.conversations_tell.
---@param options Wraith.ConversationTell
---@param callback fun(ctx: Wraith.Context<Wraith.QueryResult<{status: 'told'|'known'}>>)
---@return string query_id
function wraith.conversations.tell(options, callback) end

---@class Wraith.InvocationAPI
wraith.invocation = wraith.invocation or {}
-- replies belong to the current callback lineage; never block lua waiting for a managed reply.
---@param id string ctx.invocation.id
---@param value Wraith.JSON
function wraith.invocation.emit(id, value) end
-- finishing cancels managed children; later effects from the finished invocation are discarded.
---@param id string
---@param value Wraith.JSON
function wraith.invocation.finish(id, value) end
---@param id string
---@param message string 1..4096 bytes
function wraith.invocation.fail(id, message) end
---@param id string
---@return boolean
function wraith.invocation.cancelled(id) end

---@alias Wraith.InvocationCleanupReason 'completed'|'canceled'|'expired'|'failed'|'released'
---@class Wraith.DeferredInvocationOptions
---@field cleanup? fun(reason: Wraith.InvocationCleanupReason) pending reservation only; consumed before resume runs

-- holds the current request without extending its deadline; eight captures per invocation.
---@param id string current ctx.invocation.id
---@param callback fun(ctx: Wraith.Context) original native data and fresh workspace snapshot
---@param options? Wraith.DeferredInvocationOptions plain table with only optional cleanup
---@return string handle opaque owner/runtime handle; do not persist
function wraith.invocation.defer(id, callback, options) end

-- queues the same owner's held continuation once; changes require host acceptance.
---@param handle string
---@return boolean queued
function wraith.invocation.resume(handle) end

-- stages cancellation of the same owner's held or queued continuation.
---@param handle string
---@return boolean canceled
function wraith.invocation.cancel_deferred(handle) end
