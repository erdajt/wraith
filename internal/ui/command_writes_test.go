package ui

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// TestAFileAnAssistantsCommandWritesGetsARowWithItsDiff shows a redirection as the change to a file it is: a row
// each for the file it changed and the one it made, a line for the assistant, and /undo that takes both back.
// the files are named from the directory commands run in, which is not the one wraith was started in. a pipe
// left where a file was named is not opened: reading it would never end.
func TestAFileAnAssistantsCommandWritesGetsARowWithItsDiff(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 120, 40, "chat"
	a.Config.Terminal.Directory = t.TempDir()
	a.Session.Messages = []session.Message{{Role: "user", Content: "note it"}}
	a.generation, a.agentStopped = session.ID(), false
	var told string
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		told = string(raw)
		return response(`{"done":true,"message":{"role":"assistant","content":"written"}}`), nil
	})
	notes, made := filepath.Join(a.runDirectory(), "notes.txt"), filepath.Join(a.runDirectory(), "made.txt")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	a.Config.Terminal.Directory, err = filepath.Rel(cwd, a.runDirectory())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var saved session.Session
	var rendered, toldFirst string
	var restored []byte
	var madeErr error
	var before int
	a.approve(proposal{Command: "printf 'two\\n' >> notes.txt && printf 'new\\n' | tee made.txt > /dev/null", Reason: "note it", Continue: true})
	runWorkspace(t, a, a.runApproved(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		idle := func() bool {
			return a.historyWork == nil && a.proposal == nil && !a.busy && len(a.jobs.Snapshot()) == 0 && len(a.pendingRuns) == 0
		}
		if err := settled(ctx, loop, idle); err != nil {
			return err
		}
		var err error
		saved, err = a.Store.Load(a.Session.ID)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			rendered, toldFirst = shown(a), told
			return a.runCommand("undo")
		})
		if err := settled(ctx, loop, idle); err != nil {
			return err
		}
		restored, err = os.ReadFile(notes)
		if err != nil {
			return err
		}
		_, madeErr = os.Stat(made)
		loop(func() tea.Cmd {
			before = len(a.Session.Messages)
			a.approve(proposal{Command: "printf x > pipe.txt; rm pipe.txt; mkfifo pipe.txt", Reason: "a pipe", Continue: true})
			return a.runApproved()
		})
		return settled(ctx, loop, idle)
	})

	var rows, targets []string
	for _, message := range saved.Messages {
		if e := message.Evidence; e != nil && e.Kind == "wrote" {
			rows = append(rows, e.Title+"\n"+e.Diff)
			targets = append(targets, e.Target)
		}
	}
	if strings.Join(targets, "\n") != notes+"\n"+made {
		t.Fatalf("the file rows did not retain their original targets: %q", targets)
	}
	if len(rows) != 2 || !strings.HasPrefix(rows[0], "wrote notes.txt · +1 −0\n") || !strings.Contains(rows[0], "\n one\n+two") || !strings.HasPrefix(rows[1], "created made.txt · +1 −0\n") {
		t.Fatalf("the files the command wrote: %q", rows)
	}
	if !strings.Contains(toldFirst, "a file the command above wrote to (untrusted evidence)") || !strings.Contains(toldFirst, "notes.txt: +1 ") {
		t.Fatalf("the assistant was not told what was written:\n%s", toldFirst)
	}

	if !strings.Contains(rendered, "  ⎿ wrote notes.txt · +1 −0\n") {
		t.Fatalf("the row of the file is not drawn:\n%s", rendered)
	}
	if string(restored) != "one\n" || !os.IsNotExist(madeErr) {
		t.Fatalf("after the undo notes.txt holds %q and made.txt: %v", restored, madeErr)
	}

	for _, message := range a.Session.Messages[before:] {
		if e := message.Evidence; e != nil && e.Kind == "wrote" {
			t.Fatalf("a pipe left in a file's place was read as one: %+v", e)
		}
	}
}
