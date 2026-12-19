package ui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func TestNativeContextWithoutPluginsJumpsToItsSource(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.busy, a.agentStopped = 100, 30, true, false
	a.Session.Messages = []session.Message{{Role: "user", Content: "inspect\nwraith::TARGET"}, {Role: "assistant", Content: strings.Repeat("answer\n", 50)}}
	a.Prompt.Set("keep draft")
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	a.Config.Appearance.LatestUser = false
	without := a.geometry()
	a.Config.Appearance.LatestUser = true
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if a.plugins != nil || !strings.HasPrefix(rows[1], " › inspect wraith::TARGET") || a.geometry().contextRow != 1 {
		t.Fatal("native working strip missing without plugins")
	}
	with := a.geometry()
	if strings.Contains(rows[1], "private.example") || with.body.y != without.body.y+1 || with.prompt != without.prompt || with.promptText != without.promptText || with.footerRow != without.footerRow {
		t.Fatal("native context expanded a private value or displaced the bottom prompt")
	}
	before, focus := *a.conversationView, a.focus
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 4, 1)
	if !reflect.DeepEqual(before, *a.conversationView) || a.focus != focus {
		t.Fatal("native press changed navigation")
	}
	regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 4, 1)
	a.View()
	if a.follow || !a.jumpHold || a.selected != 0 || a.chatCursor != 0 || a.offset != 0 || a.rows[0].Message != 0 || a.rows[0].Section != "header" || a.Prompt.String() != "keep draft" {
		t.Fatal("native release did not reach exact source with draft retained")
	}

	for _, state := range []string{"idle", "approval", "stopped", "disabled", "removed"} {
		a.busy, a.agentStopped, a.Config.Appearance.LatestUser, a.held = true, false, true, nil
		switch state {
		case "idle":
			a.busy = false
		case "approval":
			a.held = &question{}
		case "stopped":
			a.agentStopped = true
		case "disabled":
			a.Config.Appearance.LatestUser = false
		case "removed":
			a.Session.Messages = a.Session.Messages[1:]
		}
		if a.geometry().contextRow != -1 || strings.Contains(ansi.Strip(a.View()), " › inspect") {
			t.Fatalf("native strip remained visible during %s", state)
		}
	}
	a.Session.Messages = []session.Message{{Role: "user"}}
	if region, native := a.contextRegion(); !native || region.Lines[0] != " › (empty prompt)" {
		t.Fatal("empty sent prompt disappeared")
	}
}

func TestNativeContextRejectsChangedSourceAndTransientOwner(t *testing.T) {
	for _, change := range []string{"source", "empty owner", "working"} {
		t.Run(change, func(t *testing.T) {
			a := pluginFixture(t, "")
			a.width, a.height, a.busy, a.agentStopped = 100, 30, true, false
			a.Session.Messages = []session.Message{{Role: "user", Content: strings.Repeat("x", 1100) + "a"}, {Role: "assistant", Content: strings.Repeat("answer\n", 50)}}
			a.Prompt.Set("retained draft")
			a.View()
			original, _ := a.contextRegion()
			regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 4, 1)
			switch change {
			case "source":
				a.Session.Messages[0].Content = strings.Repeat("x", 1100) + "b"
				current, _ := a.contextRegion()
				if current.Lines[0] != original.Lines[0] || current.Revision == original.Revision {
					t.Fatal("suffix-only edit did not change exact source identity")
				}
			case "empty owner":
				regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "context", Lines: []string{}})
				if a.geometry().contextRow != -1 {
					t.Fatal("empty plugin owner did not suppress native fallback")
				}
				a.Update(tick(time.Now()))
				a.plugins.Surfaces().RevokeOwner("config")
				a.reconcileSurfaces()
			case "working":
				a.busy = false
				a.Update(tick(time.Now()))
				a.busy = true
			}
			before, focus := *a.conversationView, a.focus
			regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 4, 1)
			if !reflect.DeepEqual(before, *a.conversationView) || focus != a.focus || a.Prompt.String() != "retained draft" {
				t.Fatal("retired native gesture changed navigation or draft")
			}
			a.View()
			regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 4, 1)
			regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 4, 1)
			if !a.jumpHold || a.selected != 0 {
				t.Fatal("fresh native frame did not restore navigation")
			}
		})
	}
}
