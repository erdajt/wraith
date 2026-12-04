package plugin

import (
	"strings"
	"testing"
)

// nativeCompletionFixture pairs real private callbacks with the actual native admission boundary.
func nativeCompletionFixture(t *testing.T) (*engine, *Runtime, InvocationRequest) {
	t.Helper()
	e := commandAdmissionFixture(t)
	installCompletionRegistration(e)
	if err := e.L.DoString(`
register_pair("probe", function() end, function()
	return {}
end)
wraith.commands.create("ordinary", function() end)
`); err != nil {
		t.Fatal(err)
	}
	entry, ok := e.manifest.LookupCommand("probe")
	if !ok {
		t.Fatal("fixture command was not registered")
	}
	command := e.commandLayers["probe"][0].command
	command.Bang = true
	command.Aliases = []string{"Probe", "Probe!", "Short"}
	e.setOwnedCommand(command)
	query, err := NewCompletionQuery(entry.Binding, "/probe café tail", len("/probe café"), "slash", false)
	if err != nil {
		t.Fatal(err)
	}
	completion := &CommandCompletion{
		Binding: entry.Binding, Callback: entry.Complete, Query: query,
		Input: CompletionInput{Generation: 1, Target: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64), Keys: strings.Repeat("c", 64), Session: "session", Focus: "prompt", Mode: "prompt.insert"},
	}
	request := InvocationRequest{
		Binding:    InvocationBinding{Kind: "completion", Name: "probe", Method: "complete", Owner: entry.Binding.Owner, Lease: entry.Binding.Lease, Callback: entry.Complete},
		Completion: completion,
	}
	return e, deferredActor(t, e), request
}

// rejectCompletionRequest checks admission errors before any native reservation or notice is allocated.
func rejectCompletionRequest(t *testing.T, r *Runtime, request InvocationRequest) {
	t.Helper()
	r.invocations.mu.Lock()
	serial, records, queued := r.invocations.serial, len(r.invocations.records), len(r.invocations.startQueue)
	r.invocations.mu.Unlock()
	call, err := r.BeginInvocation(t.Context(), request)
	if err == nil || call != nil {
		if call != nil {
			call.Close()
		}
		t.Fatalf("invalid completion admitted: %v", err)
	}

	r.invocations.mu.Lock()
	defer r.invocations.mu.Unlock()
	if r.invocations.serial != serial || len(r.invocations.records) != records || len(r.invocations.startQueue) != queued {
		t.Fatal("refused completion allocated native state")
	}
}

// TestNativeCompletionAdmitsExactCatalogClaims preserves canonical, alias and literal bang identity.
func TestNativeCompletionAdmitsExactCatalogClaims(t *testing.T) {
	for _, test := range []struct {
		lookup, line, origin, focus string
		bang                        bool
	}{
		{"probe", "/probe café", "slash", "prompt", false},
		{"Probe", "/Probe café", "slash", "prompt", false},
		{"Short", ":Short! café", "colon", "chat", true},
		{"Probe!", ":Probe! café", "colon", "prompt", false},
	} {
		t.Run(test.line+test.focus, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			entry, ok := r.manifest.LookupCommand(test.lookup)
			if !ok {
				t.Fatal("fixture alias missing")
			}
			query, err := NewCompletionQuery(entry.Binding, test.line, len(test.line), test.origin, test.bang)
			if err != nil {
				t.Fatal(err)
			}
			request.Completion.Binding = entry.Binding
			request.Completion.Query = query
			request.Completion.Input.Focus = test.focus
			if test.origin == "colon" {
				request.Completion.Input.Mode = "command"
			}

			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			start := receiveInvocationNotice(t, r.invocations)
			if start.ID != call.ID || start.Binding != request.Binding || start.Completion == nil || *start.Completion != *request.Completion {
				t.Fatalf("native notice lost accepted identity: %+v", start)
			}
		})
	}
}

// TestNativeCompletionRejectsMismatchedBindings checks every accepted definition component independently.
func TestNativeCompletionRejectsMismatchedBindings(t *testing.T) {
	_, r, original := nativeCompletionFixture(t)
	for _, test := range []struct {
		name   string
		change func(*InvocationRequest)
	}{
		{"missing envelope", func(r *InvocationRequest) { r.Completion = nil }},
		{"kind", func(r *InvocationRequest) { r.Binding.Kind = "provider" }},
		{"method", func(r *InvocationRequest) { r.Binding.Method = "run" }},
		{"native name", func(r *InvocationRequest) { r.Binding.Name = "ordinary" }},
		{"native callback", func(r *InvocationRequest) { r.Binding.Callback = r.Completion.Binding.Callback }},
		{"native owner", func(r *InvocationRequest) { r.Binding.Owner = "other" }},
		{"native lease", func(r *InvocationRequest) { r.Binding.Lease = "retired" }},
		{"native revision", func(r *InvocationRequest) { r.Binding.Revision = 1 }},
		{"execute callback", func(r *InvocationRequest) { r.Completion.Binding.Callback = r.Completion.Callback }},
		{"complete callback", func(r *InvocationRequest) { r.Completion.Callback = r.Binding.Callback + "other" }},
		{"execution owner", func(r *InvocationRequest) { r.Completion.Binding.Owner = "other" }},
		{"execution lease", func(r *InvocationRequest) { r.Completion.Binding.Lease = "retired" }},
		{"query name", func(r *InvocationRequest) { r.Completion.Query.Name = "ordinary" }},
		{"alias claim", func(r *InvocationRequest) { r.Completion.Binding.LookupName = "Probe" }},
		{"independent data", func(r *InvocationRequest) { r.Data = []byte("null") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, completion := original, *original.Completion
			request.Completion = &completion
			test.change(&request)
			rejectCompletionRequest(t, r, request)
		})
	}
}
