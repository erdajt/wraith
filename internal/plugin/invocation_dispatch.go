package plugin

import (
	"context"
	"errors"
	"slices"

	"github.com/erdajt/wraith/internal/config"
)

var errInvocationOwnerRetired = errors.New("its package was unloaded before it answered")

// BeginInvocation binds new work to an accepted provider, tool, gate, request hook or command completer.
func (r *Runtime) BeginInvocation(ctx context.Context, request InvocationRequest) (*Invocation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	binding := request.Binding
	matched := false
	if binding.Kind == "provider" {
		for _, provider := range r.manifest.Providers {
			callback := map[string]string{"models": provider.Models, "show": provider.Show, "chat": provider.Chat}[binding.Method]
			matched = matched || callback != "" && binding == (InvocationBinding{"provider", provider.Name, binding.Method, provider.Owner, provider.Lease, callback, provider.Revision})
		}
	} else if binding.Kind == "tool" {
		for _, tool := range r.manifest.Tools {
			matched = matched || binding == tool.Binding("run") || tool.Prepare != "" && binding == tool.Binding("prepare")
		}
	} else if binding.Kind == "gate" || binding.Kind == "request" {
		matched = slices.ContainsFunc(r.manifest.asked(), func(asked AskedDefinition) bool { return binding == asked.Binding() })
	} else if binding.Kind == "standins" {
		matched = r.manifest.Standins != nil && binding == r.manifest.Standins.Binding()
	} else if binding.Kind == "completion" && request.Completion != nil {
		matched = request.Completion.matchesCommand(r.manifest)
	}
	if !matched || r.ctx.Err() != nil || !r.surfaces.OwnerValid(binding.Owner, binding.Lease) {
		return nil, errors.New("invocation binding is stale or unavailable")
	}
	return r.invocations.begin(ctx, request)
}

// InvocationStarts exposes detached dispatch notices without entering the Lua actor.
func (r *Runtime) InvocationStarts() <-chan InvocationStart { return r.invocations.starts }

// InvocationValid rejects effects after completion, cancellation or owner retirement.
func (r *Runtime) InvocationValid(id string) bool { return r.invocations.valid(id) }

// CompletionValid preserves current terminal diagnostics without granting execution authority.
func (r *Runtime) CompletionValid(id string, expected CommandCompletion) bool {
	if expected.Validate() != nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil || !expected.matchesCommand(r.manifest) || !r.surfaces.OwnerValid(expected.Binding.Owner, expected.Binding.Lease) {
		return false
	}
	r.invocations.mu.Lock()
	defer r.invocations.mu.Unlock()
	record := r.invocations.records[id]
	return !r.invocations.closed && record != nil && record.completion != nil && !record.completionInvalidated &&
		*record.completion == expected && (record.terminal != nil || record.context.Err() == nil)
}

// SubmitInvocation claims a start once and supplies the current host workspace state.
func (r *Runtime) SubmitInvocation(start InvocationStart, snapshot any, c config.Config) (<-chan Result, error) {
	if start.Delivery == InvocationCleanup {
		if !r.invocations.validCleanupID(start.ID) {
			return nil, errors.New("invalid cleanup notice")
		}
		return r.submit("", "", snapshot, c, dispatchOptions{cleanup: start.ID})
	}
	if start.Delivery != InvocationCallback {
		return nil, errors.New("invalid invocation delivery")
	}
	claimed, err := r.invocations.claim(start.ID)
	if err != nil {
		return nil, err
	}
	reply, err := r.submit(claimed.Binding.Callback, "", snapshot, c, dispatchOptions{invocation: &claimed, invocationID: claimed.ID})
	if err != nil {
		r.invocations.mu.Lock()
		if record := r.invocations.records[start.ID]; record != nil {
			record.started = false
		}
		r.invocations.mu.Unlock()
	}
	return reply, err
}

// DiscardInvocationCleanup releases an issued obligation through the actor without a result waiter.
func (r *Runtime) DiscardInvocationCleanup(start InvocationStart) error {
	if start.Delivery != InvocationCleanup || !r.invocations.validCleanupID(start.ID) {
		return errors.New("invalid cleanup notice")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	select {
	case r.queue <- request{cleanupDiscard: start.ID}:
		return nil
	default:
		return ErrQueueFull
	}
}

// InvocationStart returns the original request of an invocation that is still open.
func (r *Runtime) InvocationStart(id string) (InvocationStart, error) {
	return r.invocations.capture(id)
}

// CommitInvocation delivers an ordered reply after preceding host effects succeed.
func (r *Runtime) CommitInvocation(effect InvocationEffect) error {
	return r.invocations.commit(effect)
}

// AbortInvocation settles a failed host chain and cancels its managed children.
func (r *Runtime) AbortInvocation(id string, err error) {
	if err == nil {
		err = context.Canceled
	}
	r.invocations.finish(id, nil, err)
}

// claim uses retained input rather than trusting a mutable dispatch notification.
func (m *invocationManager) claim(id string) (InvocationStart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record := m.records[id]
	if m.closed || record == nil || record.started || record.terminal != nil || record.context.Err() != nil {
		return InvocationStart{}, errors.New("invocation is canceled or already dispatched")
	}
	record.started = true
	return cloneInvocationStart(InvocationStart{ID: id, Binding: record.binding, Data: record.data, Completion: record.completion}), nil
}

// references retains frozen callbacks while their accepted invocations can still start.
func (m *invocationManager) references() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	retained := map[string]bool{}
	for _, record := range m.records {
		if record.terminal == nil && record.context.Err() == nil {
			retained[record.binding.Callback] = true
		}
	}
	return retained
}

// revokeOwner ends bound work before arbitrary package teardown can block.
func (m *invocationManager) revokeOwner(owner string) {
	m.mu.Lock()
	var ids []string
	for id, record := range m.records {
		if record.binding.Owner == owner {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.finish(id, nil, errInvocationOwnerRetired)
	}
}

// SubmitWithinInvocation preserves cancellation across explicitly nested host callbacks.
func (r *Runtime) SubmitWithinInvocation(id, callback, event string, snapshot any, c config.Config) (<-chan Result, error) {
	if !r.InvocationValid(id) {
		return nil, errors.New("invocation is no longer active")
	}
	return r.submit(callback, event, snapshot, c, dispatchOptions{invocationID: id})
}

// context provides a cancellation source without exposing mutable invocation records.
func (m *invocationManager) context(id string) context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if record := m.records[id]; record != nil {
		return record.context
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// capture detaches original request data without consuming its initial dispatch claim.
func (m *invocationManager) capture(id string) (InvocationStart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record := m.records[id]
	if m.closed || record == nil || record.terminal != nil || record.context.Err() != nil {
		return InvocationStart{}, errors.New("invocation is no longer active")
	}
	return cloneInvocationStart(InvocationStart{ID: id, Binding: record.binding, Data: record.data, Completion: record.completion}), nil
}

// settlement reports bounded native outcomes without retaining errors after a handle is released.
func (m *invocationManager) settlement(id string) (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record := m.records[id]
	if m.closed || record == nil {
		return false, "released"
	}
	if record.terminal != nil {
		return false, record.reason
	}
	if err := record.context.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return false, "expired"
		}
		return false, "canceled"
	}
	return true, ""
}
