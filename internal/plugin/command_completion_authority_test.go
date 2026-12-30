package plugin

import (
	"context"
	"strings"
	"testing"
)

// TestCompletionValidityRetainsCurrentDiagnostics separates input authority from successful candidate data.
func TestCompletionValidityRetainsCurrentDiagnostics(t *testing.T) {
	for _, outcome := range []string{"live", "finished", "failed", "canceled", "expired"} {
		t.Run(outcome, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			switch outcome {
			case "finished":
				err = r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")})
			case "failed":
				err = r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "fail", Error: "unavailable"})
			case "canceled":
				r.AbortInvocation(call.ID, context.Canceled)
			case "expired":
				r.AbortInvocation(call.ID, context.DeadlineExceeded)
			}
			if err != nil || !r.CompletionValid(call.ID, *request.Completion) {
				t.Fatalf("current %s identity was lost: %v", outcome, err)
			}
			if outcome != "live" {
				event := receiveCompletionTerminal(t, call)
				if (event.Error == "") != (outcome == "finished") || r.InvocationValid(call.ID) || !r.CompletionValid(call.ID, *request.Completion) {
					t.Fatalf("terminal consumption confused eligibility with success: %+v", event)
				}
			}
			call.Close()
			if r.CompletionValid(call.ID, *request.Completion) {
				t.Fatal("released diagnostics remained eligible")
			}
		})
	}
}

// TestCompletionValidityRequiresExactExpectedInput denies changed but structurally valid native query identities.
func TestCompletionValidityRequiresExactExpectedInput(t *testing.T) {
	_, r, request := nativeCompletionFixture(t)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")}); err != nil {
		t.Fatal(err)
	}
	receiveCompletionTerminal(t, call)
	for _, test := range []struct {
		name   string
		change func(*CommandCompletion)
	}{
		{"generation", func(c *CommandCompletion) { c.Input.Generation++ }},
		{"target", func(c *CommandCompletion) { c.Input.Target = strings.Repeat("d", 64) }},
		{"config", func(c *CommandCompletion) { c.Input.Digest = strings.Repeat("d", 64) }},
		{"keys", func(c *CommandCompletion) { c.Input.Keys = strings.Repeat("d", 64) }},
		{"session", func(c *CommandCompletion) { c.Input.Session = "another" }},
		{"cursor", func(c *CommandCompletion) { c.Query.Cursor = len(c.Query.Line) }},
		{"query", func(c *CommandCompletion) {
			c.Query.Line += "x"
			c.Query.Argument += "x"
		}},
		{"complete callback", func(c *CommandCompletion) { c.Callback = c.Binding.Callback }},
		{"execution callback", func(c *CommandCompletion) { c.Binding.Callback = c.Callback }},
		{"owner", func(c *CommandCompletion) { c.Binding.Owner = "another" }},
		{"lease", func(c *CommandCompletion) { c.Binding.Lease = "another" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			expected := *request.Completion
			test.change(&expected)
			if err := expected.Validate(); err != nil {
				t.Fatalf("fixture tested malformed shape instead of exact identity: %v", err)
			}
			if r.CompletionValid(call.ID, expected) || !r.CompletionValid(call.ID, *request.Completion) {
				t.Fatal("changed expected identity was accepted or altered the native record")
			}
		})
	}
	_, other, otherRequest := nativeCompletionFixture(t)
	otherCall, err := other.BeginInvocation(t.Context(), otherRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer otherCall.Close()
	if !other.CompletionValid(otherCall.ID, *otherRequest.Completion) || other.CompletionValid(call.ID, *otherRequest.Completion) {
		t.Fatal("native identity crossed runtimes with independently accepted envelopes")
	}
}

// TestCompletionValidityRejectsRetiredAuthority checks native retirement independently of terminal context
// cancellation. the sticky case sets the flag by hand to exercise its native consumer; accepted publication is a later
// gate.
func TestCompletionValidityRejectsRetiredAuthority(t *testing.T) {
	for _, state := range []string{"owner", "manager", "runtime", "sticky"} {
		t.Run(state, func(t *testing.T) {
			e, r, request := nativeCompletionFixture(t)
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")}); err != nil {
				t.Fatal(err)
			}
			receiveCompletionTerminal(t, call)
			switch state {
			case "owner":
				e.surfaces.RevokeOwner(request.Binding.Owner)
			case "manager":
				r.invocations.close()
			case "runtime":
				ctx, cancel := context.WithCancel(t.Context())
				r.ctx = ctx
				cancel()
			case "sticky":
				r.invocations.mu.Lock()
				r.invocations.records[call.ID].completionInvalidated = true
				r.invocations.mu.Unlock()
			}
			if r.CompletionValid(call.ID, *request.Completion) {
				t.Fatal("retired native authority remained current")
			}
		})
	}
}
