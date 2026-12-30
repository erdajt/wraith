---@meta

---@class Wraith.MessageSummary
---@field role string
---@field content string

---@class Wraith.SessionSnapshot
---@field id string
---@field model string
---@field provider string
---@field directory string
---@field messages Wraith.MessageSummary[] bounded recent excerpt, not the complete transcript
---@field message_count integer

---@class Wraith.InputSnapshot
---@field mode Wraith.InputMode|string
---@field available boolean
---@field cursor? integer zero-based rune offset in a text buffer
---@field selection_start? integer
---@field selection_end? integer
---@field row? integer native conversation row
---@field column? integer
---@field anchor_row? integer
---@field anchor_column? integer
---@field count? string
---@field operator_count? string
---@field pending? string
---@field pending_g? boolean
---@field pending_z? boolean
---@field search? string

---@class Wraith.NativeWindow
---@field id integer native ids differ from opaque owned window ids
---@field focused boolean
---@field cursor integer
---@field column integer
---@field search string
---@field offset integer
---@field visible boolean
---@field width? integer
---@field height? integer

---@class Wraith.ResourceEvent
---@field id string
---@field revision integer
---@field sequence integer monotonic event sequence; not a byte offset
---@field kind string
---@field final boolean cancellation may be final before the worker is reaped

---@class Wraith.InvocationContext
---@field id string
---@field kind? 'provider'|'tool'|'gate' only present at initial invocation dispatch
---@field name? string
---@field method? 'models'|'show'|'chat'|'run'|'prepare'|'decide'

---@class Wraith.SurfaceIndex
---@field buffers Wraith.BufferInfo[]
---@field windows Wraith.Window[]
---@field regions Wraith.RegionInfo[]

---@class Wraith.CommandContext
---@field name string resolved canonical name
---@field typed_name string submitted command name
---@field bang boolean false for literal names ending in !
---@field origin 'colon'|'slash'|'action'|'replay'
---@field source_origin 'colon'|'slash'|'action'

---@class Wraith.AgentStatus
---@field id string the agent's conversation id
---@field name string the name it was started with
---@field state 'working'|'asks you'|'at rest'
---@field on_screen boolean
---@field job? string the id of the job it works under, when it works for a tool call
---@field phase? string what its model call is doing
---@field busy? boolean
---@field messages? integer

---@class Wraith.LatestUser
---@field id string content address accepted by message.jump
---@field text string at most 1024 UTF-8 bytes, without private variable expansion
---@field truncated boolean

---@class Wraith.Status
---@field mode string the editing mode as the top row names it, such as NORMAL, INSERT or TERMINAL
---@field focus string
---@field provider string the profile's name
---@field provider_kind string ollama, openai, anthropic, chatgpt, claude-cli or plugin
---@field model string
---@field thinking string
---@field connected boolean
---@field tokens integer what the conversation on screen takes of its context, estimated
---@field context integer the context limit
---@field busy boolean
---@field working boolean shown assistant has active work, excluding permission waits and detached jobs alone
---@field latest_user? Wraith.LatestUser latest actual sent user message in shown history
---@field activity string shown activity, at most 256 redacted UTF-8 bytes; empty is authoritative
---@field phase string
---@field queued integer
---@field title string
---@field width integer the terminal's columns
---@field tips boolean whether the user wants key tips drawn
---@field agents Wraith.AgentStatus[] the agents of the user's conversation, at most the 64 started last
---@field palette table<string, string> the theme's colours as hex: bg, fg, muted, accent, second, border, warn, variable
---@field background 'theme'|'inherit' whether the theme's background is drawn or the terminal's is kept
---@field agents_working integer
---@field commands_running integer the commands that still run, in the background or with a turn waiting
---@field commands_waited integer those of them a turn of the assistant waits for
---@field agents_asking integer
---@field agent string the name of the agent on screen, or empty in the user's own conversation
---@field label string the name of the conversation on screen, or empty in the user's own
---@field conversation string the id of the user's own conversation
---@field session string the id of the conversation on screen
---@field values table<string, table<string, Wraith.StatusValue>> what packages published with wraith.status.set, by package and key
---@class Wraith.StatusValue
---@field text string one line
---@field data? any
---@field header? 'second'|'warn' drawn at the right end of the native header too, in this colour of the theme. behind wraith.capabilities.status_header

---@class Wraith.Context<T>
---@field argument string
---@field argument_truncated boolean
---@field command? Wraith.CommandContext present only when dispatching a command
---@field event string
---@field match? string explicit event subject; nil when omitted, distinct from an empty string
---@field prompt string bounded compatibility draft snapshot
---@field prompt_truncated boolean
---@field input Wraith.InputSnapshot
---@field session Wraith.SessionSnapshot
---@field windows Wraith.NativeWindow[]
---@field status Wraith.Status
---@field surfaces Wraith.SurfaceIndex
---@field target string opaque original-input receipt; compare for equality only
---@field data? T
---@field resource? Wraith.ResourceEvent
---@field invocation? Wraith.InvocationContext

wraith = wraith or {}
---@class Wraith.SessionAPI
wraith.session = wraith.session or {}
---@return Wraith.SessionSnapshot
function wraith.session.get() end

---@class Wraith.InputAPI
wraith.input = wraith.input or {}
---@return Wraith.InputSnapshot
function wraith.input.get() end
-- feeds at most 128 native keys per batch, without recursively applying plugin mappings.
---@param keys string
function wraith.input.feed(keys) end
---@param mode Wraith.InputMode
function wraith.input.set_mode(mode) end

---@class Wraith.PromptAPI
wraith.prompt = wraith.prompt or {}
---@return string captured_draft
function wraith.prompt.get() end
---@param text string
function wraith.prompt.set(text) end
