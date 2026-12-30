package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// TestNativeCommandRunKeepsTransportLimit permits native arguments beyond plugin limits within the effect budget.
func TestNativeCommandRunKeepsTransportLimit(t *testing.T) {
	dir := t.TempDir()
	source := `
wraith.commands.create("produce", function()
	wraith.commands.run("q", { argument = string.rep("x", 9000) })
	wraith.commands.run("q", { argument = string.rep("x", 65536) })
	local ok, err =
		pcall(wraith.commands.run, "q", { argument = "private-value" .. string.rep("x", 65537 - #"private-value") })
	assert(not ok and not tostring(err):find("private%-value"))
end)
`
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := openAt(t.Context(), dir, config.Default(), []string{"command.q"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	m := r.Manifest()
	pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 2 {
		t.Fatalf("native transport limits changed: error=%v effects=%d", result.Err, len(result.Effects))
	}
	for index, size := range []int{9000, 65536} {
		effect := result.Effects[index]
		call, ok := effect.Data.(CommandCall)
		if !ok || effect.Name != "command.execute" || call.Binding != (CommandBinding{Kind: "native", Name: "q", LookupName: "q"}) || call.Argument != strings.Repeat("x", size) {
			t.Fatalf("native argument size %d was changed or dropped", size)
		}
	}
}

// TestNativeCommandReplayKeepsOriginalAdmission rejects oversized or invalid original arguments after release.
func TestNativeCommandReplayKeepsOriginalAdmission(t *testing.T) {
	dir := t.TempDir()
	source := `
wraith.commands.create("q", function(ctx)
	local original = ctx.argument
	assert(wraith.commands.release("q"))
	assert(wraith.commands.get("q").kind == "native")
	for _, argument in ipairs({
		"private-value" .. string.rep("x", 8193 - #"private-value"),
		"private-value" .. string.char(255),
	}) do
		ctx.argument = argument
		local ok, err = pcall(wraith.commands.replay, "q", ctx)
		assert(not ok and not tostring(err):find("private%-value"))
	end
	ctx.argument = original
	wraith.commands.replay("q", ctx)
end, "placeholder", { replace = true })
`
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := openAt(t.Context(), dir, config.Default(), []string{"command.q"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	m := r.Manifest()
	argument := strings.Repeat("雪", 2730) + "ab"
	call := CommandCall{Binding: m.Commands[0].Binding(), Argument: argument, TypedName: "q", Origin: "colon", SourceOrigin: "colon"}
	snapshot := map[string]any{"target": strings.Repeat("a", 64), "session": map[string]any{"id": "session"}, "input": map[string]any{"mode": "prompt.normal"}}
	pending, err := r.SubmitCommand(call, snapshot, m.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
		t.Fatalf("native replay did not respect original argument admission: error=%v effects=%d", result.Err, len(result.Effects))
	}
	replay, ok := result.Effects[0].Data.(CommandCall)
	if !ok || replay.Binding != (CommandBinding{Kind: "native", Name: "q", LookupName: "q"}) || replay.Argument != argument || replay.Origin != "replay" || replay.SourceOrigin != "colon" || replay.Input == nil {
		t.Fatal("native replay lost admitted original context")
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	if len(r.Manifest().Commands) != 0 {
		t.Fatal("released native placeholder remained visible")
	}
	for _, invalid := range []string{strings.Repeat("x", 8193), "private-value\xff"} {
		replay.Argument = invalid
		if err := replay.Validate(); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("native replay bypassed host admission or exposed raw input: %v", err)
		}
	}
}
