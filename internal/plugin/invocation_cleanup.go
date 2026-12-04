package plugin

import (
	"errors"
	"strings"
)

// maintainDeferred reclaims accepted terminal work and issues cleanup once without entering Lua.
func (e *engine) maintainDeferred() {
	if e.rollback != nil {
		return
	}
	e.invocations.mu.Lock()
	closed := e.invocations.closed
	e.invocations.mu.Unlock()
	if closed {
		for id, call := range e.scheduled {
			if call.deferred.phase != deferredNone {
				delete(e.scheduled, id)
			}
		}
		clear(e.generations)
		return
	}

	for id, call := range e.scheduled {
		if call.deferred.phase == deferredNone {
			continue
		}
		owned := e.surfaces.OwnerValid(call.owner, call.deferred.lease)
		if call.deferred.phase == deferredCleanup {
			if !owned {
				e.discardCleanup(id)
			}
			continue
		}
		if !owned {
			_ = e.invocations.finish(call.deferred.start.ID, nil, errInvocationOwnerRetired)
			delete(e.scheduled, id)
			continue
		}
		live, reason := e.invocations.settlement(call.deferred.start.ID)
		if live {
			continue
		}
		if call.deferred.cleanup == nil {
			delete(e.scheduled, id)
			continue
		}

		cleanupID := "lua.cleanup." + strings.TrimPrefix(id, "lua.schedule.")
		if err := e.invocations.enqueueCleanup(cleanupID); err != nil {
			if !errors.Is(err, ErrQueueFull) {
				delete(e.scheduled, id)
			}
			continue
		}
		e.scheduled[cleanupID] = scheduledCall{
			function: call.deferred.cleanup, owner: call.owner,
			deferred: deferredCall{phase: deferredCleanup, lease: call.deferred.lease, reason: reason},
		}
		delete(e.scheduled, id)
	}
	for id := range e.generations {
		if live, _ := e.invocations.settlement(id); !live {
			delete(e.generations, id)
		}
	}
}

// discardCleanup consumes only an issued cleanup obligation and its pending scalar notice.
func (e *engine) discardCleanup(id string) {
	if e.scheduled[id].deferred.phase != deferredCleanup {
		return
	}
	delete(e.scheduled, id)
	e.invocations.removeCleanup(id)
}
