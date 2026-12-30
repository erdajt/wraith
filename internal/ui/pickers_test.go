package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestResumePickerWarnsAndKeepsHealthyChatsSelectable(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "user", Content: "hello"}}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	healthy := a.Session.ID
	broken := session.ID()
	if err := os.WriteFile(filepath.Join(a.Paths.Data, "sessions", broken+".json.gz"), []byte("not a gzip stream"), 0600); err != nil {
		t.Fatal(err)
	}
	a.OpenSessions()
	if a.popup == nil || len(a.popup.Items) != 1 || !strings.Contains(a.popup.Hints, "unreadable") || !strings.Contains(a.notice, broken) {
		t.Fatal("damaged chat disabled picker or its warning was lost")
	}
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	if a.Session.ID != healthy || a.popup != nil {
		t.Fatal("healthy chat could not be resumed")
	}
}

func TestResumePickerSupportsArrowsVimAndSearch(t *testing.T) {
	a := fixture(t)

	for _, title := range []string{"alpha review", "beta review", "gamma notes"} {
		s := session.New("test-model")
		s.Title = title
		s.Messages = []session.Message{{Role: "user", Content: title}}

		if err := a.Store.Save(s); err != nil {
			t.Fatal(err)
		}
	}

	a.OpenSessions()
	a.key(tea.KeyMsg{Type: tea.KeyDown})

	if a.popup.Index != 1 {
		t.Fatal("down arrow ignored")
	}

	a.key(key("j"))
	a.key(key("k"))
	a.key(tea.KeyMsg{Type: tea.KeyUp})

	if a.popup.Index != 0 {
		t.Fatal("vim or arrow movement failed")
	}

	a.key(key("/"))
	a.key(key("beta"))

	if len(a.popup.Items) != 1 {
		t.Fatal("session filter failed")
	}

	a.key(tea.KeyMsg{Type: tea.KeyEnter})

	if a.Session.Title != "beta review" {
		t.Fatal("wrong session resumed")
	}
}

func TestResumeWithoutIDOpensPickerAndInvalidIDStartsFresh(t *testing.T) {
	a := fixture(t)
	old := a.Session.ID

	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}

	a.runCommand("resume")

	if a.popup == nil || a.popup.Kind != "sessions" {
		t.Fatal("resume did not open picker")
	}

	a.popup, a.busy = nil, true
	a.runCommand("resume invalid-id")

	if a.Session.ID != old || !a.busy || !strings.Contains(a.notice, "no saved chat has the id invalid-id") {
		t.Fatalf("a wrong id stopped the reply being written: %q", a.notice)
	}

	a.busy = false
	a.runCommand("resume invalid-id")

	if a.Session.ID == old || a.popup == nil || a.popup.Title != "invalid session id" {
		t.Fatal("invalid resume did not explain fresh chat")
	}

	if _, err := a.Store.Load(old); err != nil {
		t.Fatal("invalid resume removed old session")
	}
}
