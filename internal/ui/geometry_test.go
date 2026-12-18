package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func TestWorkspaceReservesOnlyOccupiedLowerRows(t *testing.T) {
	a := pluginFixture(t, "")
	a.width, a.height, a.Config.Tips, a.notice = 100, 30, false, ""
	check := func(body, notice, command, footer int, text string) {
		t.Helper()
		g := a.geometry()
		if g.body.y != 1 || g.body.height != body || g.prompt.y != 29 || g.noticeRow != notice || g.commandRow != command || g.footerRow != footer {
			t.Fatalf("unexpected rows: %+v", g)
		}
		if text != "" && !strings.Contains(ansi.Strip(a.View()), text) {
			t.Fatalf("missing %q", text)
		}
	}
	check(28, -1, -1, -1, "")
	a.Config.Tips = true
	check(27, -1, 28, -1, "/help help")
	a.Config.Tips, a.commandMode, a.command = false, true, "settings"
	check(27, -1, 28, -1, ":settings▏")
	a.commandMode, a.searchMode, a.command = false, true, "needle"
	check(27, -1, 28, -1, "/needle▏")
	a.searchMode, a.notice = false, "cannot read file"
	check(27, 28, -1, -1, "cannot read file")
	a.held = &question{label: "file read"}
	check(27, 28, -1, -1, "file read waiting · cannot read file")
	a.loading = true
	check(27, 28, -1, -1, "loading model · test-model")
	a.busy, a.phase, a.queued = true, "writing", []string{"next"}
	check(27, 28, -1, -1, "writing · 1 queued")
	a.busy, a.loading, a.held, a.notice = false, false, nil, ""
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "footer"})
	check(27, -1, -1, 28, "")
	if row := strings.Split(ansi.Strip(a.View()), "\n")[28]; strings.TrimSpace(row) != "" {
		t.Fatal("empty footer owner did not reserve a blank row")
	}
	a.Config.Tips, a.notice = true, "error"
	check(25, 26, 27, 28, "error")
	a.plugins.Surfaces().RevokeOwner("config")
	a.reconcileSurfaces()
	a.Config.Tips, a.notice = false, ""
	check(28, -1, -1, -1, "")
}

func TestWorkspaceNoticeUsesShownOwnerInsideBackgroundWork(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.Config.Tips, a.notice = 100, 30, false, ""
	other := &conversation{Session: session.New("background-model"), busy: true, phase: "background work", notice: "background error", label: "helper"}
	a.background = map[string]*conversation{"helper": other}
	check := func(body int, want string) {
		t.Helper()
		a.within(other, func() tea.Cmd {
			if g := a.geometry(); g.body.height != body {
				t.Fatalf("background state changed shown geometry: %+v", g)
			}
			if got := ansi.Strip(a.workspaceNotice(a.Config.Palette())); got != want {
				t.Fatalf("shown notice = %q, want %q", got, want)
			}
			return nil
		})
	}
	check(28, "")
	other.busy, other.notice = false, ""
	a.busy, a.phase = true, "shown work"
	check(27, "⠋ shown work")
	a.busy, a.notice = false, "shown error"
	check(27, "shown error")
	a.notice, a.loading = "", true
	check(27, "⠋ loading model · test-model")
	a.loading, other.held = false, &question{label: "read approval"}
	check(27, "helper · read approval waiting")
	other.held, other.popup = nil, &menu{Kind: "read"}
	check(27, "helper · request waiting")
	a.lent = other
	check(28, "")
	a.lent, other.popup = nil, nil
	check(28, "")
}

func TestMinimumWorkspaceGivesInactiveRowsBackToPromptAndActivity(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.Config.Tips, a.notice = 50, 18, false, ""
	a.Config.Appearance.PromptMaxLines = 100
	a.Prompt.Set(strings.Repeat("line\n", 30))
	a.surfaceRegions = map[string]plugin.SurfaceRegion{"activity": {ID: "activity", Slot: "activity", Order: 1, Lines: []string{"one", "two", "three", "four", "five", "six"}}}
	if g := a.geometry(); g.prompt.y != 6 || g.prompt.height != 12 || g.body.height != 5 || g.activityRows != 0 {
		t.Fatalf("maximum prompt: %+v", g)
	}
	a.View()
	control := a.promptFrame.controls[0]
	a.notice = "error"
	a.mouse(tea.MouseMsg{X: control.x, Y: control.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if a.focus != "prompt" || a.promptScroll.edge != 0 {
		t.Fatal("old prompt control scrolled or clicked through changed chrome")
	}
	if g := a.geometry(); g.prompt.y != 7 || g.prompt.height != 11 || g.noticeRow != 6 || g.body.height != 5 {
		t.Fatalf("active notice did not retain its row: %+v", g)
	}
	a.notice, a.Config.Appearance.PromptMaxLines = "", 8
	if g := a.geometry(); g.prompt.y != 10 || g.activityRows != 4 || g.activityRow != 6 || g.body.height != 5 {
		t.Fatalf("bounded activity: %+v", g)
	}
}

func TestCompletionStaysAboveActiveChromeAndBottomPrompt(t *testing.T) {
	for _, colon := range []bool{false, true} {
		a := fixture(t)
		a.width, a.height, a.Config.Tips, a.notice = 50, 18, false, ""
		a.Prompt.Set("/mod")
		last, want := 16, "/mod"
		if colon {
			a.commandMode, a.command = true, "mod"
			last, want = 15, "  :mod▏"
		}
		box := a.completionFrame()
		rows := strings.Split(ansi.Strip(a.View()), "\n")
		if len(box) == 0 || !strings.Contains(rows[last], strings.TrimSpace(ansi.Strip(box[len(box)-1]))) || !strings.HasPrefix(rows[last+1], want) {
			t.Fatalf("completion covered input: %q", rows[14:])
		}
		if !strings.HasPrefix(rows[17], "/mod") {
			t.Fatal("completion overwrote bottom draft")
		}
	}
}
