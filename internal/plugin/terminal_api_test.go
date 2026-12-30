package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// TestLuaOpensATerminalAsABufferAnyWindowCanShow stages a shell as a buffer, sizes windows on it by ratio and refuses
// what it cannot take.
func TestLuaOpensATerminalAsABufferAnyWindowCanShow(t *testing.T) {
	directory := t.TempDir()
	source := `
assert(wraith.capabilities.terminals and wraith.capabilities.window_ratios)
local shell = wraith.terminals.open({name="scratch", command={"/bin/sh", "-i"}, directory="/tmp", scrollback=500})
local info = wraith.buffers.get(shell)
assert(info.name == "scratch" and not info.editable)
local listed = wraith.buffers.list()
assert(#listed == 1 and listed[1].terminal == true)
assert(not pcall(wraith.buffers.set_lines, shell, 0, -1, {"typed"}))
assert(not pcall(wraith.terminals.open, {name="x", mystery=true}))
assert(not pcall(wraith.terminals.open, {scrollback=100001}))
local plain = wraith.buffers.create({lines={"text"}})
assert(not pcall(wraith.terminals.restart, plain))
assert(not pcall(wraith.terminals.send, shell, ""))
assert(not pcall(wraith.windows.open, shell, {kind="float", position="center", width_ratio=0.5}))
assert(not pcall(wraith.windows.open, shell, {kind="float", position="center", width_ratio=1.5, height_ratio=0.5}))
wraith.windows.open(shell, {kind="float", position="center", width_ratio=0.7, height_ratio=0.6, focus=true})
wraith.windows.open(shell, {position="right", width_ratio=0.4})
assert(not pcall(wraith.terminals.text, {}, function() end))
`
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	runtime, err := openAt(t.Context(), directory, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	manifest := runtime.Manifest()
	for _, mutation := range manifest.Surface {
		if _, err := runtime.Surfaces().Apply(mutation); err != nil {
			t.Fatal(err)
		}
	}
	buffer, err := runtime.Surfaces().Buffer(manifest.Surface[0].ID)
	if err != nil || buffer.Terminal == nil || len(buffer.Terminal.Command) != 2 || buffer.Terminal.Directory != "/tmp" || buffer.Terminal.Scrollback != 500 {
		t.Fatalf("the buffer does not carry what its shell runs: %+v %v", buffer, err)
	}
	index := runtime.Surfaces().Index()
	if len(index.Windows) != 2 {
		t.Fatalf("windows on the shell: %+v", index.Windows)
	}
}
