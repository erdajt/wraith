package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/variables"
)

// placer opens a shell and puts text on its line in one callback, and notes each answer.
const placer = `
local shell, query
local heard = {}
local function place(options)
 options.buffer = shell
 return wraith.terminals.paste(options, function(answer)
  local data = answer.data
  table.insert(heard, data.ok and data.result.status .. (data.result.reason and ": " .. data.result.reason or "") or data.error.code .. ": " .. data.error.message)
  wraith.status.set("heard", { text = table.concat(heard, " | ") })
 end)
end
wraith.commands.create("open", function() shell = wraith.terminals.open({ name = "work" }) wraith.windows.open(shell, { focus = true }) end)
wraith.commands.create("place", function(ctx)
 if not shell then shell = wraith.terminals.open({ name = "work" }) wraith.windows.open(shell, { focus = true }) end
 query = place({ text = ctx.argument })
end, "", { arguments = true })
wraith.commands.create("direct", function(ctx) place({ text = ctx.argument, direct = true }) end, "", { arguments = true })
wraith.commands.create("withdraw", function() wraith.workspace.cancel(query) wraith.status.set("withdrawn", { text = "yes" }) end)
wraith.commands.create("close", function() wraith.buffers.delete(shell) end)
wraith.commands.create("restart", function() wraith.terminals.restart(shell) end)
wraith.commands.create("type", function(ctx) wraith.terminals.send(shell, ctx.argument) end, "", { arguments = true })`

// placing runs steps against a workspace whose shells are name. heard is what the package was told so far.
func placing(t *testing.T, name string, work func(ctx context.Context, a *App, loop func(func() tea.Cmd), heard func() string) error) {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip(name + " is not installed")
	}
	t.Setenv("ZDOTDIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a := pluginFixture(t, placer)
	a.Config.Shell = []string{path}
	if name == "bash" {
		a.Config.Shell = []string{path, "--norc", "-i"}
	}
	a.width, a.height = 100, 30
	t.Cleanup(func() { dropShells(a) })
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return work(ctx, a, loop, func() string { return a.publishedValues()["init.lua"]["heard"].Text })
	})
}

// shows reports whether the only shell shows text.
func shows(a *App, text string) bool {
	for _, p := range a.shells {
		return strings.Contains(terminalText(p.Screen), text)
	}
	return false
}

// TestAPackagePlacesATextOnTheLineOfAShell in the callback that opened it, runs nothing, keeps what the user typed, and
// fills in private values.
func TestAPackagePlacesATextOnTheLineOfAShell(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	placing(t, "zsh", func(ctx context.Context, a *App, loop func(func() tea.Cmd), heard func() string) error {
		store := a.variableStore()
		state, err := store.Load(a.Directory, variables.Directory)
		if err != nil {
			return err
		}
		if _, err := store.Save(a.Directory, variables.Directory, state.Revision, "WORD='two words'\n"); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("place touch " + marker + " wraith::WORD") })
		if err := settled(ctx, loop, func() bool { return heard() == "inserted" && shows(a, "'two words'") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("place second") })
		if err := settled(ctx, loop, func() bool { return heard() == "inserted | occupied" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("place echo $(cat wraith::WORD)x wraith::GONE") })
		if err := settled(ctx, loop, func() bool { return strings.Contains(heard(), "refused: ") }); err != nil {
			return err
		}
		if strings.Contains(heard(), "two words") {
			t.Errorf("an error shows a value: %s", heard())
		}
		return nil
	})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("a placed text ran")
	}
}

// TestATextThatNoLineTookIsAnsweredOnce whether the package withdraws it, the terminal is closed, or the shell ends or
// is started again. until then the terminal takes no other text.
func TestATextThatNoLineTookIsAnsweredOnce(t *testing.T) {
	for act, told := range map[string]string{
		"withdraw": "cancelled\n",
		"restart":  "failed: the shell was restarted",
		"exit":     "failed: the shell",
		"close":    "failed: the terminal was closed",
	} {
		t.Run(act, func(t *testing.T) {
			placing(t, "zsh", func(ctx context.Context, a *App, loop func(func() tea.Cmd), heard func() string) error {
				loop(func() tea.Cmd { return a.runCommand("open") })
				if err := settled(ctx, loop, func() bool { return len(a.shells) == 1 }); err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.runCommand("type read -k1 held\n") })
				if err := settled(ctx, loop, func() bool { return shows(a, "read -k1 held") }); err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.runCommand("place late") })
				if err := settled(ctx, loop, func() bool { return len(a.pluginQueries) == 1 }); err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.runCommand("direct second") })
				if err := settled(ctx, loop, func() bool { return strings.HasPrefix(heard(), "busy: ") }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					if act != "exit" {
						return a.runCommand(act)
					}
					for _, p := range a.shells {
						p.PTY.Close()
					}
					return nil
				})
				if err := settled(ctx, loop, func() bool {
					for _, p := range a.shells {
						if act == "withdraw" && a.publishedValues()["init.lua"]["withdrawn"].Text != "" {
							_ = p.PTY.Write([]byte("x"))
						}
					}
					return strings.Contains(heard()+"\n", " | "+told)
				}); err != nil {
					t.Logf("heard %q", heard())
					return err
				}
				loop(func() tea.Cmd {
					for _, p := range a.shells {
						if p.PasteID != "" || p.Paste != nil {
							t.Error("the shell still waits")
						}
					}
					return nil
				})
				return nil
			})
		})
	}
}

// TestAShellThatCannotTellGetsNothingUnasked leaves the choice to the package, and refuses what would run or act there.
func TestAShellThatCannotTellGetsNothingUnasked(t *testing.T) {
	placing(t, "bash", func(ctx context.Context, a *App, loop func(func() tea.Cmd), heard func() string) error {
		for _, step := range []struct{ line, told string }{
			{"place echo hidden", "manual"},
			{"direct echo shown", "sent"},
			{"direct echo \x1b[201~", "refused: the text holds characters a terminal acts on; edit it first"},
		} {
			loop(func() tea.Cmd { return a.runCommand(step.line) })
			if err := settled(ctx, loop, func() bool { return strings.HasSuffix(heard(), step.told) }); err != nil {
				t.Logf("heard %q", heard())
				return err
			}
		}
		if err := settled(ctx, loop, func() bool { return shows(a, "echo shown") }); err != nil {
			return err
		}
		if shows(a, "hidden") {
			t.Error("a text nobody agreed to was written")
		}
		return nil
	})
}

// TestAReloadWithdrawsAText lets the shell go on without it and without a word to a package that is gone.
func TestAReloadWithdrawsAText(t *testing.T) {
	placing(t, "zsh", func(ctx context.Context, a *App, loop func(func() tea.Cmd), _ func() string) error {
		for _, step := range []struct {
			line string
			done func() bool
		}{
			{"open", func() bool { return len(a.shells) == 1 }},
			{"type read -k1 held\n", func() bool { return shows(a, "read -k1 held") }},
			{"place late", func() bool { return len(a.pluginQueries) == 1 }},
		} {
			loop(func() tea.Cmd { return a.runCommand(step.line) })
			if err := settled(ctx, loop, step.done); err != nil {
				return err
			}
		}
		loop(func() tea.Cmd {
			a.castAdrift()
			a.reconcileWorkspaceQueries(true)
			for _, p := range a.adrift {
				_ = p.PTY.Write([]byte("x"))
			}
			return nil
		})
		return settled(ctx, loop, func() bool {
			for _, p := range a.shells {
				if shows(a, "late") {
					t.Error("the withdrawn text is on the line")
				}
				return p.Paste == nil && p.PasteID == ""
			}
			return false
		})
	})
}
