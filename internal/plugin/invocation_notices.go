package plugin

import (
	"context"
	"errors"
	"strings"
)

// validCleanupID limits cleanup tokens to one runtime and canonical nonzero hexadecimal serials.
func (m *invocationManager) validCleanupID(id string) bool {
	serial, ok := strings.CutPrefix(id, "lua.cleanup."+m.prefix+".")
	if !ok || len(id) > 61 || len(serial) == 0 || len(serial) > 16 || serial[0] == '0' {
		return false
	}
	for _, digit := range serial {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return false
		}
	}
	return true
}

// enqueueCleanup publishes one scalar notice while the actor retains its function and lifetime.
func (m *invocationManager) enqueueCleanup(id string) error {
	if !m.validCleanupID(id) {
		return errors.New("cleanup token is invalid or belongs to another runtime")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return context.Canceled
	}
	cleanup := 0
	for _, start := range m.startQueue {
		if start.Delivery == InvocationCleanup {
			if start.ID == id {
				return nil
			}
			cleanup++
		}
	}
	if cleanup >= 128 || len(m.startQueue) >= 160 {
		return ErrQueueFull
	}

	m.startQueue = append(m.startQueue, InvocationStart{ID: id, Delivery: InvocationCleanup})
	m.dispatchOnce.Do(func() { go m.dispatchStarts() })
	select {
	case m.startWake <- struct{}{}:
	default:
	}
	return nil
}

// removeCleanup releases pending cleanup capacity without retracting a notice already delivered.
func (m *invocationManager) removeCleanup(id string) {
	m.mu.Lock()
	before := len(m.startQueue)
	m.removeStart(id, InvocationCleanup)
	removed := len(m.startQueue) != before
	m.mu.Unlock()
	if removed {
		select {
		case m.settled <- struct{}{}:
		default:
		}
	}
}
