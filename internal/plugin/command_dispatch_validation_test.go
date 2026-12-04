package plugin

import (
	"strings"
	"testing"
)

// TestCommandDispatchSuppliesDetachedMetadata replaces snapshot fields with admitted command data.
func TestCommandDispatchSuppliesDetachedMetadata(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function(ctx)
	assert(ctx.argument == ctx.expected and ctx.argument_truncated == false)
	assert(ctx.command.name == "probe" and ctx.command.typed_name == ctx.typed)
	assert(ctx.command.bang == true and ctx.command.origin == ctx.origin)
	assert(ctx.command.source_origin == ctx.source)
	ctx.command.name = "mutated"
	wraith.notify("called")
end, "probe", { bang = true })
`)
	m := r.Manifest()
	for _, origin := range []string{"colon", "slash", "action", "replay"} {
		for _, argument := range []string{" \t'opaque\n\x00\x7f\u0085  ", strings.Repeat("雪", 2730) + "ab"} {
			call := CommandCall{Binding: m.Commands[0].Binding(), Argument: argument, TypedName: "probe!", Bang: true, Origin: origin, SourceOrigin: origin}
			if origin == "action" {
				call.TypedName = "probe"
			}
			if origin == "replay" {
				call.SourceOrigin = "slash"
				call.Input = &CommandInput{Target: strings.Repeat("a", 64), Session: "session", Mode: "prompt.insert"}
			}
			snapshot := map[string]any{
				"argument": "forged", "argument_truncated": true, "command": map[string]any{"name": "forged"},
				"expected": argument, "typed": call.TypedName, "origin": origin, "source": call.SourceOrigin,
			}
			if call.Input != nil {
				snapshot["target"] = call.Input.Target
				snapshot["session"] = map[string]any{"id": call.Input.Session}
				snapshot["input"] = map[string]any{"mode": call.Input.Mode}
			}
			pending, err := r.SubmitCommand(call, snapshot, m.Config, "")
			if err != nil {
				t.Fatalf("%s admission: %v", origin, err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "called" {
				t.Fatalf("%s command context: %+v", origin, result)
			}
		}
	}
}

// TestCommandDispatchRejectsInvalidRequests checks admission before any callback can run.
func TestCommandDispatchRejectsInvalidRequests(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	error("invalid request executed")
end)
`)
	m := r.Manifest()
	for _, test := range []struct {
		name   string
		change func(*CommandCall)
	}{
		{"native", func(c *CommandCall) { c.Binding = CommandBinding{Kind: "native", Name: "probe"} }},
		{"missing name", func(c *CommandCall) { c.Binding.Name = "absent" }},
		{"callback", func(c *CommandCall) { c.Binding.Callback = "forged" }},
		{"owner", func(c *CommandCall) { c.Binding.Owner = "forged" }},
		{"lease", func(c *CommandCall) { c.Binding.Lease = "forged" }},
		{"typed name", func(c *CommandCall) { c.TypedName = "other" }},
		{"action suffix", func(c *CommandCall) { c.TypedName = "probe!" }},
		{"origin", func(c *CommandCall) { c.Origin = "background" }},
		{"source mismatch", func(c *CommandCall) { c.SourceOrigin = "colon" }},
		{"replay source", func(c *CommandCall) { c.SourceOrigin = "replay" }},
		{"replay missing input", func(c *CommandCall) { c.Origin = "replay" }},
		{"unexpected input", func(c *CommandCall) { c.Input = &CommandInput{} }},
		{"unsupported bang", func(c *CommandCall) { c.Bang = true }},
		{"invalid utf8", func(c *CommandCall) { c.Argument = "private-value\xff" }},
		{"oversized", func(c *CommandCall) { c.Argument = strings.Repeat("x", 8193) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			call := CommandCall{Binding: m.Commands[0].Binding(), Argument: "private-value", TypedName: "probe", Origin: "action", SourceOrigin: "action"}
			test.change(&call)
			pending, err := r.SubmitCommand(call, nil, m.Config, "")
			if err == nil || pending != nil || strings.Contains(err.Error(), "private-value") {
				t.Fatalf("invalid request was queued or exposed its argument: %v", err)
			}
		})
	}
	call := CommandCall{Binding: m.Commands[0].Binding(), TypedName: "probe", Origin: "action", SourceOrigin: "action"}
	if pending, err := r.SubmitCommand(call, nil, m.Config, "unknown"); err == nil || pending != nil {
		t.Fatal("unknown invocation entered the queue")
	}
}

// TestCommandReplayRejectsChangedOriginalInput keeps receipt context from replacing original constraints.
func TestCommandReplayRejectsChangedOriginalInput(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	error("mismatched replay executed")
end)
`)
	m := r.Manifest()
	for _, field := range []string{"target", "session", "mode"} {
		t.Run(field, func(t *testing.T) {
			input := &CommandInput{Target: strings.Repeat("a", 64), Session: "original", Mode: "prompt.normal"}
			call := CommandCall{Binding: m.Commands[0].Binding(), TypedName: "probe", Origin: "replay", SourceOrigin: "colon", Input: input}
			snapshot := map[string]any{"target": input.Target, "session": map[string]any{"id": input.Session}, "input": map[string]any{"mode": input.Mode}}
			switch field {
			case "target":
				snapshot["target"] = strings.Repeat("b", 64)
			case "session":
				snapshot["session"].(map[string]any)["id"] = "changed"
			case "mode":
				snapshot["input"].(map[string]any)["mode"] = "chat.normal"
			}
			pending, err := r.SubmitCommand(call, snapshot, m.Config, "")
			if err == nil {
				result := receiveResult(t, pending)
				if result.Err == nil || len(result.Effects) != 0 || strings.Contains(result.Err.Error(), "mismatched replay executed") {
					t.Fatalf("replay reached callback despite changed %s: %+v", field, result)
				}
			}
		})
	}
}

// TestCommandReplayRejectsMalformedInput validates original constraints before queue admission.
func TestCommandReplayRejectsMalformedInput(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	error("malformed replay executed")
end)
`)
	m := r.Manifest()
	for _, test := range []struct {
		name   string
		change func(*CommandInput)
	}{
		{"short target", func(i *CommandInput) { i.Target = "abc" }},
		{"uppercase target", func(i *CommandInput) { i.Target = strings.Repeat("A", 64) }},
		{"nonhex target", func(i *CommandInput) { i.Target = strings.Repeat("g", 64) }},
		{"empty session", func(i *CommandInput) { i.Session = "" }},
		{"nul session", func(i *CommandInput) { i.Session = "private\x00session" }},
		{"invalid session", func(i *CommandInput) { i.Session = "private\xffsession" }},
		{"long session", func(i *CommandInput) { i.Session = strings.Repeat("x", 257) }},
		{"empty mode", func(i *CommandInput) { i.Mode = "" }},
		{"wildcard mode", func(i *CommandInput) { i.Mode = "*" }},
		{"unknown mode", func(i *CommandInput) { i.Mode = "unregistered.mode" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := &CommandInput{Target: strings.Repeat("a", 64), Session: "original", Mode: "prompt.normal"}
			test.change(input)
			call := CommandCall{Binding: m.Commands[0].Binding(), TypedName: "probe", Origin: "replay", SourceOrigin: "colon", Input: input}
			snapshot := map[string]any{"target": input.Target, "session": map[string]any{"id": input.Session}, "input": map[string]any{"mode": input.Mode}}
			if pending, err := r.SubmitCommand(call, snapshot, m.Config, ""); err == nil || pending != nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("malformed replay entered the queue or leaked its input: %v", err)
			}
		})
	}
}
