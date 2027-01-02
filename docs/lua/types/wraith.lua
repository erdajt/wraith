---@meta

-- editor declarations only. host validation failures raise lua errors.
---@alias Wraith.JSON nil|boolean|number|string|Wraith.JSON[]|table<string, Wraith.JSON>|userdata
---@alias Wraith.InputMode 'normal'|'insert'|'visual'|'visual-line'|'visual-block'|'search'
-- terminal.copy and its modes are accepted and never fire: a shell's normal mode is a buffer.
---@alias Wraith.KeyMode '*'|'command'|'search'|'picker'|'output'|'buffer'|'terminal'|'terminal.copy'|'prompt.insert'|'buffer.insert'|'prompt.normal'|'prompt.visual'|'prompt.operator'|'prompt.argument'|'prompt.search'|'chat.normal'|'chat.visual'|'chat.operator'|'chat.argument'|'chat.search'|'output.normal'|'output.visual'|'output.operator'|'output.argument'|'output.search'|'buffer.normal'|'buffer.visual'|'buffer.operator'|'buffer.argument'|'buffer.search'|'terminal.copy.normal'|'terminal.copy.visual'|'terminal.copy.operator'|'terminal.copy.argument'|'terminal.copy.search'
---@alias Wraith.Event 'ready'|'session_changed'|'window_changed'|'buffer_changed'|'response_finished'|'jobs_changed'|'terminals_changed'|'row_opened'|'conversations_changed'|'config_changed'|'status_changed'|string
---@alias Wraith.Mapping string|fun(ctx: Wraith.Context)|{keys: string}

---@class Wraith
---@field api_version integer
---@field capabilities table<string, boolean>
---@field config Wraith.ConfigAPI
---@field theme Wraith.ThemeAPI
---@field keymap Wraith.KeymapAPI
---@field commands Wraith.CommandsAPI
---@field events Wraith.EventsAPI
---@field plugins Wraith.PluginsAPI
---@field paths Wraith.PathsAPI
---@field runtimepath Wraith.RuntimepathAPI
---@field modules Wraith.ModulesAPI
---@field json Wraith.JSONAPI
---@field fs Wraith.FSAPI
---@field http Wraith.HTTPAPI
---@field timer Wraith.TimerAPI
---@field process Wraith.ProcessAPI
---@field resource Wraith.ResourceAPI
---@field buffers Wraith.BuffersAPI
---@field windows Wraith.WindowsAPI
---@field regions Wraith.RegionsAPI
---@field images Wraith.ImagesAPI
---@field ui Wraith.UIAPI
---@field input Wraith.InputAPI
---@field prompt Wraith.PromptAPI
---@field session Wraith.SessionAPI
---@field sessions Wraith.SessionsAPI
---@field jobs Wraith.JobsAPI
---@field terminals Wraith.TerminalsAPI
---@field blocks Wraith.BlocksAPI
---@field workspace Wraith.WorkspaceAPI
---@field status Wraith.StatusAPI
---@field editor Wraith.EditorAPI
---@field hooks Wraith.HooksAPI
---@field gates Wraith.GatesAPI
---@field instructions Wraith.InstructionsAPI
---@field standins Wraith.StandinsAPI
---@field files Wraith.FilesAPI
---@field providers Wraith.ProvidersAPI
---@field tools Wraith.ToolsAPI
---@field invocation Wraith.InvocationAPI
wraith = wraith or {}
wraith.api_version = 2
wraith.capabilities = {
	trusted_lua = true,
	runtimepath = true,
	stdpath = true,
	paths_secret = true,
	paths_match = true,
	modules = true,
	module_sources = true,
	module_loading = true,
	module_providers = true,
	module_preparation = true,
	metadata_event_listeners = true,
	event_match_metadata = true,
	event_pattern_matching = true,
	event_pattern_matching_async = true,
	owned_registration_release = true,
	owned_event_listeners = true,
	keymap_replay = true,
	command_metadata = true,
	command_execution = true,
	command_replay = true,
	command_aliases = true,
	command_optional_arguments = true,
	command_completions = true,
	command_direct = true,
	command_scope = true,
	command_leader = true,
	command_prompt = true,
	live_registration = true,
	custom_events = true,
	plugin_lifecycle = true,
	plugins_unload_many = true,
	plugins_state = true,
	plugins_identity = true,
	plugins_official = true,
	plugins_required = true,
	plugins_starting = true,
	themes = true,
	theme_paths = true,
	ready_replay = true,
	scheduling = true,
	detached_scheduling = true,
	json = true,
	json_encode_limits = true,
	json_large = true,
	json_indent = true,
	filesystem = true,
	http = true,
	timers = true,
	managed_resources = true,
	process = true,
	buffers = true,
	windows = true,
	window_center = true,
	tool_approval_none = true,
	tool_inline = true,
	file_tokens = true,
	tool_previews = true,
	tool_free_text = true,
	tool_references = true,
	tool_long = true,
	tool_prepare = true,
	tool_commands = true,
	tool_change = true,
	tool_change_counts = true,
	gate_attended = true,
	status_header = true,
	standins_bare = true,
	tool_hides = true,
	tool_instructs = true,
	tool_rest = true,
	tool_changed = true,
	jobs_shared = true,
	job_buffers = true,
	jobs_all = true,
	jobs_file = true,
	jobs_share = true,
	editor_buffer = true,
	job_stop = true,
	stop_asked = true,
	jobs_start = true,
	jobs_writes = true,
	jobs_own = true,
	tools_meanwhile = true,
	assistant_queries = true,
	regions = true,
	compact_header = true,
	context_region = true,
	region_links = true,
	latest_user = true,
	activity_region = true,
	job_event_labels = true,
	dialogs = true,
	dialog_questions = true,
	model_ask = true,
	editor_open = true,
	editor_saved = true,
	terminals_paste = true,
	text_hash = true,
	text_diff = true,
	file_locks = true,
	files_restore = true,
	files_search = true,
	shell_source = true,
	shell_outline = true,
	shell_writes = true,
	window_ratios = true,
	window_area = true,
	terminals = true,
	blocks = true,
	blocks_get = true,
	row_opened = true,
	buffer_keymaps = true,
	hooks = true,
	gates = true,
	instructions = true,
	standins = true,
	standins_redact = true,
	providers = true,
	provider_drafts = true,
	model_tools = true,
	invocations = true,
	deferred_invocations = true,
	workspace_queries = true,
	conversations_tell = true,
	conversations_own_rest = true,
	tell_asked = true,
	terminals_shared = true,
	conversations_create = true,
	status_label = true,
	tool_scope = true,
	row_details = true,
	requests_before = true,
	requests_think = true,
	package_settings = true,
	settings_sections = true,
	plugins_named = true,
	gate_hidden = true,
	gate_edits = true,
	gate_shown = true,
	sessions_words = true,
	keymap_default = true,
	status = true,
	status_values = true,
	activity_status = true,
	images = true,
	luajit = false,
	native_modules = false,
}

-- reads the environment wraith was started with. private variables are not in it.
---@param name string
---@return string? value
function wraith.getenv(name) end

-- queues a notice; runtime callbacks only, at most 64 kib per message.
---@param message string
function wraith.notify(message) end

-- queues a registered host action; implicit input edits keep their workspace guards.
---@param name string
---@param argument? string
function wraith.action(name, argument) end

---@class Wraith.ScheduleOptions
---@field detached? boolean do not inherit the creating invocation after host acceptance

-- runs once after the current host batch, with fresh context; 128 pending, 64 at setup.
---@param callback fun(ctx: Wraith.Context)
---@param options? Wraith.ScheduleOptions plain table; omitted or false detached retains invocation inheritance
function wraith.schedule(callback, options) end

---@class Wraith.KeymapAPI
wraith.keymap = wraith.keymap or {}
-- default yields to what the user mapped the keys to, for the keys a package offers.
---@param mode Wraith.KeyMode
---@param keys string
---@param target Wraith.Mapping
---@param description? string
---@param options? { default?: boolean }
function wraith.keymap.set(mode, keys, target, description, options) end
---@param mode Wraith.KeyMode
---@param keys string
function wraith.keymap.del(mode, keys) end
-- removes this owner's mapping or deletion, exposing surviving layers.
---@param mode Wraith.KeyMode
---@param keys string
---@return boolean released
function wraith.keymap.release(mode, keys) end
-- resolves one chord after publication, provided the original input target still matches.
---@param keys string
---@param ctx Wraith.Context
function wraith.keymap.replay(keys, ctx) end
---@param keys string
---@return string[] canonical_tokens
function wraith.keymap.parse(keys) end
---@param mode Wraith.KeyMode
---@param keys string
---@return true
function wraith.keymap.validate(mode, keys) end

---@class Wraith.CommandOptions
---@field replace? boolean
---@field arguments? boolean|'optional' true waits for input when the name is completed from a part; 'optional' runs from a part too
---@field bang? boolean allow one optional ! on textual invocation
---@field scope? 'own'|'shown' own refuses the command while an agent is on screen; shown by default. behind wraith.capabilities.command_scope
---@field ["private"]? boolean what is typed after it is never kept in the input history. behind wraith.capabilities.command_scope
---@field leader? string keys after the leader that run it, such as "b", where the user's own leave room. behind wraith.capabilities.command_leader
---@field prompt? string a regular expression; what the user sends and matches it goes to this command, whole, instead of the assistant. behind wraith.capabilities.command_prompt
---@field aliases? string[] up to eight distinct case-sensitive names; plain dense array
---@field complete? (string|string[])[] words offered for the start of the argument, each a word or { word, what it does }; at most 256
---@field direct? boolean takes a line of the prompt whose word after the slash is no command, and offers the words of complete there; one command at a time. behind wraith.capabilities.command_direct

---@class Wraith.CommandDefinition
---@field name string exact canonical name
---@field kind 'plugin'|'native'
---@field definition string generation-local callback id or native:name
---@field bang boolean
---@field description? string plugin definitions only
---@field arguments? boolean plugin definitions only
---@field scope? 'own'|'shown' plugin definitions only
---@field ["private"]? boolean plugin definitions only
---@field owner? string plugin definitions only
---@field lease? string plugin definitions only
---@field aliases? string[] detached declared aliases; plugin definitions only
---@field visible_aliases? string[] aliases still claimed by this definition; plugin definitions only

---@class Wraith.CommandRunOptions
---@field argument? string raw plugin input; native handlers trim surrounding whitespace
---@field bang? boolean optional bang flag; use the exact native name for native force commands

---@class Wraith.CommandsAPI
wraith.commands = wraith.commands or {}
---@param name string canonical lowercase registration name
---@param callback fun(ctx: Wraith.Context)
---@param description? string
---@param options? Wraith.CommandOptions
function wraith.commands.create(name, callback, description, options) end
---@param name string canonical registration name; aliases are rejected
function wraith.commands.delete(name) end
-- removes this owner's command or deletion, exposing surviving layers.
---@param name string canonical registration name; aliases are rejected
---@return boolean released
function wraith.commands.release(name) end
-- reads detached metadata for an exact visible definition, or nil when absent.
---@param name string exact canonical name or alias
---@return Wraith.CommandDefinition? definition
function wraith.commands.get(name) end
-- queues the exact current definition; runtime callbacks only.
---@param name string exact canonical name or alias; optional bang suffixes are not parsed
---@param options? Wraith.CommandRunOptions
function wraith.commands.run(name, options) end
-- queues the current definition with original command metadata and input constraints.
---@param name string original canonical name; its typed alias must still select the replacement
---@param ctx Wraith.Context
function wraith.commands.replay(name, ctx) end

---@class Wraith.EventMatchResult
---@field matches boolean[] one result per input pattern, in input order

---@class Wraith.EventsAPI
wraith.events = wraith.events or {}
-- observers run in registration order with individual 50 ms cooperative budgets.
---@generic T
---@param name Wraith.Event
---@param callback fun(ctx: Wraith.Context<T>)
---@return string listener_id
function wraith.events.on(name, callback) end
---@param listener_id string
function wraith.events.off(listener_id) end
-- only namespaced custom events can be broadcast by plugins.
---@param name string
---@param data? Wraith.JSON
---@param options? {match?: string} explicit subject, at most 4096 utf-8 bytes without C0 or DEL
function wraith.events.emit(name, data, options) end
-- pure glob matching; validates the pattern before returning false for an absent subject.
---@param pattern string bounded, anchored, case-sensitive glob
---@param subject? string explicit subject; never inferred from context or payload
---@return boolean matched
function wraith.events.matches(pattern, subject) end
-- owned worker; structural errors raise now, syntax errors arrive in terminal data.
---@param patterns string[] at most 512 entries and 64 kib of pattern bytes
---@param subject string|nil explicit subject; nil still validates every pattern
---@param callback fun(ctx: Wraith.Context<Wraith.ResourceCompletion<Wraith.EventMatchResult>>)
---@return string resource_id
function wraith.events.match_async(patterns, subject, callback) end
---@param name Wraith.Event
---@param options? {owned?: boolean}
---@return string[] listener_ids
function wraith.events.listeners(name, options) end
-- explicit empty listeners deliver nothing; retired listeners are skipped.
---@param name Wraith.Event
---@param data Wraith.JSON
---@param options {listeners: string[], match?: string}
function wraith.events.dispatch(name, data, options) end
-- catches up ready subscribers once per effect batch after native ready starts.
---@param listeners string[]
function wraith.events.replay_ready(listeners) end

---@class Wraith.OfficialPackage
---@field name string
---@field source string remote the checkout was pinned from
---@field directory string absolute path of the verified checkout
---@field module string lua entry module
---@field required boolean nothing is sent without it

---@class Wraith.RequiredPackage
---@field name string what the user reads
---@field plugin? string its name in plugins.list
---@field problem? string why it could not be loaded
---@field installing? boolean it has to be fetched first
---@field disabled? boolean the user turned it off by name

---@class Wraith.PluginsAPI
wraith.plugins = wraith.plugins or {}
---@return string[] module_names
function wraith.plugins.list() end
-- snapshots the current host lifecycle; absent names return nil.
---@param module string
---@return 'loading'|'loaded'|nil state
function wraith.plugins.state(module) end
-- reads an opaque runtime-local identity; loading or absent names return nil.
---@param module string
---@return string|nil identity
function wraith.plugins.identity(module) end
-- lists the packages this release ships as verified local checkouts, for a manager to declare by default.
---@return Wraith.OfficialPackage[] packages detached copies
function wraith.plugins.official() end
-- says which packages have to be loaded before anything is sent, and whether others are still on their way. the last call
-- of the package manager holds.
---@param packages Wraith.RequiredPackage[]
---@param options? { starting?: boolean }
function wraith.plugins.required(packages, options) end
-- requires a module with setup(options); optional teardown and returned cleanup are owned.
---@param module string
---@param options? table
---@param load_options? {dependency?: boolean, name?: string} name is what the user knows the package by
function wraith.plugins.load(module, options, load_options) end
-- refuses unloading an executing package or one with active dependents.
---@param module string
function wraith.plugins.unload(module) end
-- stages up to 128 unique loaded names together; empty is a no-op, outside dependents reject.
---@param modules string[]
function wraith.plugins.unload_many(modules) end
---@param module string
function wraith.plugins.depend(module) end
-- calls one captured export under its package owner; one return value, at most 16 arguments.
---@generic T
---@param module string
---@param method string
---@param ... any
---@return T
function wraith.plugins.call(module, method, ...) end

---@class Wraith.PathsAPI
wraith.paths = wraith.paths or {}
---@param kind 'config'|'data'|'cache'|'state'
---@return string absolute_path
function wraith.paths.stdpath(kind) end
---@param path string
---@param options? { pattern?: boolean }
---@return 'in'|'above'|nil
function wraith.paths.secret(path, options) end
---@param pattern string
---@param path string
---@return boolean|nil fits
---@return string|nil problem
function wraith.paths.match(pattern, path) end

---@class Wraith.RuntimepathAPI
wraith.runtimepath = wraith.runtimepath or {}
---@return string[] roots
function wraith.runtimepath.list() end
---@param path string
function wraith.runtimepath.prepend(path) end
---@param path string
function wraith.runtimepath.append(path) end
---@param path string
function wraith.runtimepath.remove(path) end

---@class Wraith.ModuleSource
---@field name string normalized module name
---@field kind 'file'|'preload'
---@field path? string absolute source path for files
---@field identity string opaque source identity, stable within this runtime
---@field load fun(): ... runs the bound source afresh and preserves all return values

---@alias Wraith.ModuleCheckPhase 'validate'|'before'|'after'
---@alias Wraith.ModuleCheck fun(name: string, phase: Wraith.ModuleCheckPhase, proof: any, executed: boolean): any
---@class Wraith.ModuleResolution
---@field plugin string selected lifecycle module
---@field prepare? fun(name: string) establishes prerequisites before activation under the resolver owner
---@field activate fun(name: string) loads the selected plugin under the resolver owner
---@field check Wraith.ModuleCheck verifies source/cache ownership; before returns the token passed to after
---@alias Wraith.ModuleResolver fun(name: string): Wraith.ModuleResolution?

---@class Wraith.ModulesAPI
wraith.modules = wraith.modules or {}
--- registers owned metadata resolution; nil means a miss, at most 32 providers.
---@param resolve Wraith.ModuleResolver
---@return string provider_id opaque id, never reused within this runtime
function wraith.modules.provider(resolve) end

--- removes a live provider owned by the caller; prior claims and poison remain.
---@param provider_id string
function wraith.modules.remove_provider(provider_id) end

--- reports the native require marker without evaluating a module or exposing its cache value.
---@param name string dotted module name, at most 128 bytes
---@return boolean loading
function wraith.modules.loading(name) end

-- discovers an exact module and immediate children from the first selected source root.
---@param name string dotted module name, at most 128 bytes
---@return Wraith.ModuleSource[] sources sorted by name, at most 256
function wraith.modules.discover(name) end

--- lists immediate file modules in one explicit root's lua directory without evaluating them.
---@param root string absolute existing directory; explicit root symlinks are followed
---@return Wraith.ModuleSource[] sources sorted by name, at most 256
function wraith.modules.catalog(root) end

--- binds one file module from an explicit root, checking lua layout before legacy root files.
---@param root string absolute existing directory
---@param name string dotted module name
---@return Wraith.ModuleSource? source nil only when neither layout contains the module
function wraith.modules.source(root, name) end
