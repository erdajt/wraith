package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// fileTools registers a tool whose reply holds a file of the user's, and names the file, and one that leaves
// the change of a file to the workspace.
const fileTools = `wraith.tools.register("peek",{
 description="read a file",inline=true,free_text=true,
 parameters={type="object",additionalProperties=false,required={"path"},properties={path={type="string"}}},
 run=function(ctx)
  local path=ctx.data.directory.."/"..ctx.data.arguments.path
  wraith.invocation.finish(ctx.invocation.id,{text="holds: "..wraith.fs.read(path).data,summary="read "..ctx.data.arguments.path,read={path=path}})
 end
})
` + putTool

// readable loads the two tools into a conversation that works in a directory of its own, with a file to read.
func readable(t *testing.T, mode string) (*App, <-chan string) {
	t.Helper()
	a := pluginFixture(t, fileTools)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.width, a.height = 120, 40
	a.Config.Execution.Mode = mode
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	if err := os.WriteFile(filepath.Join(a.Directory, "notes.txt"), []byte("the plan"), 0600); err != nil {
		t.Fatal(err)
	}
	return a, modelCalls(a, func(string) string { return "noted" })
}

// peek has the assistant call the reading tool; fresh starts a new turn.
func peek(a *App, fresh bool) tea.Cmd {
	if fresh {
		a.generation = session.ID()
	}
	a.agentStopped, a.streamStopped, a.toolCalls = false, false, 0
	return calls(a, "peek", `{"path":"notes.txt"}`)
}

// questioned waits until the conversation shows a question of one kind.
func questioned(ctx context.Context, loop func(func() tea.Cmd), a *App, kind string) error {
	return settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == kind })
}

// TestAReadIsAStepTheUserApprovesInManualMode gives the assistant nothing of a file until the user allows it,
// shows them what would be shared, and asks no more in a turn they allowed to read. a turn after it asks again.
func TestAReadIsAStepTheUserApprovesInManualMode(t *testing.T) {
	a, seen := readable(t, "manual")
	var early, preview string
	again := false
	runWorkspace(t, a, peek(a, true), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := questioned(ctx, loop, a, "read"); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			select {
			case early = <-seen:
			default:
			}
			a.readAction("view")
			preview = a.popup.Preview.readers[0].Buffer.String()
			a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})
			if a.popup == nil || a.popup.Kind != "read" {
				return nil
			}
			return a.readAction("turn")
		})
		if err := sent(ctx, seen, "holds: the plan"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return peek(a, false) })
		if err := sent(ctx, seen, "holds: the plan"); err != nil {
			return errors.New("a second read of a turn allowed to read was held back")
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return peek(a, true) })
		if err := questioned(ctx, loop, a, "read"); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			again = true
			a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})
			return nil
		})
		return nil
	})
	if early != "" || preview != "holds: the plan" {
		t.Fatalf("before the answer the assistant was sent %q and the user shown %q", early, preview)
	}
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if !again || len(answers(a)) != 2 || !a.agentStopped || !strings.Contains(last.Content, "the user declined the read of notes.txt; you were given nothing of the file.") {
		t.Fatalf("asked again %t, %d replies kept, the conversation ends with %q", again, len(answers(a)), last.Content)
	}
}

// TestAutoModeReadsUnaskedUntilSharingIsTurnedOff shares a file a tool read without a question in auto mode,
// and asks there too once the user has turned sharing off.
func TestAutoModeReadsUnaskedUntilSharingIsTurnedOff(t *testing.T) {
	a, seen := readable(t, "auto")
	runWorkspace(t, a, peek(a, true), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "holds: the plan"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.Config.Execution.AutoShare = "off"
			return peek(a, true)
		})
		return questioned(ctx, loop, a, "read")
	})
	if len(answers(a)) != 1 {
		t.Fatalf("with sharing off the read went through unasked: %d replies", len(answers(a)))
	}
}

// TestBlocksModeKeepsWhatAToolAsksForInTheConversationUntilTheUserOpensIt takes no focus in blocks mode: a
// read and a change wait as the last row; enter opens the read and /pending opens the change.
func TestBlocksModeKeepsWhatAToolAsksForInTheConversationUntilTheUserOpensIt(t *testing.T) {
	a, seen := readable(t, "blocks")
	file := filepath.Join(a.Directory, "notes.txt")
	var rows []string
	open := func(loop func(func() tea.Cmd)) {
		loop(func() tea.Cmd {
			lines := a.transcript(a.chatWidth())
			rows = append(rows, lines[len(lines)-1].Section+" "+a.waits)
			a.openHeld(false)
			if a.popup != nil {
				rows = append(rows, "opened unasked")
			}
			a.focus, a.chatCursor = "chat", -1
			a.ensureChatCursor()
			if a.offered() != nil {
				return a.runCommand("pending")
			}
			return a.chatKey(tea.KeyMsg{Type: tea.KeyEnter})
		})
	}
	runWorkspace(t, a, peek(a, true), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.quiet() }); err != nil {
			return err
		}
		open(loop)
		if err := questioned(ctx, loop, a, "read"); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.readAction("allow") })
		if err := sent(ctx, seen, "holds: the plan"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return put(a, "notes.txt", "the new plan") })
		if err := settled(ctx, loop, func() bool { return a.quiet() }); err != nil {
			return err
		}
		open(loop)
		if err := questioned(ctx, loop, a, "change"); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.changeAction("apply") })
		return sent(ctx, seen, "wrote notes.txt")
	})
	now, _ := os.ReadFile(file)
	if strings.Join(rows, " | ") != "waiting read notes.txt | waiting put notes.txt · +1 −1" || string(now) != "the new plan" {
		t.Fatalf("the rows that waited: %q, the file holds %q", rows, now)
	}
}

// TestARowThatWaitsOutlivesAChangeOfModeAndNotAReloadOfTheTools keeps the question of a read through a change
// of mode, and drops question and row, telling the assistant, when the tools that made the call are gone.
func TestARowThatWaitsOutlivesAChangeOfModeAndNotAReloadOfTheTools(t *testing.T) {
	a, seen := readable(t, "blocks")
	waited := func() bool { return a.quiet() }
	runWorkspace(t, a, peek(a, true), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, waited); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.Config.Execution.Mode = "manual"
			return nil
		})
		loop(func() tea.Cmd { return a.openRow() })
		if err := questioned(ctx, loop, a, "read"); err != nil {
			return errors.New("the question did not outlive the change of mode")
		}
		loop(func() tea.Cmd { return a.readAction("allow") })
		if err := sent(ctx, seen, "holds: the plan"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.Config.Execution.Mode = "blocks"
			return peek(a, true)
		})
		if err := settled(ctx, loop, waited); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.made().runtime = nil
			return nil
		})
		return settled(ctx, loop, func() bool { return a.made() == nil })
	})
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if a.held != nil || a.quiet() || a.popup != nil || !a.agentStopped || !strings.Contains(last.Content, "the call to peek was dropped before the user decided on it") {
		t.Fatalf("held %t, row %q, the conversation ends with %q", a.held != nil, a.waits, last.Content)
	}
}
