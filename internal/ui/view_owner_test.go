package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func TestViewKeepsShownHistoryAndMouseOwnershipInsideBackgroundWork(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 100, 30
	a.Session.Messages = []session.Message{{Role: "user", Content: "shown prompt wraith::TARGET"}, {Role: "assistant", Content: "shown answer"}}
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "shown-value"}}, nil)
	shown := a.shown
	other := &conversation{Session: session.New("background-model"), popup: &menu{Title: "background-only popup"}}
	other.Session.Messages = []session.Message{{Role: "user", Content: "background-only wraith::TARGET"}}
	other.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "background-value"}}, nil)

	a.within(other, func() tea.Cmd {
		view := ansi.Strip(a.View())
		if a.conversation != other {
			t.Fatal("View did not restore the background actor")
		}
		if !strings.Contains(view, "shown prompt shown-value") || !strings.Contains(view, "shown answer") || strings.Contains(view, "background-only") || strings.Contains(view, "background-value") {
			t.Fatal("View borrowed the background history, private bindings or popup")
		}
		found := false
		for _, pane := range a.mouseFrame {
			if pane.owner != shown || pane.session != shown.Session.ID {
				t.Fatal("painted mouse receipt mixed shown and background ownership")
			}
			for _, row := range pane.rows {
				if row.source.section == "body" && row.source.message == 0 {
					found = row.user == workspaceMessageID(shown.Session, 0)
				}
			}
		}
		if !found {
			t.Fatal("shown prompt lost its exact mouse edit target")
		}
		return nil
	})
	if a.conversation != shown {
		t.Fatal("background scope did not restore the shown actor")
	}
}
