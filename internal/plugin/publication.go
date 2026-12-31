package plugin

import (
	"errors"
	"maps"
	"slices"

	"github.com/erdajt/wraith/internal/config"
	lua "github.com/yuin/gopher-lua"
)

type publicationDecision struct {
	revision uint64
	accepted bool
	done     chan struct{}
}

type registryState struct {
	moduleProviders []moduleProvider
	moduleSerial    uint64
	deferredTouched map[string]bool
	extensionState
	ownershipLayers
	schedulerState
	resourceState
	surfaceState
	manifest        Manifest
	functions       map[string]*lua.LFunction
	events          map[string][]string
	actions, loaded map[string]bool
	cleanup         []cleanupHook
	disposing       []cleanupHook
	effects         []Effect
	dirty           bool
	packages        map[string]packageRecord
	required        *declaration
}

// cloneManifest detaches nested configuration and registration values across runtime ownership.
// the tool catalog stays shared; it is never changed once built.
func cloneManifest(m Manifest) Manifest {
	m.Config = cloneConfig(m.Config)
	m.Providers, m.Resources, m.Events = slices.Clone(m.Providers), slices.Clone(m.Resources), slices.Clone(m.Events)
	m.Callbacks, m.Overridden, m.Diagnostics = slices.Clone(m.Callbacks), slices.Clone(m.Overridden), slices.Clone(m.Diagnostics)

	m.Listeners = maps.Clone(m.Listeners)
	for event, ids := range m.Listeners {
		m.Listeners[event] = slices.Clone(ids)
	}

	m.Tools = slices.Clone(m.Tools)
	for i := range m.Tools {
		m.Tools[i].Parameters = slices.Clone(m.Tools[i].Parameters)
	}

	m.PackageKeys, m.Themes = slices.Clone(m.PackageKeys), slices.Clone(m.Themes)
	m.Gates, m.Requests, m.Instructions = slices.Clone(m.Gates), slices.Clone(m.Requests), slices.Clone(m.Instructions)
	m.Settings = slices.Clone(m.Settings)
	for i := range m.Settings {
		m.Settings[i].Values = slices.Clone(m.Settings[i].Values)
	}
	if m.Standins != nil {
		p := *m.Standins
		m.Standins = &p
	}
	m.Hooks = slices.Clone(m.Hooks)
	for i := range m.Hooks {
		m.Hooks[i].Purposes = slices.Clone(m.Hooks[i].Purposes)
	}

	m.Commands = slices.Clone(m.Commands)
	for i := range m.Commands {
		command := &m.Commands[i]
		command.Aliases, command.Choices = slices.Clone(command.Aliases), slices.Clone(command.Choices)
	}

	m.CommandCatalog = slices.Clone(m.CommandCatalog)
	for i := range m.CommandCatalog {
		m.CommandCatalog[i].Choices = slices.Clone(m.CommandCatalog[i].Choices)
	}

	m.Surface = slices.Clone(m.Surface)
	for i := range m.Surface {
		m.Surface[i] = cloneSurfaceMutation(m.Surface[i])
	}
	return m
}

// cloneConfig detaches a configuration. values nested inside a provider's extra options stay shared; they are only
// read.
func cloneConfig(c config.Config) config.Config {
	c.Keymaps, c.Clipboard = slices.Clone(c.Keymaps), slices.Clone(c.Clipboard)
	c.Editor, c.Shell = slices.Clone(c.Editor), slices.Clone(c.Shell)
	c.Bindings, c.Keys, c.Themes = maps.Clone(c.Bindings), maps.Clone(c.Keys), maps.Clone(c.Themes)

	c.Packages = maps.Clone(c.Packages)
	for name, values := range c.Packages {
		c.Packages[name] = maps.Clone(values)
	}
	c.Providers = maps.Clone(c.Providers)
	for name, p := range c.Providers {
		p.Environment, p.Command = slices.Clone(p.Environment), slices.Clone(p.Command)
		p.Models, p.Thinking = slices.Clone(p.Models), slices.Clone(p.Thinking)
		p.ModelContexts, p.Headers, p.Extra = maps.Clone(p.ModelContexts), maps.Clone(p.Headers), maps.Clone(p.Extra)
		c.Providers[name] = p
	}
	return c
}

// captureRegistry preserves the committed host surface before evaluating a callback.
func (e *engine) captureRegistry() registryState {
	events := make(map[string][]string, len(e.events))
	for name, ids := range e.events {
		events[name] = slices.Clone(ids)
	}
	return registryState{
		moduleProviders: slices.Clone(e.moduleProviders),
		moduleSerial:    e.serial,
		deferredTouched: maps.Clone(e.deferredTouched),
		extensionState:  e.cloneExtensions(),
		ownershipLayers: e.cloneOwnership(), schedulerState: e.cloneScheduler(), resourceState: e.cloneResources(), surfaceState: e.cloneSurfaces(),
		manifest: cloneManifest(e.manifest), functions: maps.Clone(e.functions), events: events,
		actions: maps.Clone(e.actions), loaded: maps.Clone(e.loaded), packages: e.clonePackages(), required: e.required,
		cleanup: slices.Clone(e.cleanup), disposing: slices.Clone(e.disposing),
		effects: slices.Clone(e.effects), dirty: e.dirty,
	}
}

// restoreRegistry drops staged registrations without pretending to roll back arbitrary Lua state.
func (e *engine) restoreRegistry(s registryState) registryDisposal {
	retained := map[uint64]bool{}
	for _, hook := range append(slices.Clone(s.cleanup), s.disposing...) {
		retained[hook.id] = true
	}
	var discarded []cleanupHook
	for _, hook := range append(slices.Clone(e.cleanup), e.disposing...) {
		if !retained[hook.id] {
			discarded = append(discarded, hook)
		}
	}
	var abandoned []string
	for id := range e.resources {
		if _, kept := s.resources[id]; !kept {
			abandoned = append(abandoned, id)
		}
	}
	for _, id := range e.released {
		if _, kept := s.resources[id]; !kept && !slices.Contains(s.released, id) {
			abandoned = append(abandoned, id)
		}
	}
	e.services.discard(abandoned)
	e.restoreSurfaces(s.surfaceState)
	e.extensionState = s.extensionState
	e.resourceState = s.resourceState
	e.schedulerState = s.schedulerState
	e.deferredTouched = s.deferredTouched
	e.packages, e.required = s.packages, s.required
	e.moduleProviders = slices.Clone(s.moduleProviders)
	e.ownershipLayers = s.ownershipLayers
	e.manifest, e.functions, e.events = s.manifest, s.functions, s.events
	e.actions, e.loaded, e.cleanup = s.actions, s.loaded, s.cleanup
	e.disposing, e.effects, e.dirty = s.disposing, s.effects, s.dirty
	e.rollback = nil
	return registryDisposal{hooks: discarded, modules: e.takeModuleExecutions(func(execution moduleExecution) bool {
		return execution.serial > s.moduleSerial
	})}
}

// refreshManifest rebuilds event subscriptions after a successful structural change.
func (e *engine) refreshManifest() {
	e.pruneCallbacks()
	e.subscriptions()
}

// subscriptions writes the events that have listeners, and who listens to each, into the manifest.
// the table is built anew each time, so a manifest handed out earlier keeps what it said.
func (e *engine) subscriptions() {
	e.manifest.Events, e.manifest.Listeners = nil, map[string][]string{}
	for event, ids := range e.events {
		if len(ids) > 0 {
			e.manifest.Events = append(e.manifest.Events, event)
			e.manifest.Listeners[event] = slices.Clone(ids)
		}
	}
	slices.Sort(e.manifest.Events)
}

// Acknowledge accepts or rejects a pending registry without entering the callback queue.
func (r *Runtime) Acknowledge(revision uint64, accepted bool) error {
	r.mu.Lock()
	if err := r.ctx.Err(); err != nil {
		r.mu.Unlock()
		return err
	}
	if revision == 0 || revision != r.pendingRevision {
		r.mu.Unlock()
		return errors.New("plugin publication is stale or already acknowledged")
	}
	decision := publicationDecision{revision: revision, accepted: accepted, done: make(chan struct{})}
	select {
	case r.ack <- decision:
		r.pendingRevision = 0
		r.mu.Unlock()
	case <-r.ctx.Done():
		r.mu.Unlock()
		return r.ctx.Err()
	default:
		r.mu.Unlock()
		return errors.New("plugin publication acknowledgement is pending")
	}
	select {
	case <-decision.done:
		return nil
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
}

// publish waits for the host decision before dispatching another callback.
func (r *Runtime) publish(e *engine, revision uint64) bool {
	select {
	case <-r.ctx.Done():
		disposal := e.restoreRegistry(*e.rollback)
		r.reportCleanup(e.disposeRegistry(disposal))
		return false
	case decision := <-r.ack:
		if decision.revision != revision || !decision.accepted {
			disposal := e.restoreRegistry(*e.rollback)
			close(decision.done)
			r.reportCleanup(e.disposeRegistry(disposal))
			return true
		}
		e.rollback = nil
		e.services.discard(e.released)
		e.released = nil
		for _, owner := range e.surfaceReleased {
			e.surfaces.RevokeOwner(owner)
			e.invocations.revokeOwner(owner)
		}
		e.surfaceReleased = nil
		e.acceptDeferred()
		e.acceptExtensions()

		held := map[string]bool{}
		for _, call := range e.scheduled {
			if call.deferred.phase == deferredHeld || call.deferred.phase == deferredQueued {
				held[call.deferred.start.ID] = true
			}
		}

		accepted := cloneManifest(e.manifest)
		r.mu.Lock()
		stale := r.invocations.invalidateCompletions(accepted, held)
		r.manifest, r.revision = accepted, revision
		r.mu.Unlock()

		for _, id := range stale {
			_ = r.invocations.finish(id, nil, errCompletionStale)
		}

		hooks := e.disposing
		e.disposing = nil
		close(decision.done)
		r.reportCleanup(e.disposeRegistry(registryDisposal{hooks: hooks, modules: e.retiredModuleExecutions()}))
		return true
	}
}

// pruneCallbacks releases functions once no registration or pending effect can invoke them.
func (e *engine) pruneCallbacks() {
	retained := e.surfaces.callbackReferences()
	if e.surfacePreview != nil {
		for id := range e.surfacePreview.callbackReferences() {
			retained[id] = true
		}
	}
	for id := range retained {
		if slices.Contains(e.surfaceReleased, e.callbackOwners[id]) {
			delete(retained, id)
		}
	}
	private := e.invocations.references()
	e.retainOwnerCallbacks(retained, private)
	e.retainExtensionCallbacks(retained)
	for _, hook := range e.manifest.Hooks {
		retained[hook.Callback] = true
	}
	for _, asked := range e.manifest.asked() {
		private[asked.Callback] = true
	}
	if p := e.manifest.Standins; p != nil {
		private[p.Callback] = true
	}
	for _, command := range e.manifest.Commands {
		retained[command.Callback] = true
		if command.Complete != "" {
			private[command.Complete] = true
		}
	}
	for _, binding := range e.manifest.Config.Keymaps {
		retained[binding.Action] = true
	}
	for _, ids := range e.events {
		for _, id := range ids {
			retained[id] = true
		}
	}
	for _, effect := range e.effects {
		retained[effect.Name] = true
		if call, ok := effect.Data.(CommandCall); effect.Name == "command.execute" && ok && call.Binding.Kind == "plugin" {
			retained[call.Binding.Callback] = true
		}
	}
	for id := range e.acceptedExtensions {
		private[id] = true
	}
	e.manifest.Callbacks = nil
	for id := range e.functions {
		if retained[id] && !completerID(id) {
			e.manifest.Callbacks = append(e.manifest.Callbacks, id)
		} else if !private[id] {
			delete(e.functions, id)
			delete(e.callbackOwners, id)
		}
	}
	slices.Sort(e.manifest.Callbacks)
}
