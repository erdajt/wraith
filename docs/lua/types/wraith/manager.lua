---@meta

---@alias Wraith.PackageAction 'install'|'update'|'restore'
---@alias Wraith.PackageSource {kind: 'local', dir: string}|{kind: 'git', url: string}
---@alias Wraith.PackageSelector {kind: 'head'}|{kind: 'branch'|'tag'|'commit', value: string}
---@alias Wraith.PackageDeclarations string|Wraith.PackageSpec|Wraith.PackageImport|Wraith.PackageDeclarations[]
---@alias Wraith.PackageImportSource string|fun(): table
---@class Wraith.PackageImport
---@field import Wraith.PackageImportSource
---@field name? string required for function imports; optional alias for module imports
---@field enabled? boolean|fun(): boolean
---@field cond? boolean|fun(): boolean
---@alias Wraith.PackageCleanup fun()
---@alias Wraith.PackageKeyMode Wraith.KeyMode|'n'|'i'|'v'|'x'|'o'|'c'|'t'
---@alias Wraith.PackageKeyEntry string|Wraith.PackageKey
---@alias Wraith.PackageKeyGenerator fun(spec: Wraith.NormalizedPackage, keys: Wraith.PackageKey[]): (string|Wraith.PackageKeyEntry[]|nil)
---@class Wraith.PackageEvent
---@field event Wraith.Event|Wraith.Event[] exact names; patterns require namespaced custom events
---@field pattern? string|string[] explicit subject patterns; omitted means unconditional
---@class Wraith.NormalizedPackageEvent
---@field event Wraith.Event
---@field pattern string
---@alias Wraith.PackageEventEntry Wraith.Event|Wraith.PackageEvent|Wraith.Event[]
---@alias Wraith.PackageEvents Wraith.Event|Wraith.PackageEvent|Wraith.PackageEventEntry[]
---@alias Wraith.PackageEventGenerator fun(spec: Wraith.NormalizedPackage, events: (Wraith.Event|Wraith.NormalizedPackageEvent)[]): (Wraith.PackageEvents|false|nil)
---@class Wraith.PackageKey
---@field [1]? string shorthand for keys
---@field [2]? string|false|fun(ctx: Wraith.Context) shorthand for action; false removes the mapping
---@field keys? string
---@field action? string|false|fun(ctx: Wraith.Context) explicit first-use action
---@field mode? Wraith.PackageKeyMode|Wraith.PackageKeyMode[] defaults to n
---@field desc? string shorthand for description
---@field description? string
---@class Wraith.PackageSpec
---@field [1]? string repository shorthand, remote url, local path or existing package name
---@field repo? string same source forms as the first position; choose one repository field
---@field url? string explicit https, ssh, scp-style or file remote
---@field dir? string local checkout override; absolute, home-relative or relative to the effective config directory
---@field dev? boolean select a development checkout; false suppresses development patterns
---@field name? string defaults to lowercase repository/directory basename
---@field main? string explicit entrypoint; otherwise infer from the selected plugin's lua directory
---@field dependencies? Wraith.PackageDeclarations bare dependency names refer to existing declarations
---@field enabled? boolean|fun(spec: Wraith.PackageSpec): boolean
---@field optional? boolean qualifies only with a surviving nonoptional declaration
---@field required? boolean send nothing to a model until this plugin is loaded; default false
---@field specs? Wraith.PackageDeclarations scoped declarations without dependency edges
---@field priority? integer default 50, within -1000000..1000000
---@field lazy? boolean defaults to dependency-only declarations or command, event or key triggers
---@field cmd? string|string[]
---@field event? Wraith.PackageEvents|false|Wraith.PackageEventGenerator
---@field keys? string|Wraith.PackageKeyEntry[]|false|Wraith.PackageKeyGenerator
---@field init? fun(spec: Wraith.NormalizedPackage): Wraith.PackageCleanup?
---@field opts_extend? string[] dotted list paths, inherited by later fragments
---@field opts? table|fun(spec: Wraith.NormalizedPackage, opts: table): table? nil retains in-place changes
---@field config? boolean|fun(spec: Wraith.NormalizedPackage, opts: table): Wraith.PackageCleanup? false skips configuration only without opts
---@field branch? string choose one branch, tag or commit
---@field tag? string
---@field commit? string full lowercase commit id
---@field pin? boolean
---@field build? string|string[]|fun(plugin: {name: string, dir: string, build_dir: string, commit?: string}) runs after an install or a changed revision, in a directory of its own
---@field import? Wraith.PackageImportSource collects specs after this explicit source declaration
---@field cond? boolean|fun(spec: Wraith.PackageSpec): boolean excludes activation while retaining existing dependency pins
---@class Wraith.NormalizedPackage
---@field name string
---@field source Wraith.PackageSource
---@field selector Wraith.PackageSelector
---@field pin boolean
---@field declared_source Wraith.PackageSource original repository or standalone local source
---@field declared_selector Wraith.PackageSelector original revision intent before local override
---@field declared_pin boolean original pin before local override
---@field dev? boolean resolved development selection; false after git fallback
---@field dir? string selected local directory
---@field main? string declared entrypoint, remains nil when inferred
---@field dependencies string[]
---@field enabled boolean
---@field priority integer
---@field lazy boolean
---@field cmd string[]
---@field event (Wraith.Event|Wraith.NormalizedPackageEvent)[]
---@field keys {keys: string, action?: string|fun(ctx: Wraith.Context), mode: Wraith.KeyMode, description: string}[]
---@field init? fun(spec: Wraith.NormalizedPackage): Wraith.PackageCleanup?
---@field opts_extend? string[] dotted list paths, inherited by later fragments
---@field opts? table|fun(spec: Wraith.NormalizedPackage, opts: table): table?
---@field config? boolean|fun(spec: Wraith.NormalizedPackage, opts: table): Wraith.PackageCleanup?

---@class Wraith.PackageStorageOptions
---@field root? string absolute; defaults to stdpath('data') .. '/packages'
---@field lockfile? string absolute; defaults to stdpath('config') .. '/wraith-lock.json'
---@field timeout_ms? integer default 300000, 1..86400000
---@field lock_timeout_ms? integer default 5000, 1..300000
---@field git_env? {GIT_ASKPASS?: string, GIT_SSH?: string, GIT_SSH_COMMAND?: string, SSH_ASKPASS?: string}
---@class Wraith.PackageViewKeys
---@field refresh? string|false default r
---@field install? string|false default i
---@field update? string|false default u
---@field restore? string|false default s
---@field cancel? string|false default x
---@field retry? string|false default t
---@field close? string|false default q
---@field inspect? string|false default <Enter>
---@field load? string|false default l
---@field unload? string|false default d
---@field log? string|false default o
---@field sync? string|false default S
---@field build? string|false default b
---@field clean? string|false default c
---@field profile? string|false default p
---@field filter? string|false default f
---@class Wraith.PackageViewOptions
---@field position? 'center'|'left'|'right'|'above'|'below' default center
---@field hints? boolean|'tips' default true; the row that names the keys
---@field keys? Wraith.PackageViewKeys
---@class Wraith.PackageDefaults
---@field lazy? boolean default false; explicit package lazy takes precedence
---@field cond? boolean|fun(spec: Wraith.PackageSpec): boolean used when the package omits cond
---@class Wraith.DevelopmentPackage: Wraith.PackageSpec
---@field name string normalized package identity
---@field url string declared git source
---@field dev true
---@class Wraith.PackageDevelopment
---@field path? string|fun(spec: Wraith.DevelopmentPackage): string default ~/projects; strings append the package name, functions return the full directory
---@field patterns? string[] literal substrings of the declared remote url; default empty
---@field fallback? boolean use git when the development directory is absent or not a directory; default false
---@class Wraith.PackageManagerOptions
---@field install? {missing?: boolean} default true; defer init until missing sources become available
---@field defaults? Wraith.PackageDefaults
---@field dev? Wraith.PackageDevelopment
---@field storage? Wraith.PackageStorageOptions
---@field ui? Wraith.PackageViewOptions
---@field shipped? {follow?: boolean|string[]} shipped packages that track their remote instead of the release's copy

---@class Wraith.PackageStatus
---@field name string
---@field source? Wraith.PackageSource
---@field selector? Wraith.PackageSelector
---@field pin? boolean
---@field dev? boolean resolved selection from the active graph
---@field declared_source? Wraith.PackageSource original source for active packages
---@field declared_selector? Wraith.PackageSelector original revision for active packages
---@field declared_pin? boolean original pin for active packages
---@field commit? string currently selected installed commit
---@field path? string usable local or installed directory
---@field state 'local'|'installed'|'installing'|'waiting'|'missing'|'source-conflict'|'unloaded'|'excluded'
---@field error? string
---@field loaded boolean
---@field managed boolean init wrapper is present
---@field installed? boolean
---@field lazy? boolean
---@field loaded_commit? string commit chosen by the active runtime
---@field build? true the package declares a build
---@field built? boolean the build of the installed revision finished
---@field load_order? integer position among the packages loaded in this runtime
---@field load_ms? number time the load took, with the packages it pulled in
---@field own_ms? number time the load took without them
---@field requested_main? string explicitly declared entrypoint
---@field selected_main? string bound entrypoint, retained after unload or failure
---@field loaded_main? string entrypoint of active automatic setup
---@field main_source_kind? 'file'|'preload' a preload's code is independent of the checkout commit
---@field main_source_path? string selected file path
---@field restart_required? boolean disk selection differs from this runtime's frozen source
---@field exclusion? 'disabled'|'conditional'|'optional'|'scope'
---@field retained_commit? string existing lock pin; does not imply an installed checkout
---@field origins? {index: integer, module?: string, path?: string}[] surviving declaration origins before exclusion
---@class Wraith.PackageOperation
---@field id string
---@field state 'preparing'|'fetching'|'verifying'|'publishing'|'building'|'cleaning'|'installed'|'cleaned'|'failed'|'cancelled'|'conflict'|'uncertain'
---@field phase string latest progress phase; retained after completion
---@field restart_required string[]
---@field name? string package being processed
---@field message? string
---@field error? string
---@field code? integer child exit code
---@field generation? string selected lock generation
---@field log? string at most 8 kib of stderr
---@field log_truncated? boolean
---@field cleanup_warning? string publication succeeded; private cleanup needs inspection
---@field failures? table<string, string> packages that could not be fetched; an install goes on with the others
---@field late? boolean a start put repositories off that took too long
---@field build_errors? table<string, string> packages that were installed and whose build failed
---@field removed? integer directories a clean removed
---@class Wraith.PackageManagerStatus
---@field starting boolean startup installation or initialization is pending
---@field pending_actions integer retained startup and patterned event actions, including rejected replay
---@field packages Wraith.PackageStatus[]
---@field operation? Wraith.PackageOperation
---@class Wraith.PlannedPackage
---@field name string
---@field source Wraith.PackageSource
---@field selector Wraith.PackageSelector
---@field pin boolean
---@field state 'local'|'locked'|'resolve'
---@field path? string local path
---@field commit? string selected exact commit when already known
---@field previous? string previous locked commit
---@class Wraith.PackagePlan
---@field id string frozen single-use plan handle; only 16 most recent plans are retained
---@field summary {id: string, action: Wraith.PackageAction, packages: Wraith.PlannedPackage[], pruned: string[]}
---@class Wraith.PackageRecovery
---@field root string
---@field lock_directory string
---@field staging string[] first bounded directory page, not a stale-file judgment
---@field publication string[] candidate/baseline filenames in the bounded directory page
---@field truncated {staging: boolean, publication: boolean}
---@field errors {path: string, error: string}[]

---@class Wraith.PackageManager
local manager = {}

-- validates the graph before init; at most 63 enabled specs and available lifecycle capacity.
-- missing git sources install after ready unless install.missing is false.
---@param specs Wraith.PackageDeclarations
---@param options? Wraith.PackageManagerOptions
---@return Wraith.PackageManager
function manager.setup(specs, options) end

-- keeps a repository, OWNER/REPO or a url, in config.yaml and returns the name of its package; a reload installs it.
-- with first it starts before the first frame, as a theme has to. from a callback only.
---@param source string
---@param options? { first?: boolean }
---@return string name
function manager.add(source, options) end
-- takes a package out that was added, by its name or source. from a callback only.
---@param name string
function manager.remove(name) end

-- reconciles abandoned work and pending cleanup receipts; no activation or network access.
---@return Wraith.PackageManagerStatus
function manager.status() end
---@param name string
function manager.load(name) end
-- removes activation and init wrappers; active dependents prevent unloading.
---@param name string
function manager.unload(name) end
-- cancels installation and removes managed wrappers in reverse dependency order.
function manager.unload_all() end

---@param action Wraith.PackageAction
---@param names? string[] omitted selects all configured packages and dependencies
---@return Wraith.PackagePlan
function manager.plan(action, names) end
-- executes the exact frozen plan without another confirmation; one active operation.
-- at most 16 completed cleanup receipts may await host acceptance before execution pauses.
---@param plan_id string
---@return string operation_id
function manager.execute(plan_id) end
---@param operation_id? string current operation when omitted
---@return boolean cancellation_requested
function manager.cancel(operation_id) end
-- reconciles pending startup and retries retained events without rematching.
function manager.retry() end
---@return Wraith.PackageRecovery
function manager.recover() end

-- direct operations prepare and execute without a confirmation dialog.
---@param names? string|string[]
---@return string operation_id
function manager.install(names) end
---@param names? string|string[]
---@return string operation_id
function manager.update(names) end
---@param names? string|string[]
---@return string operation_id
function manager.restore(names) end
-- runs the build of the packages named, or of every package that declares one, after verifying their checkouts.
---@param names? string|string[]
---@return string operation_id
function manager.build(names) end
-- where the build of a package's installed revision wrote; nil until that build has finished.
---@param name string
---@return string? directory
function manager.build_dir(name) end
-- removes every checkout and build directory that neither the lock nor this runtime names.
---@return string operation_id
function manager.clean() end
-- opens the one window every package action runs from.
function manager.open() end

return manager
