package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestSavedZshBlockIsInsertedWithoutAnExtraEnter(t *testing.T) {
	shell, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	t.Setenv("ZDOTDIR", t.TempDir())
	a := fixture(t)
	a.Config.Shell = []string{shell}
	marker := filepath.Join(t.TempDir(), "executed")
	command := "printf saved > " + editor.Quote(marker)
	file, err := editor.Prepare(a.Paths.Cache, ".sh", "printf original")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file.Path, []byte(command), 0600); err != nil {
		t.Fatal(err)
	}
	id, p := liveShell(t, a, "scratch")
	a.finishEdit(editedMsg{Kind: "block", Language: "sh", File: file})
	if p.PasteID == "" || p.Pending != command {
		t.Fatalf("save did not queue insertion: %s", a.notice)
	}
	deadline := time.After(3 * time.Second)
	for p.PasteID != "" {
		select {
		case event, ok := <-p.PTY.Pastes:
			a.Update(pasteMsg{ID: id, PTY: p.PTY, Event: event, Open: ok})
		case event, ok := <-p.PTY.Events:
			a.Update(terminalMsg{ID: id, PTY: p.PTY, Event: event, Open: ok})
		case <-deadline:
			t.Fatalf("saved command was not inserted: %s", a.notice)
		}
	}
	if p.Pending != "" || !strings.Contains(a.notice, "command inserted") {
		t.Fatalf("automatic insertion failed: %s", a.notice)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("saving the block executed it")
	}
	a.terminalKey(tea.KeyMsg{Type: tea.KeyEnter})
	if _, err := p.PTY.QueuePaste("printf next"); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case event := <-p.PTY.Pastes:
			if event.Status == "inserted" {
				data, err := os.ReadFile(marker)
				if err != nil || string(data) != "saved" {
					t.Fatalf("one enter did not execute: %q, %v", data, err)
				}
				return
			}
		case <-p.PTY.Events:
		case <-deadline:
			t.Fatal("shell did not return to its prompt")
		}
	}
}

func TestUncertainInsertionCannotBeRepeatedOrExecuted(t *testing.T) {
	a := fixture(t)
	id, p := liveShell(t, a, "scratch")
	p.Pending, p.PasteID = "printf retained", "pending"
	a.Update(pasteTimeoutMsg{Shell: id, PTY: p.PTY, ID: p.PasteID})
	for _, key := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyEsc}, {Type: tea.KeyRunes, Runes: []rune("r")}} {
		a.terminalKey(key)
		if p.Pending != "printf retained" || p.PasteID != "pending" || a.proposal != nil || len(a.jobs.Snapshot()) != 0 {
			t.Fatal("uncertain insertion was discarded, repeated or executed")
		}
	}
	a.pasted(pasteMsg{ID: id, PTY: p.PTY, Open: false})
	if p.PasteID == "" {
		t.Fatal("lost acknowledgement was treated as cancellation")
	}
	a.pasted(pasteMsg{ID: id, PTY: p.PTY, Open: true, Event: terminal.PasteEvent{ID: "pending", Status: "inserted"}})
	if p.Pending != "" || p.PasteID != "" || !strings.Contains(a.notice, "before cancellation") {
		t.Fatal("late insertion acknowledgement lost")
	}
}

func TestStalePasteEventsAndRestartPreserveSavedCommands(t *testing.T) {
	a := fixture(t)
	id, p := liveShell(t, a, "scratch")
	p.Pending, p.Path, p.Language, p.PasteID = "printf retained", "saved.sh", "sh", "old"
	a.restartShell(id)
	replacement := a.shells[id]
	t.Cleanup(replacement.PTY.Close)
	a.pasted(pasteMsg{ID: id, PTY: p.PTY, Open: true, Event: terminal.PasteEvent{ID: "old", Status: "inserted"}})
	a.Update(pasteTimeoutMsg{Shell: id, PTY: p.PTY, ID: "old"})
	if replacement.Pending != "printf retained" || replacement.Path != "saved.sh" || replacement.PasteID != "" {
		t.Fatal("stale event changed the replacement shell")
	}
}

func TestRestartRetainsSnippetWhenStartupFails(t *testing.T) {
	a := fixture(t)
	id, p := liveShell(t, a, "scratch")
	p.Pending, p.Path, p.Language, p.PasteID = "printf retained", "saved.sh", "sh", "uncertain"
	a.Config.Shell = []string{filepath.Join(t.TempDir(), "missing-shell")}
	a.restartShell(id)
	if failed := a.shells[id]; failed.PTY != nil || failed.Err == "" || failed.Pending != "printf retained" || failed.Path != "saved.sh" || failed.PasteID != "" {
		t.Fatal("failed restart discarded the saved snippet or hid the failure")
	}
	a.Config.Shell = []string{"/bin/sh", "-i"}
	a.restartShell(id)
	t.Cleanup(a.shells[id].PTY.Close)
	if a.shells[id].PTY == p.PTY || a.shells[id].Err != "" || a.shells[id].Pending != "printf retained" || a.shells[id].Path != "saved.sh" {
		t.Fatal("recovery lost the saved command")
	}
}

func TestSecondSavedSnippetCannotOverwritePendingInsertion(t *testing.T) {
	a := fixture(t)
	_, p := liveShell(t, a, "scratch")
	p.Pending, p.Path, p.Language = "printf first", "first.sh", "sh"
	file, err := editor.Prepare(a.Paths.Cache, ".sh", "printf original")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file.Path, []byte("printf second"), 0600); err != nil {
		t.Fatal(err)
	}
	a.finishEdit(editedMsg{Kind: "block", Language: "sh", File: file})
	if p.Pending != "printf first" || p.Path != "first.sh" || !strings.Contains(a.notice, "new snippet saved at") {
		t.Fatal("second save replaced the first pending command")
	}
	paths, err := filepath.Glob(filepath.Join(a.Paths.Data, "snippets", "*"))
	if err != nil || len(paths) != 1 {
		t.Fatal("second snippet was not retained")
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || string(data) != "printf second" {
		t.Fatal("retained snippet contents changed")
	}
}

func TestOccupiedIntegratedShellRetriesThroughTheEditor(t *testing.T) {
	shell, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	t.Setenv("ZDOTDIR", t.TempDir())
	a := fixture(t)
	a.Config.Shell = []string{shell}
	_, p := liveShell(t, a, "scratch")
	deadline := time.After(3 * time.Second)
	ready := false
	for !ready {
		select {
		case event := <-p.PTY.Pastes:
			ready = event.ID == "ready"
		case <-p.PTY.Events:
		case <-deadline:
			t.Fatal("shell integration did not start")
		}
	}
	p.Pending = "printf retained"
	a.terminalKey(tea.KeyMsg{Type: tea.KeyCtrlC})
	if p.Pending != "printf retained" || !strings.Contains(a.notice, "input interrupted") {
		t.Fatal("clearing shell input discarded the snippet")
	}
	a.terminalKey(tea.KeyMsg{Type: tea.KeyEnter})
	if p.PasteID == "" || p.Pending != "printf retained" {
		t.Fatalf("retry bypassed the shell's empty-buffer check: %s", a.notice)
	}
}
