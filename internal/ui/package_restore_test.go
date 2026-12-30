package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// putsBack is a package that puts files back when the user asks, and has a tool that would like to.
const putsBack = `
local function restore()
 wraith.files.restore({}, function(ctx)
  local found = ctx.data.result
  wraith.notify(ctx.data.ok and "back "..table.concat(found.back, ",").." left "..table.concat(found.left, ",") or ctx.data.error.code..": "..ctx.data.error.message)
 end)
end
wraith.commands.create("back", restore)
wraith.tools.register("back", { description = "put files back", inline = true, parameters = { type = "object", properties = {} },
 run = function(ctx)
  wraith.files.restore({}, function(answer) wraith.invocation.finish(ctx.invocation.id, answer.data.error.message) end)
 end })`

// TestAPackagePutsTheFilesOfATurnBack once the reply is written, and learns what became of each. the assistant is told
// by the workspace, whatever the package does with the answer.
func TestAPackagePutsTheFilesOfATurnBack(t *testing.T) {
	a, _ := changing(t, putsBack)
	file := filepath.Join(a.Directory, "notes.txt")
	holds := func(want string) error {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			return errors.New("the file holds " + string(data) + ", not " + want)
		}
		return nil
	}
	if err := os.WriteFile(file, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}

	runWorkspace(t, a, put(a, "notes.txt", "two"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		says := func(want string) error {
			if err := settled(ctx, loop, func() bool { return strings.HasPrefix(a.notice, want) }); err != nil {
				return errors.New(a.notice + ", not " + want)
			}
			return nil
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && len(answers(a)) == 1 }); err != nil {
			return err
		}

		loop(func() tea.Cmd { a.busy = true; return a.runCommand("back") })
		if err := says("putting files back · opens when"); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("back") })
		if err := errors.Join(says("busy: files are being put back already"), holds("two")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			for _, waiting := range a.pluginQueries {
				if _, limited := waiting.context.Deadline(); limited {
					t.Error("a long reply would end the wait")
				}
			}
			return nil
		})
		loop(func() tea.Cmd { a.busy = false; return nil })
		if err := errors.Join(says("back notes.txt left "), holds("one")); err != nil {
			return err
		}
		told := a.Session.Messages[len(a.Session.Messages)-1]
		if told.Role != "notice" || !strings.HasSuffix(told.Content, "before the last turn that changed any. files restored: notes.txt") {
			return errors.New("the assistant is told " + told.Content)
		}

		rows := len(a.Session.Messages)
		loop(func() tea.Cmd { return a.runCommand("back") })
		if err := says("back  left "); err != nil || len(a.Session.Messages) != rows {
			return errors.Join(err, errors.New("a restore of nothing"))
		}
		loop(func() tea.Cmd { return put(a, "notes.txt", "three") })
		if err := settled(ctx, loop, func() bool { return !a.busy && len(answers(a)) == 2 }); err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte("the user's own"), 0o600); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("back") })
		return errors.Join(says("back  left notes.txt"), holds("the user's own"))
	})
}

// TestFilesStayWhenNobodyMayPutThemBack: a tool, a package that is gone, and a step that fails.
func TestFilesStayWhenNobodyMayPutThemBack(t *testing.T) {
	for name, says := range map[string]string{"tool": "a tool, hook or gate cannot put files back", "unloaded": "", "failed": "unfinished: file undo: "} {
		t.Run(name, func(t *testing.T) {
			a, seen := changing(t, putsBack)
			file := filepath.Join(a.Directory, "notes.txt")
			runWorkspace(t, a, put(a, "notes.txt", "two"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return !a.busy && len(answers(a)) == 1 }); err != nil {
					return err
				}
				switch name {
				case "tool":
					<-seen
					loop(func() tea.Cmd { a.toolCalls = 0; return calls(a, "back", "{}") })
					return sent(ctx, seen, says)
				case "unloaded":
					loop(func() tea.Cmd { a.busy = true; return a.runCommand("back") })
					if err := settled(ctx, loop, func() bool { return len(a.deferred) == 1 }); err != nil {
						return err
					}
					loop(func() tea.Cmd { a.plugins.Surfaces().RevokeOwner("config"); a.busy = false; return nil })
					return settled(ctx, loop, func() bool { return len(a.deferred) == 0 && a.historyWork == nil })
				}
				history := filepath.Join(a.Store.Root, "file-history")
				if err := os.Chmod(history, 0o500); err != nil {
					return err
				}
				defer os.Chmod(history, 0o700)
				loop(func() tea.Cmd { return a.runCommand("back") })
				return settled(ctx, loop, func() bool { return strings.HasPrefix(a.notice, says) })
			})
			if data, err := os.ReadFile(file); err != nil || string(data) != "two" {
				t.Fatalf("the file holds %q, %v; %s", data, err, a.notice)
			}
		})
	}
}

// TestAPackageHearsOfFilesWhoseConversationIsGone once the user cleared it in the middle: which were put back, without
// the private value in a name. the next one can be asked for.
func TestAPackageHearsOfFilesWhoseConversationIsGone(t *testing.T) {
	for name, c := range map[string]struct{ phase, says string }{
		"at once":     {"prepare", "cancelled: the conversation went on · file undo stopped · kept as is: wraith::TARGET.txt"},
		"put back":    {"finish", "cancelled: the conversation went on · files restored: wraith::TARGET.txt"},
		"failed step": {"prepare", "unfinished: stopped · check /file-recovery"},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := changing(t, putsBack)
			a.environmentCommand("set TARGET=private.example", false)
			a.popup = nil
			if err := os.WriteFile(filepath.Join(a.Directory, "private.example.txt"), []byte("one"), 0o600); err != nil {
				t.Fatal(err)
			}
			plays(t, a, put(a, "wraith::TARGET.txt", "two"), "the change", func() bool { return !a.busy && len(answers(a)) == 1 })
			history := filepath.Join(a.Store.Root, "file-history")
			if name == "failed step" {
				if err := os.Chmod(history, 0o500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(history, 0o700)
			}
			cleared := false
			plays(t, a, a.runCommand("back"), "the answer", func() bool {
				if work := a.historyWork; !cleared && work != nil && work.undo != nil && work.phase != nil && work.phase.kind == c.phase {
					a.runCommand("clear")
					cleared = true
				}
				return strings.Contains(a.notice, ": ") || strings.HasPrefix(a.notice, "back ")
			})
			if a.notice != c.says {
				t.Fatalf("%q, not %q", a.notice, c.says)
			}
			os.Chmod(history, 0o700)
			plays(t, a, a.runCommand("back"), "another answer", func() bool { return strings.HasPrefix(a.notice, "back  left ") })
		})
	}
}
