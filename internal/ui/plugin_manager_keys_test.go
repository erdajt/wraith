package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// managerKeySource creates an actual package directory for key activation tests.
func managerKeySource(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "lua"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "lua", "key_fixture.lua"), []byte("return {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return directory
}

// TestManagerKeyReplayPreservesCounts exercises cold and warm dispatch through the actual ui.
func TestManagerKeyReplayPreservesCounts(t *testing.T) {
	a := managerViewApp(t, fmt.Sprintf(`local runs = 0
require("shroud").setup({
	{
		name = "tool",
		dir = %q,
		main = "key_fixture",
		keys = { { "x", mode = "prompt.normal" } },
		config = function()
			runs = runs + 1
			wraith.keymap.set("prompt.normal", "x", function(ctx)
				assert(ctx.input.count == "3")
				assert(runs == 1)
				wraith.input.feed("j")
				wraith.notify("complete")
			end)
		end,
	},
})
`, managerKeySource(t)))
	for range 2 {
		a.Prompt.Set(strings.Repeat("line\n", 12))
		a.Prompt.Mode, a.Prompt.Pos, a.notice = "normal", 0, ""
		a.key(key("3"))
		runKeyReplayProgram(t, a, a.key(key("x")))
		if a.Prompt.Pos != 15 || a.Prompt.Count != "" || a.notice != "complete" {
			t.Fatalf("counted plugin key changed: position=%d count=%q notice=%s", a.Prompt.Pos, a.Prompt.Count, a.notice)
		}
	}
}

// TestManagerKeyReplayResolvesSetupBeforeFallback preserves mappings installed by plugin setup.
func TestManagerKeyReplayResolvesSetupBeforeFallback(t *testing.T) {
	a := managerViewApp(t, fmt.Sprintf(`require("shroud").setup({
	{
		name = "tool",
		dir = %q,
		main = "key_fixture",
		keys = { {
			"x",
			function()
				error("fallback replaced setup")
			end,
			mode = "prompt.normal",
		} },
		config = function()
			wraith.keymap.set("prompt.normal", "x", function()
				wraith.prompt.set("setup mapping")
				wraith.notify("complete")
			end)
		end,
	},
})
wraith.keymap.set("prompt.normal", "xx", "noop")
`, managerKeySource(t)))
	a.Prompt.Mode = "normal"
	a.key(key("x"))
	start := a.keymapTimeout(a.keySerial)
	if start == nil {
		t.Fatal("ambiguous key did not dispatch")
	}
	runKeyReplayProgram(t, a, start)
	if a.Prompt.String() != "setup mapping" || len(a.keyPending) != 0 {
		t.Fatalf("setup mapping was not replayed: %q; %s", a.Prompt.String(), a.notice)
	}
}

// TestManagerKeyReplayNativeOperator keeps a pending vim operator when no plugin installs a mapping.
func TestManagerKeyReplayNativeOperator(t *testing.T) {
	a := managerViewApp(t, fmt.Sprintf(`require("shroud").setup({
	{
		name = "tool",
		dir = %q,
		main = "key_fixture",
		keys = { { "w", mode = "prompt.operator" } },
	},
})
`, managerKeySource(t)))
	a.Prompt.Set("one two three")
	a.Prompt.Mode, a.Prompt.Pos = "normal", 0
	a.key(key("d"))
	start := a.key(key("w"))
	if start == nil {
		t.Fatal("operator mapping did not dispatch")
	}
	a.Update(start())
	if a.Prompt.String() != "two three" {
		t.Fatalf("lazy operator changed native deletion: %q; %s", a.Prompt.String(), a.notice)
	}
}

// TestManagerKeyReplayRejectsChangedDraft keeps a completed activation from editing newer input.
func TestManagerKeyReplayRejectsChangedDraft(t *testing.T) {
	a := managerViewApp(t, fmt.Sprintf(`require("shroud").setup({
	{
		name = "tool",
		dir = %q,
		main = "key_fixture",
		keys = { {
			"x",
			function()
				wraith.prompt.set("stale")
			end,
			mode = "prompt.normal",
		} },
	},
})
`, managerKeySource(t)))
	a.Prompt.Set("original")
	a.Prompt.Mode = "normal"
	start := a.key(key("x"))
	if start == nil {
		t.Fatal("lazy key did not dispatch")
	}
	result := start().(pluginResultMsg)
	if result.Result.Err != nil || result.Result.Manifest == nil {
		t.Fatalf("key activation failed before publication: %+v", result.Result)
	}
	a.Prompt.Set("new draft")
	_, next := a.Update(result)
	if next != nil || a.Prompt.String() != "new draft" || !strings.Contains(a.notice, "discarded") {
		t.Fatalf("stale lazy key escaped its receipt: %q; %s", a.Prompt.String(), a.notice)
	}
}
