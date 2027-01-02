package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestAPackageThatTakesTooLongKeepsNoOtherFromLoading, be it before or after the first package that has to be installed.
func TestAPackageThatTakesTooLongKeepsNoOtherFromLoading(t *testing.T) {
	for name, missing := range map[string]string{"all there": "", "one to install": `off[#off + 1] = { "file:///nowhere/gone.wraith" }`} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			offline(t, a)
			root := t.TempDir()
			for folder, source := range map[string]string{"slow": "while true do end", "next": `wraith.commands.create("came", function() end)`} {
				path := filepath.Join(root, folder+".wraith", "lua", folder, "init.lua")
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("return { setup = function() "+source+" end }"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ready := shipped(t, a, strings.Replace(only("none"), "require(", fmt.Sprintf(`%s
off[#off + 1] = { dir = "%s/slow.wraith", main = "slow", opts = {}, priority = 20 }
off[#off + 1] = { dir = "%s/next.wraith", main = "next", opts = {}, priority = 10 }
require(`, missing, root, root), 1))
			runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				err := settled(ctx, loop, func() bool {
					return slices.ContainsFunc(a.pluginManifest.Commands, func(c plugin.Command) bool { return c.Name == "came" })
				})
				if err != nil {
					return fmt.Errorf("the next one did not load: %w, notice %q", err, a.notice)
				}
				loop(func() tea.Cmd { return a.runCommand("/shroud") })
				return settled(ctx, loop, func() bool { return strings.Contains(a.View(), "took too long") })
			})
		})
	}
}
