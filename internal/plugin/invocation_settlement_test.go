package plugin

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestInvocationSettlementWakesIdleMaintenance covers every terminal path without another host request.
func TestInvocationSettlementWakesIdleMaintenance(t *testing.T) {
	for _, path := range []string{"finish", "failure", "cancel", "deadline", "release", "close"} {
		t.Run(path, func(t *testing.T) {
			manager := newInvocationManager("wake", func([]string) {})
			t.Cleanup(manager.close)
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			request := InvocationRequest{}
			if path == "deadline" {
				request.Timeout = 100 * time.Millisecond
			}
			call, err := manager.begin(parent, request)
			if err != nil {
				t.Fatal(err)
			}
			switch path {
			case "finish":
				err = manager.finish(call.ID, nil, nil)
			case "failure":
				err = manager.finish(call.ID, nil, errors.New("failed"))
			case "cancel":
				cancel()
			case "release":
				call.Close()
			case "close":
				manager.close()
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-manager.settled:
				if manager.valid(call.ID) {
					t.Fatal("maintenance woke before request settlement")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("settlement did not wake idle maintenance")
			}
		})
	}
}

// TestInvocationSettlementCoalescesWithoutLosingLaterWork bounds wake storage and ignores no-op transitions.
func TestInvocationSettlementCoalescesWithoutLosingLaterWork(t *testing.T) {
	manager := newInvocationManager("wake", func([]string) {})
	t.Cleanup(manager.close)
	var calls []*Invocation
	for range 16 {
		call, err := manager.begin(t.Context(), InvocationRequest{})
		if err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	if len(manager.settled) != 0 {
		t.Fatal("admission woke terminal maintenance")
	}
	for _, call := range calls {
		if err := manager.finish(call.ID, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if cap(manager.settled) != 1 || len(manager.settled) != 1 {
		t.Fatal("settlements did not coalesce into one bounded wake")
	}
	<-manager.settled
	if err := manager.finish(calls[0].ID, nil, nil); err == nil {
		t.Fatal("duplicate terminal transition succeeded")
	}
	manager.discard("missing")
	if len(manager.settled) != 0 {
		t.Fatal("no-op transitions woke maintenance")
	}
	calls[0].Close()
	if len(manager.settled) != 1 {
		t.Fatal("record removal after a drained wake was lost")
	}
	<-manager.settled
	calls[0].Close()
	if len(manager.settled) != 0 {
		t.Fatal("duplicate release woke maintenance")
	}
}

// TestInvocationSettlementUnlocksBeforeChildCancellation permits native child cleanup to inspect request state.
func TestInvocationSettlementUnlocksBeforeChildCancellation(t *testing.T) {
	var manager *invocationManager
	var id string
	observed := make(chan bool, 1)
	manager = newInvocationManager("wake", func(children []string) {
		settled := !manager.valid(id) && len(children) == 1 && children[0] == "child"
		select {
		case observed <- settled:
		default:
		}
	})
	call, err := manager.begin(t.Context(), InvocationRequest{})
	if err != nil {
		t.Fatal(err)
	}
	id = call.ID
	if err := manager.attach(id, "child"); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- manager.finish(id, nil, nil) }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
		if !<-observed {
			t.Fatal("child cleanup did not observe its settled parent")
		}
		manager.close()
	case <-time.After(3 * time.Second):
		t.Fatal("child cleanup blocked on the invocation lock")
	}
}

// TestEmptyInvocationManagerCloseWakesOnce releases an idle consumer even without retained requests.
func TestEmptyInvocationManagerCloseWakesOnce(t *testing.T) {
	manager := newInvocationManager("wake", func([]string) {})
	manager.close()
	if len(manager.settled) != 1 {
		t.Fatal("empty close did not wake maintenance")
	}
	<-manager.settled
	manager.close()
	if len(manager.settled) != 0 {
		t.Fatal("repeated close woke maintenance")
	}
}
