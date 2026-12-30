package plugin

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestInvocationSettlementReasonKeepsTerminalIdentity separates native causes from their displayed text.
func TestInvocationSettlementReasonKeepsTerminalIdentity(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		reason string
	}{
		{"completed", nil, "completed"},
		{"failed", errors.New("provider failed"), "failed"},
		{"canceled", context.Canceled, "canceled"},
		{"wrapped cancellation", fmt.Errorf("request: %w", context.Canceled), "canceled"},
		{"expired", context.DeadlineExceeded, "expired"},
		{"wrapped deadline", fmt.Errorf("request: %w", context.DeadlineExceeded), "expired"},
		{"released", errInvocationOwnerRetired, "released"},
		{"wrapped retirement", fmt.Errorf("request: %w", errInvocationOwnerRetired), "released"},
		{"cancellation text", errors.New(context.Canceled.Error()), "failed"},
		{"deadline text", errors.New(context.DeadlineExceeded.Error()), "failed"},
		{"retirement text", errors.New("its package was unloaded before it answered"), "failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager := newInvocationManager("reason", func([]string) {})
			t.Cleanup(manager.close)
			call, err := manager.begin(t.Context(), InvocationRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if live, reason := manager.settlement(call.ID); !live || reason != "" {
				t.Fatalf("live request classified as %t/%q", live, reason)
			}

			if err := manager.finish(call.ID, nil, test.err); err != nil {
				t.Fatal(err)
			}
			if !errors.Is(manager.context(call.ID).Err(), context.Canceled) {
				t.Fatal("finish did not cancel its native context")
			}
			if live, reason := manager.settlement(call.ID); live || reason != test.reason {
				t.Fatalf("terminal request classified as %t/%q, want %q", live, reason, test.reason)
			}

			if err := manager.finish(call.ID, nil, context.Canceled); err == nil {
				t.Fatal("duplicate terminal result replaced the original cause")
			}
			if live, reason := manager.settlement(call.ID); live || reason != test.reason {
				t.Fatalf("duplicate finish changed terminal classification: %t/%q", live, reason)
			}
		})
	}
}

// TestInvocationSettlementReasonBeforeTerminal observes actual context expiry before its terminal callback runs.
func TestInvocationSettlementReasonBeforeTerminal(t *testing.T) {
	for _, reason := range []string{"canceled", "expired"} {
		t.Run(reason, func(t *testing.T) {
			manager := newInvocationManager("reason", func([]string) {})
			t.Cleanup(manager.close)
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			request := InvocationRequest{}
			if reason == "expired" {
				request.Timeout = 100 * time.Millisecond
			}
			call, err := manager.begin(parent, request)
			if err != nil {
				t.Fatal(err)
			}

			manager.mu.Lock()
			record := manager.records[call.ID]
			stopped := record.stop()
			manager.mu.Unlock()
			if !stopped {
				t.Fatal("terminal callback ran before the preterminal observation was arranged")
			}

			if reason == "canceled" {
				cancel()
			}
			select {
			case <-record.context.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("native request context did not settle")
			}

			if live, got := manager.settlement(call.ID); live || got != reason {
				t.Fatalf("preterminal context classified as %t/%q, want %q", live, got, reason)
			}
			manager.mu.Lock()
			terminal := record.terminal
			manager.mu.Unlock()
			if terminal != nil {
				t.Fatal("classification manufactured a terminal result")
			}
		})
	}
}

// TestInvocationSettlementReasonAfterRelease follows native retention and actual owner retirement.
func TestInvocationSettlementReasonAfterRelease(t *testing.T) {
	for _, path := range []string{"missing", "released", "closed", "owner retired"} {
		t.Run(path, func(t *testing.T) {
			manager := newInvocationManager("reason", func([]string) {})
			t.Cleanup(manager.close)
			call, err := manager.begin(t.Context(), InvocationRequest{Binding: InvocationBinding{Owner: "provider"}})
			if err != nil {
				t.Fatal(err)
			}

			id := call.ID
			switch path {
			case "missing":
				id = "unknown"
			case "released":
				call.Close()
			case "closed":
				manager.close()
			case "owner retired":
				manager.revokeOwner("provider")
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				event, err := call.Next(ctx)
				if err != nil || !event.Final || event.Error != "its package was unloaded before it answered" {
					t.Fatalf("owner retirement changed its public result: %+v %v", event, err)
				}
			}

			if live, reason := manager.settlement(id); live || reason != "released" {
				t.Fatalf("released request classified as %t/%q", live, reason)
			}
		})
	}
}
