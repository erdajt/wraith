package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
)

// receiveInvocationNotice bounds delivery waits without depending on dispatcher scheduling.
func receiveInvocationNotice(t *testing.T, manager *invocationManager) InvocationStart {
	t.Helper()
	select {
	case start, ok := <-manager.starts:
		if !ok {
			t.Fatal("invocation notice channel closed before delivery")
		}
		return start
	case <-time.After(3 * time.Second):
		t.Fatal("invocation notice was not delivered")
		return InvocationStart{}
	}
}

// TestCleanupNoticeStartsItsDispatcherAndWakesMaintenance works without any ordinary invocation or host callback.
func TestCleanupNoticeStartsItsDispatcherAndWakesMaintenance(t *testing.T) {
	manager := newInvocationManager("delivery", func([]string) {})
	t.Cleanup(manager.close)
	id := "lua.cleanup.delivery.ffffffffffffffff"
	if err := manager.enqueueCleanup(id); err != nil {
		t.Fatal(err)
	}
	if len(manager.settled) != 0 {
		t.Fatal("enqueue signaled queue capacity before a notice was consumed")
	}

	start := receiveInvocationNotice(t, manager)
	if !reflect.DeepEqual(start, InvocationStart{ID: id, Delivery: InvocationCleanup}) {
		t.Fatalf("cleanup delivery carried more than its native identity: %+v", start)
	}
	select {
	case <-manager.settled:
	case <-time.After(3 * time.Second):
		t.Fatal("dequeue did not wake idle maintenance")
	}
	manager.mu.Lock()
	pending := len(manager.startQueue)
	manager.mu.Unlock()
	if pending != 0 {
		t.Fatal("delivery wake occurred before queue capacity was released")
	}

	start.ID = "forged"
	start.Delivery = InvocationCallback
	if err := manager.enqueueCleanup(id); err != nil {
		t.Fatal(err)
	}
	if got := receiveInvocationNotice(t, manager); got.ID != id || got.Delivery != InvocationCleanup {
		t.Fatalf("received value mutated a subsequent native notice: %+v", got)
	}
}

// TestInvocationNoticesKeepOrdinaryClaimsDetached preserves callback delivery beside scalar cleanup.
func TestInvocationNoticesKeepOrdinaryClaimsDetached(t *testing.T) {
	manager := newInvocationManager("delivery", func([]string) {})
	t.Cleanup(manager.close)
	request := InvocationRequest{Binding: InvocationBinding{Owner: "provider", Callback: "callback"}, Data: json.RawMessage(`{"input":"original"}`)}
	call, err := manager.begin(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.enqueueCleanup("lua.cleanup.delivery.1"); err != nil {
		t.Fatal(err)
	}

	start := receiveInvocationNotice(t, manager)
	if start.Delivery != InvocationCallback || start.ID != call.ID || start.Binding != request.Binding || string(start.Data) != string(request.Data) {
		t.Fatalf("ordinary start changed its dispatch contract: %+v", start)
	}
	start.Data[0] = '!'
	start.Binding.Owner = "forged"
	claimed, err := manager.claim(call.ID)
	if err != nil || claimed.Binding != request.Binding || string(claimed.Data) != string(request.Data) {
		t.Fatalf("delivered value changed retained callback authority: %+v %v", claimed, err)
	}
	call.Close()
	if cleanup := receiveInvocationNotice(t, manager); cleanup.ID != "lua.cleanup.delivery.1" || cleanup.Delivery != InvocationCleanup {
		t.Fatalf("closing original request removed another delivery: %+v", cleanup)
	}
}

// TestInvocationNoticeRemovalMatchesDeliveryRole preserves real notices when the requested role differs.
func TestInvocationNoticeRemovalMatchesDeliveryRole(t *testing.T) {
	for _, test := range []struct {
		name string
		role InvocationDelivery
	}{
		{"callback", InvocationCallback},
		{"cleanup", InvocationCleanup},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager := newInvocationManager("delivery", func([]string) {})
			t.Cleanup(manager.close)
			call, err := manager.begin(t.Context(), InvocationRequest{})
			if err != nil {
				t.Fatal(err)
			}
			id := "lua.cleanup.delivery.1"
			for _, token := range []string{id, "lua.cleanup.delivery.2"} {
				if err := manager.enqueueCleanup(token); err != nil {
					t.Fatal(err)
				}
			}
			manager.mu.Lock()
			before := slices.Clone(manager.startQueue)
			manager.mu.Unlock()

			manager.removeCleanup(call.ID)
			manager.mu.Lock()
			manager.removeStart(id, InvocationCallback)
			unchanged := reflect.DeepEqual(manager.startQueue, before)
			manager.mu.Unlock()
			if !unchanged || len(manager.settled) != 0 {
				t.Fatal("wrong-role removal changed queue capacity")
			}

			want := []InvocationStart{before[0], before[2]}
			if test.role == InvocationCleanup {
				manager.removeCleanup(id)
			} else {
				manager.mu.Lock()
				manager.removeStart(call.ID, InvocationCallback)
				manager.mu.Unlock()
				want[0] = before[1]
			}
			manager.mu.Lock()
			matched := reflect.DeepEqual(manager.startQueue, want)
			manager.mu.Unlock()
			if !matched {
				t.Fatal("role-specific removal changed neighboring scalar notices")
			}
			if test.role == InvocationCleanup && len(manager.settled) != 1 {
				t.Fatal("cleanup removal did not wake capacity maintenance")
			}
		})
	}
}

// TestCleanupNoticeCloseDropsQueuedValues rejects further admission and closes its independent dispatcher.
func TestCleanupNoticeCloseDropsQueuedValues(t *testing.T) {
	manager := newInvocationManager("delivery", func([]string) {})
	t.Cleanup(manager.close)
	if err := manager.enqueueCleanup("lua.cleanup.delivery.1"); err != nil {
		t.Fatal(err)
	}
	manager.close()
	manager.close()
	if err := manager.enqueueCleanup("lua.cleanup.delivery.2"); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed manager accepted cleanup: %v", err)
	}
	manager.mu.Lock()
	pending := len(manager.startQueue)
	manager.mu.Unlock()
	if pending != 0 {
		t.Fatal("closed manager retained pending cleanup values")
	}

	deadline := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-manager.starts:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("cleanup-only dispatcher did not close")
		}
	}
}
