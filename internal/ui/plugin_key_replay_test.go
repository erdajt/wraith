package ui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/plugin"
)

// runKeyReplayProgram delivers replay children through the actual callback chain.
func runKeyReplayProgram(t *testing.T, a *App, start tea.Cmd) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	program := tea.NewProgram(callbackProgram{a, start}, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	if _, err := program.Run(); err != nil {
		t.Fatalf("key replay failed: %v; %s", err, a.notice)
	}
}

// TestMappedReplayPublishesBeforeResolving keeps replacement callbacks ahead of parent effects.
func TestMappedReplayPublishesBeforeResolving(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("verify", function(ctx)
	assert(ctx.prompt == "replacement")
	wraith.notify("complete")
end)
wraith.keymap.set("prompt.normal", "xx", "noop")
wraith.keymap.set("prompt.normal", "x", function(ctx)
	wraith.keymap.set("prompt.normal", "x", function()
		wraith.prompt.set("replacement")
	end)
	wraith.keymap.replay("x", ctx)
	wraith.action("command.verify")
end)
`)
	a.Prompt.Set("original")
	a.Prompt.Mode = "normal"
	a.key(key("x"))
	start := a.keymapTimeout(a.keySerial)
	if start == nil {
		t.Fatal("ambiguous physical mapping did not dispatch")
	}
	runKeyReplayProgram(t, a, start)
	if a.Prompt.String() != "replacement" || a.notice != "complete" || len(a.keyPending) != 0 {
		t.Fatalf("replacement did not finish before its parent: %q; %s", a.Prompt.String(), a.notice)
	}
}

// TestMappedReplayPreservesColdAndWarmCounts exercises actual counted input on both mapping paths.
func TestMappedReplayPreservesColdAndWarmCounts(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("prompt.normal", "x", function(ctx)
	wraith.keymap.set("prompt.normal", "x", function(current)
		assert(current.input.count == "3")
		assert(current.input.mode == "prompt.normal")
		wraith.input.feed("j")
		wraith.notify("complete")
	end)
	wraith.keymap.replay("x", ctx)
end)
`)
	positions := make([]int, 0, 2)
	for range 2 {
		a.Prompt.Set(strings.Repeat("line\n", 12))
		a.Prompt.Mode, a.Prompt.Pos, a.notice = "normal", 0, ""
		a.key(key("3"))
		runKeyReplayProgram(t, a, a.key(key("x")))
		positions = append(positions, a.Prompt.Pos)
		if a.Prompt.Count != "" || a.notice != "complete" {
			t.Fatalf("count was retained or replay failed: %q; %s", a.Prompt.Count, a.notice)
		}
	}
	if positions[0] != 15 || positions[1] != positions[0] {
		t.Fatalf("cold/warm movement changed count: %v", positions)
	}
}

// TestMappedReplayBoundsRecursiveCallbacks keeps the ordinary callback depth across remapping.
func TestMappedReplayBoundsRecursiveCallbacks(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("prompt.normal", "x", function(ctx)
	wraith.keymap.replay("x", ctx)
end)
`)
	a.Prompt.Set("untouched")
	a.Prompt.Mode = "normal"
	runKeyReplayProgram(t, a, a.key(key("x")))
	if !strings.Contains(a.notice, "chain limit") || a.Prompt.String() != "untouched" {
		t.Fatalf("recursive replay escaped the callback bound: %s", a.notice)
	}
}

// TestMappedReplayUsesLocalMappings preserves buffer scope over a workspace mapping.
func TestMappedReplayUsesLocalMappings(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("buffer.normal", "x", { keys = "j" })
wraith.commands.create("replay", function(ctx)
	wraith.keymap.replay("x", ctx)
	wraith.notify("complete")
end)
`)
	buffer := surfaceFixture(t, a, false)
	window := surfaceWindowFixture(t, a, buffer.ID, true)
	binding := keymap.Binding{Mode: "buffer.normal", Keys: "x", Input: "G"}
	current := a.surfaceBuffers[buffer.ID]
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "buffer.set_keymap", ID: buffer.ID, Owner: "config", Lease: a.plugins.Surfaces().OwnerLease("config"), Expected: current.Revision, Binding: &binding}); err != nil {
		t.Fatal(err)
	}
	runKeyReplayProgram(t, a, a.runCommand("replay"))
	if a.windows[window].surface.reader.Buffer.Pos != 14 || a.notice != "complete" {
		t.Fatalf("local mapping lost precedence: %s", a.notice)
	}
}

// TestMappedReplayFallsBackWithoutUserRemapping applies native input before later effects.
func TestMappedReplayFallsBackWithoutUserRemapping(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("verify", function(ctx)
	assert(ctx.input.cursor == 2)
	wraith.notify("complete")
end)
wraith.keymap.set("prompt.normal", "l", function(ctx)
	wraith.keymap.release("prompt.normal", "l")
	wraith.keymap.replay("l", ctx)
	wraith.action("command.verify")
end)
`)
	a.Prompt.Set("abcdef")
	a.Prompt.Mode, a.Prompt.Pos = "normal", 0
	a.key(key("2"))
	runKeyReplayProgram(t, a, a.key(key("l")))
	if a.Prompt.Pos != 2 || a.Prompt.Count != "" || a.notice != "complete" {
		t.Fatalf("native fallback changed count or effect order: %d; %s", a.Prompt.Pos, a.notice)
	}
}

// TestMappedReplayFailureKeepsPublicationBoundaries separates failed registration from failed delivery.
func TestMappedReplayFailureKeepsPublicationBoundaries(t *testing.T) {
	for _, test := range []struct {
		name, change, failure string
		published             bool
	}{
		{"registration", `wraith.keymap.set("prompt.normal", "x", "missing.action")
`, "unknown action", false},
		{"callback", `wraith.keymap.set("prompt.normal", "x", function()
	error("replacement failed")
end)
`, "replacement failed", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := pluginFixture(t, `wraith.keymap.set("prompt.normal", "x", function(ctx)
`+test.change+`
	wraith.keymap.replay("x", ctx)
	wraith.prompt.set("must not run")
end)
`)
			a.Prompt.Set("original")
			a.Prompt.Mode = "normal"
			before := a.lookupSurfaceKeys([]string{"x"}).Action
			runKeyReplayProgram(t, a, a.key(key("x")))
			after := a.lookupSurfaceKeys([]string{"x"}).Action
			if (before != after) != test.published || a.Prompt.String() != "original" || !strings.Contains(a.notice, test.failure) {
				t.Fatalf("publication or failure continuation changed: %s -> %s; %q; %s", before, after, a.Prompt.String(), a.notice)
			}
		})
	}
}

// TestMappedReplayNamedActionCompletesBeforeCaller preserves command callback continuation.
func TestMappedReplayNamedActionCompletesBeforeCaller(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("replacement", function()
	wraith.config.set("appearance.mouse", false)
	wraith.prompt.set("named replacement")
end)
wraith.keymap.set("prompt.normal", "x", "command.replacement")
wraith.commands.create("replay", function(ctx)
	wraith.keymap.replay("x", ctx)
	wraith.prompt.set("after")
	wraith.notify("complete")
end)
`)
	a.Prompt.Mode = "normal"
	runKeyReplayProgram(t, a, a.runCommand("replay"))
	if a.Prompt.String() != "after" || a.Config.Appearance.Mouse || a.notice != "complete" {
		t.Fatalf("named replacement escaped parent ordering: %q; %s", a.Prompt.String(), a.notice)
	}
}

// TestMappedReplayRejectedPublicationRestoresMapping discards replay with an unaccepted registry.
func TestMappedReplayRejectedPublicationRestoresMapping(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("prompt.normal", "x", function(ctx)
	wraith.keymap.set("prompt.normal", "x", function()
		wraith.prompt.set("must not run")
	end)
	wraith.keymap.replay("x", ctx)
end)
`)
	a.Prompt.Set("original")
	a.Prompt.Mode = "normal"
	before := a.lookupSurfaceKeys([]string{"x"}).Action
	result := a.key(key("x"))().(pluginResultMsg)
	if result.Result.Manifest == nil || result.Result.Revision == 0 {
		t.Fatal("replacement registration was not staged")
	}
	result.Explicit = true
	a.Config.Keymaps = append(a.Config.Keymaps, keymap.Binding{Mode: "prompt.normal", Keys: "z", Action: "noop"})
	a.Update(result)
	if a.Prompt.String() != "original" || a.lookupSurfaceKeys([]string{"x"}).Action != before || !strings.Contains(a.notice, "registrations discarded") {
		t.Fatalf("rejected publication changed input or mapping: %s", a.notice)
	}
	registry, err := keymap.New(a.plugins.Manifest().Config.Keymaps)
	if err != nil || registry.Lookup("prompt.normal", []string{"x"}).Action != before {
		t.Fatalf("rejected publication remained in the runtime: %v", err)
	}
}

// TestMappedReplayUsesOriginalReceiptForBackgroundWork separates input identity from outer callback ownership.
func TestMappedReplayUsesOriginalReceiptForBackgroundWork(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("prompt.normal", "x", function()
	wraith.input.feed("j")
end)
wraith.commands.create("replay", function(ctx)
	wraith.keymap.replay("x", ctx)
	wraith.notify("complete")
end)
`)
	a.Prompt.Set("first\nsecond")
	a.Prompt.Mode, a.Prompt.Pos = "normal", 0
	result := a.runCommand("replay")().(pluginResultMsg)
	result.Explicit, result.Owner = true, "background-owner"
	runKeyReplayProgram(t, a, func() tea.Msg { return result })
	if a.Prompt.Pos != 6 || a.notice != "complete" {
		t.Fatalf("valid original receipt was rejected: %d; %s", a.Prompt.Pos, a.notice)
	}
}

// TestMappedReplayPreservesPendingOperator forwards a motion without restarting its operator.
func TestMappedReplayPreservesPendingOperator(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("prompt.operator", "x", function(ctx)
	assert(ctx.input.pending == "d")
	wraith.keymap.set("prompt.operator", "x", { keys = "w" })
	wraith.keymap.replay("x", ctx)
	wraith.notify("complete")
end)
`)
	a.Prompt.Set("first second third")
	a.Prompt.Mode, a.Prompt.Pos = "normal", 0
	a.key(key("d"))
	runKeyReplayProgram(t, a, a.key(key("x")))
	if a.Prompt.String() != "second third" || a.Prompt.Pending != "" || a.notice != "complete" {
		t.Fatalf("operator replay changed the motion: %q; %s", a.Prompt.String(), a.notice)
	}
}
