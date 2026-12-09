package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/editor"
)

func TestStagedEditReplacesOnlyItsOriginalPendingCommand(t *testing.T) {
	for _, name := range []string{"saved", "cancelled", "empty", "changed", "inserted", "unacknowledged", "restarted"} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			id, p := liveShell(t, a, "side")
			path, command, err := editor.Stage(filepath.Join(a.Paths.Data, "snippets"), "sh", "printf original")
			if err != nil {
				t.Fatal(err)
			}
			p.Path, p.Pending, p.Language = path, command, "sh"
			origin := &stagedEdit{PTY: p.PTY, Shell: id, Path: path, Pending: command}
			f, err := editor.Prepare(a.Paths.Cache, ".sh", command)
			if err != nil {
				t.Fatal(err)
			}
			if name != "cancelled" {
				content := "printf edited"
				if name == "empty" {
					content = " \n\t"
				}
				if err := os.WriteFile(f.Path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}

			switch name {
			case "changed":
				p.Pending = "printf newer"
			case "inserted":
				p.Pending = ""
			case "unacknowledged":
				p.PasteID = "in-flight"
			case "restarted":
				a.restartShell(id)
				p = a.shells[id]
				t.Cleanup(p.PTY.Close)
			}
			pending := p.Pending
			a.finishEdit(editedMsg{Kind: "staged", Language: "sh", File: f, Staged: origin})
			if name == "saved" {
				if p.Pending != "printf edited" || len(a.shells) != 1 {
					t.Fatalf("edit staged in wrong place: %q %s", p.Pending, a.notice)
				}
				data, err := os.ReadFile(p.Path)
				if err != nil || string(data) != "printf edited" {
					t.Fatalf("edited source not staged: %q %v", data, err)
				}
			} else if p.Pending != pending || p.Path != path {
				t.Fatalf("stale or cancelled edit changed pending payload: %q %s", p.Pending, a.notice)
			}
			if name != "saved" && name != "cancelled" {
				if _, err := os.Stat(f.Path); err != nil {
					t.Fatalf("rejected edit not retained: %v", err)
				}
			}
		})
	}
}

func TestStagedEditWaitsForPasteAcknowledgement(t *testing.T) {
	a := fixture(t)
	id, p := liveShell(t, a, "scratch")
	path, _, err := editor.Stage(a.Paths.Cache, "sh", "printf original")
	if err != nil {
		t.Fatal(err)
	}
	p.Path, p.Pending, p.Language, p.PasteID = path, "printf original", "sh", "in-flight"
	if cmd := a.editStaged(id); cmd != nil || a.editing || !strings.Contains(a.notice, "acknowledgement") {
		t.Fatalf("unacknowledged insertion entered editor: %s", a.notice)
	}
	if p.PasteID != "in-flight" {
		t.Fatal("edit cleared pending acknowledgement")
	}
}
