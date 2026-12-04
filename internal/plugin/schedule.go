package plugin

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

type scheduledCall struct {
	function   *lua.LFunction
	owner      string
	invocation string
	detached   bool
	deferred   deferredCall
}

type schedulerState struct {
	scheduled   map[string]scheduledCall
	startup     []string
	dispatcher  string
	generations map[string]uint8
}

// cloneScheduler preserves pending work when a callback or package setup is rejected.
func (e *engine) cloneScheduler() schedulerState {
	copy := schedulerState{
		scheduled: maps.Clone(e.scheduled), startup: slices.Clone(e.startup),
		dispatcher: e.dispatcher, generations: maps.Clone(e.generations),
	}
	for id, call := range copy.scheduled {
		call.deferred.start.Data = bytes.Clone(call.deferred.start.Data)
		copy.scheduled[id] = call
	}
	return copy
}

// installSchedule queues owned callbacks after the current host action batch finishes.
func (e *engine) installSchedule(api *lua.LTable) {
	e.scheduled = map[string]scheduledCall{}
	e.generations = map[string]uint8{}
	api.RawSetString("schedule", e.L.NewFunction(func(L *lua.LState) int {
		function := L.CheckFunction(1)
		detached := false
		if options := L.OptTable(2, nil); options != nil {
			if options.Metatable != lua.LNil {
				L.RaiseError("schedule options require a plain table")
			}
			options.ForEach(func(key, value lua.LValue) {
				name, named := key.(lua.LString)
				flag, boolean := value.(lua.LBool)
				if !named || name != "detached" || !boolean {
					L.RaiseError("schedule options require a boolean detached field")
				}
				detached = bool(flag)
			})
		}

		if e.closing {
			L.RaiseError("scheduling is disabled during teardown")
		}
		if len(e.scheduled) >= 128 {
			L.RaiseError("scheduled callback limit reached")
		}
		if e.setup && e.dispatcher == "" {
			if len(e.events["ready"]) >= 32 {
				L.RaiseError("ready observer limit reached")
			}
			owner := e.owner
			e.owner = "config"
			e.dispatcher = e.callback(L, L.NewFunction(func(L *lua.LState) int {
				for _, id := range e.startup {
					if _, ok := e.scheduled[id]; ok {
						e.emit(L, Effect{Name: "schedule.callback", Argument: id})
					}
				}
				e.startup = nil
				e.events["ready"] = slices.DeleteFunc(e.events["ready"], func(id string) bool { return id == e.dispatcher })
				e.dirty = true
				return 0
			}))
			e.owner = owner
			e.events["ready"] = append(e.events["ready"], e.dispatcher)
		}
		if e.setup && len(e.startup) >= 64 {
			L.RaiseError("startup schedule limit reached")
		}
		if !e.setup && e.effectCount("schedule.callback") >= 128 {
			L.RaiseError("plugin action batch exceeds its limit")
		}
		e.serial++
		id := fmt.Sprintf("lua.schedule.%d", e.serial)
		invocation := e.invocationID
		if detached {
			invocation = ""
		}
		e.scheduled[id] = scheduledCall{function: function, owner: e.owner, invocation: invocation, detached: detached}
		if e.setup {
			e.startup = append(e.startup, id)
		} else {
			e.emit(L, Effect{Name: "schedule.callback", Argument: id})
		}
		return 0
	}))
}

// DiscardScheduled releases abandoned action-chain work before the next VM callback.
func (r *Runtime) DiscardScheduled(ids []string) {
	r.mu.Lock()
	if r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	recorded := false
	for _, id := range ids {
		if strings.HasPrefix(id, "lua.schedule.") && len(id) <= 64 {
			r.discarded[id] = true
			recorded = true
		}
	}
	r.mu.Unlock()
	if recorded {
		select {
		case r.invocations.settled <- struct{}{}:
		default:
		}
	}
}

// discardScheduled applies host cancellations without sharing Lua values across goroutines.
func (r *Runtime) discardScheduled(e *engine) {
	r.mu.Lock()
	ids := r.discarded
	r.discarded = map[string]bool{}
	r.mu.Unlock()
	for id, callback := range e.scheduled {
		if callback.deferred.phase == deferredNone && callback.invocation != "" && !e.invocations.valid(callback.invocation) {
			ids[id] = true
		}
	}
	var pending []string
	for id := range ids {
		call := e.scheduled[id]
		if e.rollback != nil {
			prior := e.rollback.scheduled[id]
			if call.deferred.phase != deferredNone || prior.deferred.phase != deferredNone {
				pending = append(pending, id)
				continue
			}
		}
		if call.deferred.phase != deferredNone {
			if call.deferred.phase == deferredQueued {
				call.deferred.phase = deferredCanceling
				e.scheduled[id] = call
				e.effects = slices.DeleteFunc(e.effects, func(effect Effect) bool {
					return effect.Name == "schedule.callback" && effect.Argument == id
				})
				_ = e.invocations.finish(call.deferred.start.ID, nil, context.Canceled)
			}
			continue
		}
		delete(e.scheduled, id)
		if e.rollback != nil {
			delete(e.rollback.scheduled, id)
		}
	}
	if len(pending) > 0 {
		r.mu.Lock()
		for _, id := range pending {
			r.discarded[id] = true
		}
		r.mu.Unlock()
	}
}
