package plugin

import (
	"strings"
	"testing"
)

// TestCommandReplayPreservesOriginalContext freezes copied input when a replacement takes over.
func TestCommandReplayPreservesOriginalContext(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function(ctx)
	wraith.commands.create("probe", function(replayed)
		assert(replayed.command.origin == "replay" and replayed.command.source_origin == "slash")
		assert(replayed.command.typed_name == "probe!" and replayed.command.bang)
		wraith.notify(replayed.argument)
	end, "replacement", { replace = true, bang = true })
	wraith.commands.replay("probe", ctx)
	ctx.argument, ctx.command.typed_name, ctx.session.id, ctx.input.mode, ctx.target =
		"changed", "changed", "changed", "changed", "changed"
end, "placeholder", { bang = true })
`)
	m := r.Manifest()
	argument := " \t'opaque\n\x00\u0085  "
	call := CommandCall{Binding: m.Commands[0].Binding(), Argument: argument, TypedName: "probe!", Bang: true, Origin: "slash", SourceOrigin: "slash"}
	target := strings.Repeat("a", 64)
	snapshot := map[string]any{"target": target, "session": map[string]any{"id": "session"}, "input": map[string]any{"mode": "prompt.normal"}}
	pending, err := r.SubmitCommand(call, snapshot, m.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
		t.Fatalf("replacement replay did not stage: %+v", result)
	}
	replay, ok := result.Effects[0].Data.(CommandCall)
	if !ok || result.Effects[0].Name != "command.execute" || replay.Binding != result.Manifest.Commands[0].Binding() || replay.Argument != argument || replay.Origin != "replay" || replay.SourceOrigin != "slash" || replay.TypedName != "probe!" || !replay.Bang || replay.Input == nil || *replay.Input != (CommandInput{Target: target, Session: "session", Mode: "prompt.normal"}) {
		t.Fatalf("replay retained mutable or incorrect context: %+v", result.Effects)
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	pending, err = r.SubmitCommand(replay, snapshot, m.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result = receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != argument {
		t.Fatalf("replacement did not receive original replay data: %+v", result)
	}
}

// TestCommandReplayRejectsMalformedContext checks each original constraint before emitting effects.
func TestCommandReplayRejectsMalformedContext(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function(ctx)
	local function original()
		return {
			argument = "private-value",
			argument_truncated = false,
			command = { name = "probe", typed_name = "probe!", bang = true, origin = "colon", source_origin = "colon" },
			target = ctx.target,
			session = { id = ctx.session.id },
			input = { mode = ctx.input.mode },
		}
	end
	local changes = {
		function(value)
			value.argument = nil
		end,
		function(value)
			value.argument = 3
		end,
		function(value)
			value.argument = string.char(255)
		end,
		function(value)
			value.argument = string.rep("x", 8193)
		end,
		function(value)
			value.argument_truncated = nil
		end,
		function(value)
			value.argument_truncated = true
		end,
		function(value)
			value.argument_truncated = "false"
		end,
		function(value)
			value.command = nil
		end,
		function(value)
			value.command.name = "other"
		end,
		function(value)
			value.command.typed_name = "other"
		end,
		function(value)
			value.command.bang = 1
		end,
		function(value)
			value.command.origin = "background"
		end,
		function(value)
			value.command.source_origin = "replay"
		end,
		function(value)
			value.command.source_origin = "slash"
		end,
		function(value)
			value.command.origin = "replay"
			value.command.source_origin = "action"
		end,
		function(value)
			value.target = string.rep("A", 64)
		end,
		function(value)
			value.target = "short"
		end,
		function(value)
			value.session = nil
		end,
		function(value)
			value.session.id = string.rep("s", 257)
		end,
		function(value)
			value.input = nil
		end,
		function(value)
			value.input.mode = "*"
		end,
	}
	assert(not pcall(wraith.commands.replay))
	assert(not pcall(wraith.commands.replay, "probe"))
	assert(not pcall(wraith.commands.replay, 3, original()))
	assert(not pcall(wraith.commands.replay, "probe", original(), "extra"))
	for index, change in ipairs(changes) do
		local value = original()
		change(value)
		local ok, err = pcall(wraith.commands.replay, "probe", value)
		assert(not ok, "accepted invalid context " .. index)
		assert(not tostring(err):find("private%-value"))
	end
	local missing = original()
	missing.command.name, missing.command.typed_name = "absent", "absent"
	assert(not pcall(wraith.commands.replay, "absent", missing))
	local valid = original()
	valid.argument = string.rep("x", 8192)
	valid.command.origin = "replay"
	wraith.commands.replay("probe", valid)
end, "probe", { bang = true })
`)
	m := r.Manifest()
	call := CommandCall{Binding: m.Commands[0].Binding(), TypedName: "probe", Origin: "action", SourceOrigin: "action"}
	snapshot := map[string]any{"target": strings.Repeat("a", 64), "session": map[string]any{"id": "session"}, "input": map[string]any{"mode": "prompt.normal"}}
	pending, err := r.SubmitCommand(call, snapshot, m.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 {
		t.Fatalf("invalid context emitted an effect or valid replay failed: %+v", result)
	}
	replay, ok := result.Effects[0].Data.(CommandCall)
	if !ok || replay.Argument != strings.Repeat("x", 8192) || replay.Origin != "replay" || replay.SourceOrigin != "colon" {
		t.Fatalf("valid replay lost its source context: %+v", result.Effects)
	}
}
