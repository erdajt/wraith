package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/erdajt/wraith/internal/variables"
)

// newInvocationManager separates host waits from the Lua actor and managed worker budget.
func newInvocationManager(prefix string, cancelChildren func([]string)) *invocationManager {
	m := &invocationManager{prefix: prefix, records: map[string]*invocationRecord{}, starts: make(chan InvocationStart), startWake: make(chan struct{}, 1), settled: make(chan struct{}, 1), stopped: make(chan struct{}), cancelChildren: cancelChildren}
	return m
}

// begin reserves a bounded handle before making its callback visible to the host.
func (m *invocationManager) begin(parent context.Context, request InvocationRequest) (*Invocation, error) {
	var data json.RawMessage
	var err error
	timeout := request.Timeout
	if request.Binding.Kind == "completion" {
		if request.Completion == nil || len(request.Data) != 0 || timeout != 0 && timeout != 30*time.Second {
			return nil, errors.New("completion requires native query data and a 30 second deadline")
		}
		completion := *request.Completion
		if err := completion.Validate(); err != nil {
			return nil, err
		}
		binding := completion.Binding
		if request.Binding != (InvocationBinding{"completion", binding.Name, "complete", binding.Owner, binding.Lease, completion.Callback, 0}) {
			return nil, errors.New("completion invocation binding does not match its query")
		}
		request.Completion = &completion
		data, err = json.Marshal(completion.Query)
		timeout = 30 * time.Second
	} else {
		if request.Completion != nil {
			return nil, errors.New("completion query requires a completion invocation")
		}
		data, err = invocationPayload(request.Data)
	}
	if err != nil {
		return nil, err
	}
	gate := request.Binding.Kind == "gate"
	if gate && timeout != 0 {
		return nil, errors.New("a gate has no deadline: it may wait for the user")
	}
	if timeout == 0 {
		timeout = 10 * time.Minute
		if request.Binding.Method == "models" || request.Binding.Method == "show" {
			timeout = 30 * time.Second
		}
	}
	if timeout < time.Millisecond || timeout > 24*time.Hour {
		return nil, errors.New("invocation timeout must be between 1 ms and 24 hours")
	}
	limited := func() (context.Context, context.CancelFunc) { return context.WithTimeout(parent, timeout) }
	if gate {
		limited = func() (context.Context, context.CancelFunc) { return context.WithCancel(parent) }
	}
	ctx, cancel := limited()
	m.mu.Lock()
	active, retained := 0, 0
	for _, record := range m.records {
		if record.binding.Kind == "gate" {
			continue
		}
		retained++
		if record.terminal == nil && record.context.Err() == nil {
			active++
		}
	}
	if m.closed || ctx.Err() != nil || !gate && (active >= 32 || retained >= 128) || len(m.startQueue) >= 160 {
		m.mu.Unlock()
		cancel()
		return nil, errors.New("invocation runtime is closed, canceled or at capacity")
	}
	m.serial++
	id := fmt.Sprintf("%s.invocation.%d", m.prefix, m.serial)
	record := &invocationRecord{context: ctx, binding: request.Binding, data: data, completion: request.Completion, values: request.Values, cancel: cancel, wake: make(chan struct{}, 1), children: map[string]bool{}}
	m.records[id] = record
	m.startQueue = append(m.startQueue, cloneInvocationStart(InvocationStart{ID: id, Binding: request.Binding, Data: data, Completion: request.Completion}))
	m.dispatchOnce.Do(func() { go m.dispatchStarts() })
	select {
	case m.startWake <- struct{}{}:
	default:
	}

	record.stop = context.AfterFunc(ctx, func() { m.finish(id, nil, ctx.Err()) })
	m.mu.Unlock()
	return &Invocation{ID: id, manager: m}, nil
}

// valid accepts live operations only; terminal handles remain readable but cannot emit effects.
func (m *invocationManager) valid(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	record := m.records[id]
	return !m.closed && record != nil && record.terminal == nil && record.context.Err() == nil
}

// valuesOf returns the private values an invocation works with, or nothing when it is for no conversation.
func (m *invocationManager) valuesOf(id string) *variables.Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if record := m.records[id]; record != nil {
		return record.values
	}
	return nil
}

// attach includes reservations in cancellation even before host activation.
func (m *invocationManager) attach(id, child string) error {
	m.mu.Lock()
	record := m.records[id]
	if record == nil || record.terminal != nil || record.context.Err() != nil || m.closed {
		m.mu.Unlock()
		m.cancelChildren([]string{child})
		return errors.New("invocation is no longer active")
	}
	record.children[child] = true
	m.mu.Unlock()
	return nil
}

// discard removes retained data and cancels children without waiting for Lua cleanup.
func (m *invocationManager) discard(id string) {
	m.mu.Lock()
	record := m.records[id]
	if record == nil {
		m.mu.Unlock()
		return
	}
	delete(m.records, id)
	m.removeStart(id, InvocationCallback)
	children := slices.Collect(maps.Keys(record.children))
	record.queue = nil
	record.bytes = 0
	record.cancel()
	record.stop()
	select {
	case record.wake <- struct{}{}:
	default:
	}
	m.mu.Unlock()
	select {
	case m.settled <- struct{}{}:
	default:
	}
	m.cancelChildren(children)
}

// Close ends consumption and releases the invocation, including a queued unstarted callback.
func (i *Invocation) Close() { i.manager.discard(i.ID) }

// close invalidates every handle independently of the VM owner.
func (m *invocationManager) close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.startQueue = nil
	close(m.stopped)
	m.dispatchOnce.Do(func() { close(m.starts) })
	ids := make([]string, 0, len(m.records))
	for id := range m.records {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	select {
	case m.settled <- struct{}{}:
	default:
	}
	for _, id := range ids {
		m.discard(id)
	}
}

// removeStart releases pending notices without sharing queue ownership with receivers.
func (m *invocationManager) removeStart(id string, delivery InvocationDelivery) {
	m.startQueue = slices.DeleteFunc(m.startQueue, func(start InvocationStart) bool { return start.ID == id && start.Delivery == delivery })
	select {
	case m.startWake <- struct{}{}:
	default:
	}
}

// dispatchStarts serializes notices while cancellation can remove unclaimed queue entries.
func (m *invocationManager) dispatchStarts() {
	defer close(m.starts)
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return
		}
		var start InvocationStart
		if len(m.startQueue) > 0 {
			start = m.startQueue[0]
		}
		m.mu.Unlock()
		if start.ID == "" {
			select {
			case <-m.stopped:
				return
			case <-m.startWake:
				continue
			}
		}
		select {
		case <-m.stopped:
			return
		case <-m.startWake:
			continue
		case m.starts <- start:
			m.mu.Lock()
			removed := len(m.startQueue) > 0 && m.startQueue[0].ID == start.ID && m.startQueue[0].Delivery == start.Delivery
			if removed {
				m.startQueue[0] = InvocationStart{}
				m.startQueue = m.startQueue[1:]
			}
			m.mu.Unlock()
			if removed {
				select {
				case m.settled <- struct{}{}:
				default:
				}
			}
		}
	}
}
