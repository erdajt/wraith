package plugin

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestCompletionSettlementPreservesCancellationPrecedence observes real canceled contexts before their terminal
// callback runs.
func TestCompletionSettlementPreservesCancellationPrecedence(t *testing.T) {
	for _, test := range []struct {
		name, kind, data, message, reason string
	}{
		{"nominal success", "finish", "[]", "", "canceled"},
		{"explicit failure", "fail", "", "explicit failure", "failed"},
		{"protocol rejection", "finish", "null", "", "failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			call, err := r.BeginInvocation(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			r.invocations.mu.Lock()
			stopped := r.invocations.records[call.ID].stop()
			r.invocations.mu.Unlock()
			if !stopped {
				t.Fatal("native terminal callback ran before cancellation was arranged")
			}
			cancel()
			if r.CompletionValid(call.ID, *request.Completion) {
				t.Fatal("canceled nonterminal request remained current")
			}

			err = r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: test.kind, Data: []byte(test.data), Error: test.message})
			if test.reason == "canceled" && !errors.Is(err, context.Canceled) || test.kind == "fail" && err != nil || test.name == "protocol rejection" && err == nil {
				t.Fatalf("commit changed cause precedence: %v", err)
			}
			event := receiveCompletionTerminal(t, call)
			if event.Error == "" || !r.CompletionValid(call.ID, *request.Completion) {
				t.Fatalf("terminal failure lost its current diagnostic: %+v", event)
			}
			if test.reason == "canceled" {
				if event.Error != context.Canceled.Error() || string(event.Data) != "[]" {
					t.Fatalf("nominal success changed the existing canceled event representation: %+v", event)
				}
			} else if len(event.Data) != 0 || test.kind == "fail" && event.Error != test.message || test.name == "protocol rejection" && event.Error != err.Error() {
				t.Fatalf("explicit terminal cause was replaced: %+v", event)
			}
			if _, reason := r.invocations.settlement(call.ID); reason != test.reason {
				t.Fatalf("settlement reason=%q, want %q", reason, test.reason)
			}
		})
	}
}

// TestCompletionDeadlineDiagnosticSurvivesConsumption exercises a real parent deadline without waiting for the
// thirty-second budget.
func TestCompletionDeadlineDiagnosticSurvivesConsumption(t *testing.T) {
	_, r, request := nativeCompletionFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	call, err := r.BeginInvocation(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	event := receiveCompletionTerminal(t, call)
	if event.Error != context.DeadlineExceeded.Error() || len(event.Data) != 0 || !r.CompletionValid(call.ID, *request.Completion) {
		t.Fatalf("native deadline diagnostic lost its retained identity: %+v", event)
	}
	if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")}); err == nil {
		t.Fatal("late success overwrote native expiry")
	}
	r.invocations.mu.Lock()
	record := r.invocations.records[call.ID]
	unchanged := record.sequence == 1 && record.reason == "expired" && record.terminal.Error == event.Error
	r.invocations.mu.Unlock()
	if !unchanged {
		t.Fatal("late effect changed the first native terminal result")
	}
}

// TestCompletionNativeStickyGuardSettlesWithoutCandidates checks the native consumer without claiming a publication
// producer.
func TestCompletionNativeStickyGuardSettlesWithoutCandidates(t *testing.T) {
	_, r, request := nativeCompletionFixture(t)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	r.invocations.mu.Lock()
	r.invocations.records[call.ID].completionInvalidated = true
	r.invocations.mu.Unlock()
	if r.CompletionValid(call.ID, *request.Completion) {
		t.Fatal("invalidated native identity remained current")
	}
	if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")}); !errors.Is(err, errCompletionStale) {
		t.Fatalf("stale commit returned %v", err)
	}
	event := receiveCompletionTerminal(t, call)
	if event.Error != errCompletionStale.Error() || len(event.Data) != 0 || r.CompletionValid(call.ID, *request.Completion) {
		t.Fatalf("stale terminal carried usable suggestions: %+v", event)
	}
}
