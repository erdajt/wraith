package plugin

import (
	"math"
	"strings"
	"testing"
	"time"
)

// TestNativeCompletionRejectsInvalidInput rejects forged workspace identities before reserving a request.
func TestNativeCompletionRejectsInvalidInput(t *testing.T) {
	_, r, original := nativeCompletionFixture(t)
	for _, test := range []struct {
		name   string
		change func(*CompletionInput)
	}{
		{"zero generation", func(i *CompletionInput) { i.Generation = 0 }},
		{"short target", func(i *CompletionInput) { i.Target = strings.Repeat("a", 63) }},
		{"long target", func(i *CompletionInput) { i.Target += "a" }},
		{"uppercase target", func(i *CompletionInput) { i.Target = strings.Repeat("A", 64) }},
		{"nonhex target", func(i *CompletionInput) { i.Target = strings.Repeat("g", 64) }},
		{"missing config", func(i *CompletionInput) { i.Digest = "" }},
		{"nonhex config", func(i *CompletionInput) { i.Digest = strings.Repeat("z", 64) }},
		{"missing keys", func(i *CompletionInput) { i.Keys = "" }},
		{"uppercase keys", func(i *CompletionInput) { i.Keys = strings.Repeat("C", 64) }},
		{"empty session", func(i *CompletionInput) { i.Session = "" }},
		{"long session", func(i *CompletionInput) { i.Session = strings.Repeat("é", 128) + "x" }},
		{"invalid session", func(i *CompletionInput) { i.Session = "\xff" }},
		{"nul session", func(i *CompletionInput) { i.Session = "current\x00other" }},
		{"chat slash", func(i *CompletionInput) { i.Focus = "chat" }},
		{"terminal focus", func(i *CompletionInput) { i.Focus = "terminal" }},
		{"normal mode", func(i *CompletionInput) { i.Mode = "prompt.normal" }},
		{"colon mode", func(i *CompletionInput) { i.Mode = "command" }},
		{"popup mode", func(i *CompletionInput) { i.Mode = "popup" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, completion := original, *original.Completion
			request.Completion = &completion
			test.change(&completion.Input)
			rejectCompletionRequest(t, r, request)
		})
	}

	request, completion := original, *original.Completion
	request.Completion = &completion
	completion.Input.Generation = math.MaxUint64
	completion.Input.Session = strings.Repeat("é", 128)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatalf("exact input bounds rejected: %v", err)
	}
	defer call.Close()
	start := receiveInvocationNotice(t, r.invocations)
	if start.Completion.Input != completion.Input {
		t.Fatal("native input identity lost integer or UTF8 precision")
	}
}

// TestNativeCompletionColonRequiresActualEditorState preserves the end-only colon cursor contract.
func TestNativeCompletionColonRequiresActualEditorState(t *testing.T) {
	_, r, request := nativeCompletionFixture(t)
	query, err := NewCompletionQuery(request.Completion.Binding, ":probe café tail", len(":probe café"), "colon", false)
	if err != nil {
		t.Fatal(err)
	}
	request.Completion.Query = query
	request.Completion.Input.Mode = "command"
	rejectCompletionRequest(t, r, request)
	request.Completion.Query.Cursor = len(query.Line)
	request.Completion.Input.Mode = "prompt.insert"
	rejectCompletionRequest(t, r, request)
	request.Completion.Input.Mode = "command"
	request.Completion.Input.Focus = "dialog"
	rejectCompletionRequest(t, r, request)
}

// TestNativeCompletionManagerDefendsPrivateAdmission validates envelopes even without Runtime catalog checks.
func TestNativeCompletionManagerDefendsPrivateAdmission(t *testing.T) {
	_, r, original := nativeCompletionFixture(t)
	for _, test := range []struct {
		name   string
		change func(*InvocationRequest)
	}{
		{"missing envelope", func(r *InvocationRequest) { r.Completion = nil }},
		{"wrong binding", func(r *InvocationRequest) { r.Binding.Callback = r.Completion.Binding.Callback }},
		{"independent data", func(r *InvocationRequest) { r.Data = []byte("{}") }},
		{"provider envelope", func(r *InvocationRequest) { r.Binding.Kind = "provider" }},
		{"tool envelope", func(r *InvocationRequest) { r.Binding.Kind = "tool" }},
		{"bad input", func(r *InvocationRequest) { r.Completion.Input.Generation = 0 }},
		{"short timeout", func(r *InvocationRequest) { r.Timeout = 29 * time.Second }},
		{"long timeout", func(r *InvocationRequest) { r.Timeout = 31 * time.Second }},
		{"negative timeout", func(r *InvocationRequest) { r.Timeout = -time.Second }},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, completion := original, *original.Completion
			request.Completion = &completion
			test.change(&request)
			rejectCompletionRequest(t, r, request)
			call, err := r.invocations.begin(t.Context(), request)
			if err == nil || call != nil {
				t.Fatalf("private admission bypassed validation: %v", err)
			}
			r.invocations.mu.Lock()
			defer r.invocations.mu.Unlock()
			if r.invocations.serial != 0 || len(r.invocations.records) != 0 || len(r.invocations.startQueue) != 0 {
				t.Fatal("private refusal allocated native state")
			}
		})
	}
}
