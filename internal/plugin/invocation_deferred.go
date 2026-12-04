package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	lua "github.com/yuin/gopher-lua"
)

type deferredPhase uint8

const (
	deferredNone deferredPhase = iota
	deferredHeld
	deferredQueued
	deferredCanceling
	deferredCleanup
)

type deferredCall struct {
	phase   deferredPhase
	start   InvocationStart
	lease   string
	cleanup *lua.LFunction
	reason  string
}

// guardDeferred preserves callback restrictions even when native functions were captured earlier.
func (e *engine) guardDeferred(operation string) error {
	e.guardModuleMetadata(e.L, operation)
	if e.pureHook {
		e.hookViolation = errors.New("deferred invocations are unavailable during pure hooks")
		return e.hookViolation
	}
	if e.setup || e.closing {
		return errors.New("deferred invocations are unavailable during bootstrap and teardown")
	}
	return nil
}

// stageDeferred retains one original request under its continuation creator's lifetime.
func (e *engine) stageDeferred(id string, function, cleanup *lua.LFunction) (string, error) {
	if err := e.guardDeferred("wraith.invocation.defer"); err != nil {
		return "", err
	}
	if id == "" || id != e.invocationID || function == nil {
		return "", errors.New("defer requires the current invocation and a callback")
	}
	start, err := e.invocations.capture(id)
	if err != nil {
		return "", err
	}
	if len(e.scheduled) >= 128 || e.generations[id] >= 8 || e.serial == math.MaxUint64 {
		return "", errors.New("deferred invocation capacity or generation limit reached")
	}
	for _, call := range e.scheduled {
		if call.deferred.start.ID == id && call.deferred.phase != deferredNone && call.deferred.phase != deferredCleanup {
			return "", errors.New("invocation already has a deferred continuation")
		}
	}

	lease := e.surfaceLease()
	e.serial++
	handle := fmt.Sprintf("lua.schedule.%s.%x", e.invocations.prefix, e.serial)
	e.scheduled[handle] = scheduledCall{
		function: function, owner: e.owner, invocation: id,
		deferred: deferredCall{phase: deferredHeld, start: start, lease: lease, cleanup: cleanup},
	}
	e.generations[id]++
	if e.deferredTouched == nil {
		e.deferredTouched = map[string]bool{}
	}
	e.deferredTouched[id] = true
	e.dirty = true
	return handle, nil
}

// resumeDeferred stages a receipt under the producing callback without replacing its authority.
func (e *engine) resumeDeferred(handle string) (bool, error) {
	if err := e.guardDeferred("wraith.invocation.resume"); err != nil {
		return false, err
	}
	call, ok := e.scheduled[handle]
	if !ok || call.deferred.phase == deferredNone || call.deferred.phase == deferredCleanup || !e.invocations.valid(call.deferred.start.ID) {
		return false, nil
	}
	if call.owner != e.owner || !e.surfaces.OwnerValid(call.owner, call.deferred.lease) {
		return false, errors.New("deferred continuation belongs to another or retired owner")
	}
	if call.deferred.phase != deferredHeld {
		return false, nil
	}

	e.emit(e.L, Effect{Name: "schedule.callback", Argument: handle})
	call.deferred.phase = deferredQueued
	e.scheduled[handle] = call
	if e.deferredTouched == nil {
		e.deferredTouched = map[string]bool{}
	}
	e.deferredTouched[call.deferred.start.ID] = true
	e.dirty = true
	return true, nil
}

// cancelDeferred stages cancellation without settling native authority before publication.
func (e *engine) cancelDeferred(handle string) (bool, error) {
	if err := e.guardDeferred("wraith.invocation.cancel_deferred"); err != nil {
		return false, err
	}
	call, ok := e.scheduled[handle]
	if !ok || call.deferred.phase == deferredNone || call.deferred.phase == deferredCleanup || !e.invocations.valid(call.deferred.start.ID) {
		return false, nil
	}
	if call.owner != e.owner || !e.surfaces.OwnerValid(call.owner, call.deferred.lease) {
		return false, errors.New("deferred continuation belongs to another or retired owner")
	}
	if call.deferred.phase != deferredHeld && call.deferred.phase != deferredQueued {
		return false, nil
	}

	call.deferred.phase = deferredCanceling
	e.scheduled[handle] = call
	e.effects = slices.DeleteFunc(e.effects, func(effect Effect) bool {
		return effect.Name == "schedule.callback" && effect.Argument == handle
	})
	if e.deferredTouched == nil {
		e.deferredTouched = map[string]bool{}
	}
	e.deferredTouched[call.deferred.start.ID] = true
	e.dirty = true
	return true, nil
}

// validateDeferredEffects keeps one transaction from both retaining and terminating the same request.
func (e *engine) validateDeferredEffects() error {
	for _, effect := range e.effects {
		if reply, ok := effect.Data.(InvocationEffect); effect.Name == "invocation.reply" && ok && e.deferredTouched[reply.ID] && (reply.Kind == "finish" || reply.Kind == "fail") {
			return errors.New("terminal invocation reply conflicts with a deferred transition")
		}
	}
	return nil
}

// acceptDeferred settles staged cancellations only after their registry transaction is accepted.
func (e *engine) acceptDeferred() {
	for _, call := range e.scheduled {
		if call.deferred.phase == deferredCanceling {
			_ = e.invocations.finish(call.deferred.start.ID, nil, context.Canceled)
		}
	}
}
