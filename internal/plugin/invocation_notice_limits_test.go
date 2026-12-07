package plugin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestCleanupNoticeTokensRequireCanonicalRuntimeIdentity rejects ambiguous or foreign delivery names.
func TestCleanupNoticeTokensRequireCanonicalRuntimeIdentity(t *testing.T) {
	for _, width := range []int{32, 33} {
		manager := newInvocationManager(strings.Repeat("f", width), func([]string) {})
		t.Cleanup(manager.close)
		id := "lua.cleanup." + manager.prefix + ".ffffffffffffffff"
		if got := manager.validCleanupID(id); got != (width == 32) {
			t.Fatalf("cleanup token width %d accepted=%t", len(id), got)
		}
	}

	manager := newInvocationManager("abc123", func([]string) {})
	t.Cleanup(manager.close)
	for _, suffix := range []string{"1", "a", "ffffffffffffffff"} {
		if !manager.validCleanupID("lua.cleanup.abc123." + suffix) {
			t.Fatalf("rejected canonical cleanup serial %q", suffix)
		}
	}
	for _, id := range []string{
		"", "lua.cleanup.abc123.", "lua.cleanup.abc123.0", "lua.cleanup.abc123.01",
		"lua.cleanup.abc123.A", "lua.cleanup.abc123.-1", "lua.cleanup.abc123.+1",
		"lua.cleanup.abc123.10000000000000000", "lua.cleanup.abc123.1.extra",
		"lua.cleanup.other.1", "lua.schedule.abc123.1", "lua.cleanup.abc123.1\x00",
	} {
		if manager.validCleanupID(id) {
			t.Fatalf("accepted malformed cleanup token %q", id)
		}
		if err := manager.enqueueCleanup(id); err == nil {
			t.Fatalf("queued malformed cleanup token %q", id)
		}
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.startQueue) != 0 || len(manager.records) != 0 || manager.serial != 0 {
		t.Fatal("invalid cleanup tokens allocated native state")
	}
}

// TestCleanupNoticeCapacityKeepsQueuedDuplicatesIdempotent preserves both independent queue limits.
func TestCleanupNoticeCapacityKeepsQueuedDuplicatesIdempotent(t *testing.T) {
	for _, ordinary := range []int{0, 33} {
		t.Run(fmt.Sprintf("ordinary_%d", ordinary), func(t *testing.T) {
			manager := newInvocationManager("limits", func([]string) {})
			t.Cleanup(manager.close)
			for range ordinary {
				call, err := manager.begin(t.Context(), InvocationRequest{})
				if err != nil {
					t.Fatal(err)
				}
				manager.mu.Lock()
				record := manager.records[call.ID]
				stopped := record.stop()
				manager.mu.Unlock()
				if !stopped {
					t.Fatal("completion callback ran before cancellation was staged")
				}
				record.cancel()
			}
			cleanup := 128
			if ordinary > 0 {
				cleanup = 127
			}
			for serial := 1; serial <= cleanup; serial++ {
				if err := manager.enqueueCleanup(fmt.Sprintf("lua.cleanup.limits.%x", serial)); err != nil {
					t.Fatal(err)
				}
			}

			manager.mu.Lock()
			before := slices.Clone(manager.startQueue)
			manager.mu.Unlock()
			if err := manager.enqueueCleanup("lua.cleanup.limits.1"); err != nil {
				t.Fatalf("duplicate at capacity was refused: %v", err)
			}
			if err := manager.enqueueCleanup("lua.cleanup.limits.81"); !errors.Is(err, ErrQueueFull) {
				t.Fatalf("overflow error = %v, want queue full", err)
			}
			manager.mu.Lock()
			unchanged := reflect.DeepEqual(before, manager.startQueue)
			manager.mu.Unlock()
			if !unchanged {
				t.Fatal("duplicate or overflow changed queued notices")
			}

			manager.removeCleanup("lua.cleanup.limits.1")
			if err := manager.enqueueCleanup("lua.cleanup.limits.81"); err != nil {
				t.Fatalf("removed cleanup did not release capacity: %v", err)
			}
		})
	}
}

// TestInvocationBeginRespectsPendingCleanupCapacity counts canceled starts until their notices are removed.
func TestInvocationBeginRespectsPendingCleanupCapacity(t *testing.T) {
	manager := newInvocationManager("limits", func([]string) {})
	t.Cleanup(manager.close)
	for serial := 1; serial <= 128; serial++ {
		if err := manager.enqueueCleanup(fmt.Sprintf("lua.cleanup.limits.%x", serial)); err != nil {
			t.Fatal(err)
		}
	}
	var stale *Invocation
	for range 32 {
		call, err := manager.begin(t.Context(), InvocationRequest{})
		if err != nil {
			t.Fatal(err)
		}
		stale = call
	}
	manager.mu.Lock()
	record := manager.records[stale.ID]
	stopped := record.stop()
	before := slices.Clone(manager.startQueue)
	serial, retained := manager.serial, len(manager.records)
	manager.mu.Unlock()
	if !stopped {
		t.Fatal("completion callback ran before the pending-start boundary was arranged")
	}
	record.cancel()

	call, err := manager.begin(context.Background(), InvocationRequest{})
	if err == nil || call != nil {
		t.Fatalf("ordinary start exceeded total capacity: %+v %v", call, err)
	}
	manager.mu.Lock()
	unchanged := manager.serial == serial && len(manager.records) == retained && reflect.DeepEqual(before, manager.startQueue)
	manager.mu.Unlock()
	if !unchanged {
		t.Fatal("refused start allocated a serial, record or notice")
	}

	stale.Close()
	if _, err := manager.begin(t.Context(), InvocationRequest{}); err != nil {
		t.Fatalf("removing stale notice did not restore ordinary admission: %v", err)
	}
}
