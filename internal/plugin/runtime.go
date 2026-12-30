package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/variables"
	lua "github.com/yuin/gopher-lua"
)

// callbackBudget is how long one callback may run before it is stopped. it is a variable so that a binary
// built with the race detector, where the same work takes several times as long, can measure the same work.
var callbackBudget = 250 * time.Millisecond

// observerBudget is the same limit for one observer of an event.
var observerBudget = 50 * time.Millisecond

// Command describes a visible command and its generation-local callbacks.
type Command struct {
	Name, Description, Callback, Complete string
	Aliases                               []string
	Owner, Lease                          string
	NeedsArgument                         bool
	OptionalArgument                      bool
	Bang                                  bool
	Own, Private                          bool
	Leader, Prompt                        string
	Choices                               []CommandChoice
}

// CommandChoice is one word a command offers for its argument and what the word does.
type CommandChoice struct{ Text, Detail string }

var ErrQueueFull = errors.New("plugin callback queue is full")

type Manifest struct {
	ToolCatalog    *modeltool.Catalog `json:"-"`
	Providers      []ProviderDefinition
	Tools          []ToolDefinition
	Hooks          []HookDefinition
	Gates          []AskedDefinition
	Requests       []AskedDefinition
	Instructions   []Instruction
	Settings       []Setting
	Standins       *StandinProvider
	Surface        []SurfaceMutation
	Resources      []string
	Config         config.Config
	Events         []string
	Listeners      map[string][]string
	Commands       []Command
	CommandCatalog []CommandEntry
	Callbacks      []string
	Overridden     []string
	Diagnostics    []string
	// PackageKeys are the mappings of Config.Keymaps that are a package's and not the user's.
	PackageKeys []keymap.Binding
	// Unready says why nothing may be sent with this configuration, and is empty when something may. Installing says
	// that it only waits for a package that is still being installed.
	Unready    string
	Installing bool
}

type Effect struct {
	Name, Argument string
	Owner, Lease   string
	Invocation     string
	Config         *config.Config
	Data           any
	Match          *string
}

type Result struct {
	Invocation string
	Effects    []Effect
	Err        error
	Manifest   *Manifest
	Revision   uint64
	Base       []keymap.Binding
}

type request struct {
	callback, event string
	data            []byte
	config          config.Config
	reply           *completion
	revision        uint64
	resource        *ResourceEvent
	invocation      *InvocationStart
	invocationID    string
	listeners       []string
	command         *CommandCall
	cleanup         string
	cleanupDiscard  string
}

type dispatchOptions struct {
	resource     *ResourceEvent
	invocation   *InvocationStart
	invocationID string
	listeners    []string
	command      *CommandCall
	cleanup      string
}

type completion struct {
	channel chan Result
	once    sync.Once
}

// resolve releases a caller once, including cancellation during a blocking native call.
func (c *completion) resolve(result Result) {
	c.once.Do(func() { c.channel <- result })
}

type Runtime struct {
	hidden                                  *variables.Hidden
	invocations                             *invocationManager
	hooks                                   chan hookCall
	startupInstalled                        bool
	startupReady                            chan struct{}
	startupConsumed                         chan struct{}
	surfaces                                *SurfaceStore
	services                                *resourceManager
	discarded                               map[string]bool
	diagnostics                             []string
	notices                                 chan string
	queue                                   chan request
	done                                    chan struct{}
	ctx                                     context.Context
	cancel                                  context.CancelFunc
	mu                                      sync.Mutex
	pending                                 map[string]request
	waiting                                 map[*completion]struct{}
	manifest                                Manifest
	revision, nextRevision, pendingRevision uint64
	ack                                     chan publicationDecision
}

type engine struct {
	reserved           []string
	hidden             *variables.Hidden
	nativeModules      nativeModules
	moduleProviders    []moduleProvider
	moduleExecutions   map[string]moduleExecution
	moduleClaims       map[string]*moduleClaim
	moduleDisposals    [][]moduleExecution
	moduleInvocations  int
	moduleRequests     []*moduleRequest
	moduleActivating   []string
	modulePreparing    []modulePreparation
	moduleResolving    []string
	moduleViolation    error
	moduleSources      map[string]moduleSource
	moduleNamespaces   []string
	runtimeRoots       []string
	invocations        *invocationManager
	invocationID       string
	completion         *CompletionQuery
	deferredTouched    map[string]bool
	acceptedExtensions map[string]bool
	jsonCodec          jsonCodec
	extensionState
	pureHook      bool
	hookViolation error
	ownershipLayers
	schedulerState
	resourceState
	surfaceState
	surfaces       *SurfaceStore
	services       *resourceManager
	L              *lua.LState
	manifest       Manifest
	functions      map[string]*lua.LFunction
	events         map[string][]string
	cleanup        []cleanupHook
	disposing      []cleanupHook
	actions        map[string]bool
	builtins       map[string]bool
	effects        []Effect
	snapshot       any
	setup          bool
	readyStarted   bool
	closing        bool
	serial         uint64
	dirty          bool
	rollback       *registryState
	loaded         map[string]bool
	official       []OfficialPackage
	undeclared     string
	late           string
	required       *declaration
	release        []Requirement
	packages       map[string]packageRecord
	packageCalls   []string
	observerErrors []error
}

// Open loads one candidate on its VM owner; callers install it only after validating its manifest.
// locations overrides data and cache paths; directory remains the configuration root.
func Open(parent context.Context, directory string, c config.Config, actions []string, locations ...config.Paths) (*Runtime, error) {
	if len(locations) > 1 {
		return nil, errors.New("plugin runtime accepts one location override")
	}
	var paths config.Paths
	if len(locations) == 1 {
		paths = locations[0]
	}
	return OpenWithOptions(parent, directory, c, actions, Options{Paths: paths})
}

// OpenWithOptions loads explicit package roots without installing or discovering packages itself.
func OpenWithOptions(parent context.Context, directory string, c config.Config, actions []string, options Options) (*Runtime, error) {
	options.Packages = slices.Clone(options.Packages)
	for index := range options.Packages {
		options.Packages[index].Namespaces = slices.Clone(options.Packages[index].Namespaces)
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var detached config.Config
	if err := json.Unmarshal(encoded, &detached); err != nil {
		return nil, err
	}
	detached.Retired = c.Retired
	if options.Hidden == nil {
		options.Hidden = &variables.Hidden{}
	}
	ctx, cancel := context.WithCancel(parent)
	r := &Runtime{
		hidden: options.Hidden,
		ctx:    ctx, cancel: cancel, done: make(chan struct{}),
		startupReady: make(chan struct{}, 1), startupConsumed: make(chan struct{}),
		hooks: make(chan hookCall, 32),
		queue: make(chan request, 128), ack: make(chan publicationDecision, 1),
		notices: make(chan string, 64), discarded: map[string]bool{},
		pending: map[string]request{}, waiting: map[*completion]struct{}{},
	}
	r.services = newResourceManager(ctx)
	r.surfaces = newSurfaceStore(r.services.prefix)
	r.invocations = newInvocationManager(r.services.prefix, r.services.discard)
	ready := make(chan error, 1)
	go r.serve(directory, detached, actions, options, ready)
	go func() {
		<-ctx.Done()
		r.invocations.close()
		r.services.close()
		r.surfaces.close()
		r.cancelWaiters()
	}()
	select {
	case err := <-ready:
		if err != nil {
			r.Close()
			return nil, err
		}
		return r, nil
	case <-ctx.Done():
		r.Close()
		return nil, ctx.Err()
	}
}

// Manifest returns an independent copy of the candidate's registrations and effective settings.
func (r *Runtime) Manifest() Manifest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneManifest(r.manifest)
}

// Submit queues a callback or coalesced event without blocking the ui or retaining mutable state.
func (r *Runtime) Submit(callback, event string, snapshot any, c config.Config) (<-chan Result, error) {
	return r.submit(callback, event, snapshot, c, dispatchOptions{})
}

// submit queues detached state while preserving an optional managed resource identity.
func (r *Runtime) submit(callback, event string, snapshot any, c config.Config, options dispatchOptions) (<-chan Result, error) {
	data, copy, err := encodeRequest(snapshot, c)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	if call := options.command; call != nil && (!call.matchesCommand(r.manifest) || !r.surfaces.OwnerValid(call.Binding.Owner, call.Binding.Lease)) {
		return nil, errors.New("command definition is stale or unavailable")
	}
	if start := options.invocation; completerID(callback) && (start == nil || start.Completion == nil || start.Binding.Callback != callback) {
		return nil, errors.New("command completers run only for their native completion request")
	}
	reply := &completion{channel: make(chan Result, 1)}
	req := request{
		callback: callback, event: event, data: data, config: copy, reply: reply,
		revision: r.revision, resource: options.resource, invocation: options.invocation,
		invocationID: options.invocationID, command: options.command, cleanup: options.cleanup,
	}
	if options.listeners != nil {
		req.listeners = append([]string{}, options.listeners...)
	}
	if previous, ok := r.pending[event]; req.listeners == nil && (event == "window_changed" || event == "session_changed" || event == "buffer_changed") && req.invocationID == "" && ok {
		previous.reply.resolve(Result{})
		delete(r.waiting, previous.reply)
		r.waiting[reply] = struct{}{}
		r.pending[event] = req
		return reply.channel, nil
	}
	select {
	case r.queue <- req:
		r.waiting[reply] = struct{}{}
		if req.listeners == nil && req.invocationID == "" && (event == "window_changed" || event == "session_changed" || event == "buffer_changed") {
			r.pending[event] = req
		}
		return reply.channel, nil
	default:
		return nil, ErrQueueFull
	}
}

// encodeRequest detaches callback data before admission acquires runtime locks.
func encodeRequest(snapshot any, c config.Config) ([]byte, config.Config, error) {
	data, err := json.Marshal(snapshot)
	if err != nil || len(data) > 1<<20 {
		return nil, config.Config{}, errors.New("plugin snapshot exceeds value limits")
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return nil, config.Config{}, err
	}
	var copy config.Config
	if err := json.Unmarshal(encoded, &copy); err != nil {
		return nil, config.Config{}, err
	}
	return data, copy, nil
}

// Close cancels queued and running callbacks; teardown continues on the VM owner.
func (r *Runtime) Close() {
	r.cancel()
	r.invocations.close()
	r.services.close()
	r.surfaces.close()
	r.cancelWaiters()
}

// Done closes after cleanup and VM destruction complete.
func (r *Runtime) Done() <-chan struct{} { return r.done }

// serve owns every VM access from candidate loading through callback execution and teardown.
func (r *Runtime) serve(directory string, c config.Config, actions []string, options Options, ready chan<- error) {
	defer close(r.done)
	defer close(r.notices)
	defer r.cancel()
	defer r.cancelWaiters()
	e, err := load(r.ctx, directory, c, actions, runtimeHosts{services: r.services, surfaces: r.surfaces, invocations: r.invocations, paths: options.Paths, packages: options.Packages, defaults: options.Defaults, official: slices.Clone(options.Official), required: slices.Clone(options.Required), diagnostics: slices.Clone(options.Diagnostics), reserved: slices.Clone(options.Reserved), bare: options.Bare, hidden: r.hidden})
	if err != nil {
		ready <- err
		return
	}
	defer e.L.Close()
	defer func() { r.reportCleanup(e.teardown(0)) }()

	r.mu.Lock()
	r.manifest = cloneManifest(e.manifest)
	r.diagnostics = slices.Clone(e.manifest.Diagnostics)
	r.mu.Unlock()
	ready <- nil
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-r.invocations.settled:
			r.discardScheduled(e)
			e.maintainDeferred()
		case call := <-r.hooks:
			result, err := e.transform(call.context, call.input)
			call.reply <- hookReply{result: result, err: err}
		case <-r.startupReady:
			e.manifest.Surface = nil
			e.surfaceStartupBytes = 0
			e.surfacePreview = nil
			close(r.startupConsumed)
		case req := <-r.queue:
			r.discardScheduled(e)
			e.maintainDeferred()
			if req.cleanupDiscard != "" {
				e.discardCleanup(req.cleanupDiscard)
				continue
			}
			r.mu.Lock()
			if r.startupInstalled {
				e.manifest.Surface = nil
				e.surfaceStartupBytes = 0
				e.surfacePreview = nil
			}
			if req.listeners == nil && req.invocationID == "" && (req.event == "window_changed" || req.event == "session_changed" || req.event == "buffer_changed") {
				req = r.pending[req.event]
				delete(r.pending, req.event)
			}
			scheduled := strings.HasPrefix(req.callback, "lua.schedule.")
			if req.event != "" || scheduled || req.resource != nil || req.invocation != nil || req.invocationID != "" || req.cleanup != "" || req.revision != r.revision {
				req.config.Keymaps = slices.Clone(r.manifest.Config.Keymaps)
			}
			before := slices.Clone(req.config.Keymaps)
			r.mu.Unlock()

			result := e.invoke(r.ctx, req)
			for _, err := range e.observerErrors {
				r.reportCleanup(err)
			}

			r.mu.Lock()
			if err := r.ctx.Err(); err != nil {
				result = Result{Err: err}
			}
			if result.Manifest != nil {
				r.nextRevision++
				result.Revision, r.pendingRevision = r.nextRevision, r.nextRevision
				result.Base = before
			}
			req.reply.resolve(result)
			delete(r.waiting, req.reply)
			r.mu.Unlock()
			if result.Manifest != nil && !r.publish(e, result.Revision) {
				return
			}
			r.discardScheduled(e)
			e.maintainDeferred()
		}
	}
}

// invoke stages command or isolated observer changes for host publication.
// a completer runs only for its claimed native request, and every callback of the call answers under its frozen query.
// a stale completion is settled ahead of the error defer, its slot kept for cleanup; one the sweep missed never starts.
func (e *engine) invoke(parent context.Context, req request) (result Result) {
	e.observerErrors = nil
	e.deferredTouched = nil
	e.invocationID, e.completion = req.invocationID, nil
	defer func() { result.Invocation = e.invocationID; e.invocationID, e.completion = "", nil }()
	e.surfacePreview = nil
	e.surfaceReserved = e.surfaces.pendingReservations(e.surfaceReserved)
	e.pruneResources()
	typed := req.invocation != nil && req.invocation.Completion != nil
	if typed != completerID(req.callback) {
		return Result{}
	}
	if typed && (req.invocation.Binding.Callback != req.callback || req.event != "" || req.resource != nil || req.command != nil || req.cleanup != "") {
		return Result{}
	}

	var deferred scheduledCall
	start := req.invocation
	if req.cleanup != "" {
		e.invocationID = ""
		if req.callback != "" || req.event != "" || req.resource != nil || req.command != nil || req.invocation != nil {
			return Result{}
		}
		deferred = e.scheduled[req.cleanup]
		if deferred.deferred.phase != deferredCleanup {
			return Result{}
		}
		e.invocations.mu.Lock()
		closed := e.invocations.closed
		e.invocations.mu.Unlock()
		e.discardCleanup(req.cleanup)
		if closed || !e.surfaces.OwnerValid(deferred.owner, deferred.deferred.lease) {
			return Result{}
		}
	} else if strings.HasPrefix(req.callback, "lua.schedule.") {
		var exists bool
		deferred, exists = e.scheduled[req.callback]
		if !exists {
			return Result{}
		}
		if deferred.deferred.phase != deferredNone {
			if deferred.deferred.phase != deferredQueued || req.event != "" || req.resource != nil || req.command != nil {
				return Result{}
			}
			e.invocationID = deferred.deferred.start.ID
			if !e.invocations.valid(e.invocationID) || !e.surfaces.OwnerValid(deferred.owner, deferred.deferred.lease) {
				return Result{}
			}
			start = &deferred.deferred.start
			if start.Completion != nil {
				_, invalidated, ok := e.invocations.completionQuery(start.ID)
				if invalidated {
					e.invocations.finish(start.ID, nil, errCompletionStale)
				}
				if invalidated || !ok {
					return Result{}
				}
			}
		}
		delete(e.scheduled, req.callback)
		if deferred.detached {
			e.invocationID = ""
		} else if deferred.invocation != "" {
			e.invocationID = deferred.invocation
		}
	}
	var resource resourceCallback
	if req.resource != nil {
		var exists bool
		resource, exists = e.resources[req.resource.ID]
		if !exists || !e.services.valid(*req.resource) || e.delivered[req.resource.ID] >= req.resource.Sequence {
			return Result{}
		}
		e.delivered[req.resource.ID] = req.resource.Sequence
		if resource.invocation != "" {
			e.invocationID = resource.invocation
		}
		if resource.function == nil {
			return Result{}
		}
	}
	if start != nil {
		e.invocationID = start.ID
	}
	if e.invocationID != "" && !e.invocations.valid(e.invocationID) {
		return Result{Err: errors.New("invocation is no longer active")}
	}
	if e.invocationID != "" {
		if query, invalidated, ok := e.invocations.completionQuery(e.invocationID); ok {
			if typed && invalidated {
				e.invocations.finish(e.invocationID, nil, errCompletionStale)
				return Result{}
			}
			e.completion = &query
		}
	}
	if e.invocationID != "" {
		ctx, cancel := context.WithCancel(parent)
		stop := context.AfterFunc(e.invocations.context(e.invocationID), cancel)
		defer stop()
		defer cancel()
		parent = ctx
	}
	before := e.captureRegistry()
	e.dirty = false
	defer func() {
		if result.Err != nil {
			if e.invocationID != "" {
				e.invocations.finish(e.invocationID, nil, result.Err)
			}
			disposal := e.restoreRegistry(before)
			if req.resource != nil {
				callback := e.resources[req.resource.ID]
				callback.function = nil
				e.resources[req.resource.ID] = callback
				result.Err = errors.Join(result.Err, e.services.failConsumer(req.resource.ID, resource.owner, result.Err))
			}
			result.Err = errors.Join(result.Err, e.disposeRegistry(disposal))
		}
	}()
	if call := req.command; call != nil && (!call.matchesCommand(e.manifest) || !e.surfaces.OwnerValid(call.Binding.Owner, call.Binding.Lease)) {
		return Result{Err: errors.New("command definition changed before callback dispatch")}
	}
	e.L.SetContext(parent)
	e.effects = nil
	e.syncOwnerBindings(req.config.Keymaps, "config")
	e.manifest.Config = req.config
	if err := json.Unmarshal(req.data, &e.snapshot); err != nil {
		return Result{Err: err}
	}
	if state, ok := e.snapshot.(map[string]any); ok {
		delete(state, "command")
		if deferred.detached || req.cleanup != "" {
			delete(state, "invocation")
		}
	}
	if req.command != nil && !req.command.matchesInput(e.snapshot) {
		return Result{Err: errors.New("command replay discarded after input changed")}
	}
	if req.event != "" {
		if req.event == "ready" && req.listeners == nil {
			e.readyStarted = true
		}
		if err := e.invokeObservers(parent, req.event, req.listeners); err != nil {
			return Result{Err: err}
		}
	} else {
		fn := e.functions[req.callback]
		owner := e.callbackOwners[req.callback]
		if deferred.function != nil {
			fn, owner = deferred.function, deferred.owner
		}
		if req.resource != nil {
			fn, owner = resource.function, resource.owner
		}
		if fn == nil {
			return Result{Err: errors.New("plugin callback no longer exists")}
		}
		ctx, cancel := context.WithTimeout(parent, callbackBudget)
		defer cancel()
		e.L.SetContext(ctx)
		e.owner = owner
		var argument lua.LValue
		if req.cleanup != "" {
			argument = lua.LString(deferred.deferred.reason)
		} else {
			var err error
			argument, err = e.callbackContext(req.resource)
			if err == nil {
				argument, err = e.invocationContext(argument, start)
			}
			if err != nil {
				return Result{Err: err}
			}
			argument = e.commandContext(argument, req.command)
		}
		if start != nil && start.Completion != nil {
			if err := e.settleCompletion(fn, argument, start.ID); err != nil {
				return Result{Err: err}
			}
		} else if err := e.L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true}, argument); err != nil {
			return Result{Err: err}
		}
	}
	e.owner = "config"
	if err := e.validateCommandEffects(); err != nil {
		return Result{Err: err}
	}
	if e.dirty {
		e.refreshManifest()
		e.judgeReady()
		if err := e.validateRegistry(); err != nil {
			return Result{Err: err}
		}
		for i := range e.effects {
			if e.effects[i].Config != nil {
				e.effects[i].Config.Keymaps = slices.Clone(e.manifest.Config.Keymaps)
			}
		}
		e.rollback = &before
		manifest := cloneManifest(e.manifest)
		return Result{Effects: e.effects, Manifest: &manifest}
	}
	return Result{Effects: e.effects}
}

// cancelWaiters releases queued and running callers without waiting for native Lua calls.
func (r *Runtime) cancelWaiters() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for reply := range r.waiting {
		reply.resolve(Result{Err: context.Canceled})
		delete(r.waiting, reply)
	}
}
