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
	a.agentStopped = false
	check := func(body, notice, command, footer int, text string) {
		t.Helper()
		g := a.geometry()
		prompt := 27
		if footer >= 0 {
			prompt = 26
		}
		if g.body.y != 1 || g.body.height != body || g.prompt.y != prompt || g.noticeRow != notice || g.commandRow != command || g.footerRow != footer {
			t.Fatalf("unexpected rows: %+v", g)
		}
		if text != "" && !strings.Contains(ansi.Strip(a.View()), text) {
			t.Fatalf("missing %q", text)
		}
	}
	check(26, -1, -1, -1, "")
	a.Config.Tips = true
	check(25, -1, 26, -1, "/help help")
	a.Config.Tips, a.commandMode, a.command = false, true, "settings"
	check(25, -1, 26, -1, ":settings▏")
	a.commandMode, a.searchMode, a.command = false, true, "needle"
	check(25, -1, 26, -1, "/needle▏")
	a.searchMode, a.notice = false, "cannot read file"
	check(25, 26, -1, -1, "cannot read file")
	a.held = &question{label: "file read"}
	check(25, 26, -1, -1, "file read waiting · cannot read file")
	a.loading = true
	check(25, 26, -1, -1, "loading model · test-model")
	a.held = nil
	a.busy, a.phase, a.queued = true, "writing", []string{"next"}
	check(25, 26, -1, -1, "cannot read file · 1 queued · "+workingText[0]+" writing")
	a.busy, a.loading, a.held, a.notice = false, false, nil, ""
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "footer"})
	check(25, -1, -1, 29, "")
	if row := strings.Split(ansi.Strip(a.View()), "\n")[29]; strings.TrimSpace(row) != "" {
		t.Fatal("empty footer owner did not reserve a blank row")
	}
	a.Config.Tips, a.notice = true, "error"
	check(23, 24, 25, 29, "error")
	a.plugins.Surfaces().RevokeOwner("config")
	a.reconcileSurfaces()
	a.Config.Tips, a.notice = false, ""
	check(26, -1, -1, -1, "")
}

func TestWorkspaceNoticeUsesShownOwnerInsideBackgroundWork(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.Config.Tips, a.notice = 100, 30, false, ""
	a.agentStopped = false
	other := &conversation{Session: session.New("background-model"), busy: true, phase: "background work", notice: "background error", label: "helper"}
	a.background = map[string]*conversation{"helper": other}
	check := func(body int, want string) {
		t.Helper()
		a.within(other, func() tea.Cmd {
			g := a.geometry()
			if g.body.height != body {
				t.Fatalf("background state changed shown geometry: %+v", g)
			}
			notice, _, _ := a.workspaceNotice(a.Config.Palette(), false)
			if got := ansi.Strip(notice); got != want {
				t.Fatalf("shown notice = %q, want %q", got, want)
			}
			if g.noticeRow >= 0 && other.popup == nil {
				row := strings.TrimSpace(strings.Split(ansi.Strip(a.View()), "\n")[g.noticeRow])
				if row != ansi.Truncate(want, a.width-4, "…") {
					t.Fatalf("painted notice = %q, want %q", row, want)
				}
			}
			return nil
		})
	}
	check(26, "")
	other.busy, other.notice = false, ""
	a.busy, a.phase = true, "shown work"
	check(25, ansi.Strip(a.workingMark(a.workingFrame(a.shown.busy), a.Config.Palette()))+" shown work")
	a.busy, a.notice = false, "shown error"
	check(25, "shown error")
	a.notice, a.loading = "", true
	check(25, "⠋ loading model · test-model")
	other.busy, other.notice = true, "background error"
	a.notice = "4 characters copied"
	for _, width := range []int{50, 100} {
		a.width, a.busy = width, false
		check(25, "4 characters copied · ⠋ loading model · test-model")
		a.busy = true
		check(25, "4 characters copied · "+workingText[0]+" shown work")
		a.loading = false
		check(25, "4 characters copied · "+workingText[0]+" shown work")
		a.loading = true
	}
	a.width, a.notice, a.queued = 50, strings.Repeat("x", 100), []string{"one", "two"}
	check(25, strings.Repeat("x", 31)+"… · 2 queued · "+workingText[0]+" shown work")
	for _, notice := range []string{"4 characters copied", strings.Repeat("x", 100)} {
		a.notice = notice
		formatted, _, _ := a.workspaceNotice(a.Config.Palette(), true)
		row := ansi.Truncate(ansi.Strip(formatted), a.width-4, "…")
		if !strings.HasPrefix(row, ansi.Truncate(notice, 32, "…")) || !strings.Contains(row, "2 queued") || strings.Contains(row, workingText[0]) {
			t.Fatalf("fading lost feedback or queued count: %q", row)
		}
	}
	a.width = 100
	check(25, strings.Repeat("x", 81)+"… · 2 queued · "+workingText[0]+" shown work")
	a.notice = a.phase
	check(25, workingText[0]+" shown work · 2 queued")
	a.agentStopped, a.notice, a.width, a.loading = true, strings.Repeat("x", 100), 50, false
	check(25, strings.Repeat("x", 31)+"… · 2 queued")
	a.phase = a.notice
	check(25, strings.Repeat("x", 31)+"… · 2 queued")
	other.held = &question{label: "read approval"}
	check(25, strings.Repeat("x", 31)+"… · 2 queued · helper · read approval waiting")
	a.notice = ""
	check(25, "helper · read approval waiting · 2 queued")
	other.held = nil
	a.agentStopped, a.notice, a.width = false, "", 100
	a.queued = nil
	a.busy, a.notice, other.busy, other.notice = false, "", false, ""
	a.loading, other.held = false, &question{label: "read approval"}
	check(25, "helper · read approval waiting")
	other.held, other.popup = nil, &menu{Kind: "read"}
	check(25, "helper · request waiting")
	a.lent = other
	check(26, "")
	a.lent, other.popup = nil, nil
	check(26, "")
}

func TestMinimumWorkspaceGivesInactiveRowsBackToPromptAndActivity(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.Config.Tips, a.notice = 50, 18, false, ""
	a.Config.Appearance.PromptMaxLines = 100
	a.Prompt.Set(strings.Repeat("line\n", 30))
	a.surfaceRegions = map[string]plugin.SurfaceRegion{"activity": {ID: "activity", Slot: "activity", Order: 1, Lines: []string{"one", "two", "three", "four", "five", "six"}}}
	if g := a.geometry(); g.prompt.y != 6 || g.prompt.height != 12 || g.promptText.height != 10 || g.body.height != 5 || g.activityRows != 0 {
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
	if g := a.geometry(); g.prompt.y != 8 || g.activityRows != 2 || g.activityRow != 6 || g.body.height != 5 {
		t.Fatalf("bounded activity: %+v", g)
	}
}

func TestCompletionStaysAboveActiveChromeAndBottomPrompt(t *testing.T) {
	for _, colon := range []bool{false, true} {
		a := fixture(t)
		a.width, a.height, a.Config.Tips, a.notice = 50, 18, false, ""
		a.Prompt.Set("/mod")
		last := 14
		if colon {
			a.commandMode, a.command = true, "mod"
			last = 13
		}
		box := a.completionFrame()
		rows := strings.Split(ansi.Strip(a.View()), "\n")
		if len(box) == 0 || !strings.Contains(rows[last], strings.TrimSpace(ansi.Strip(box[len(box)-1]))) {
			t.Fatalf("completion covered input: %q", rows[14:])
		}
		if !strings.HasPrefix(rows[16], " /mod") || !strings.HasPrefix(rows[15], "─") || colon && !strings.HasPrefix(rows[14], "  :mod▏") {
			t.Fatal("completion overwrote bottom draft")
		}
	}
}

// TestALongNoticeIsReadWhole over up to three rows where there is room, and beside work in one row.
func TestALongNoticeIsReadWhole(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.Config.Tips = 80, 24, false
	a.notice = "nothing is sent · " + strings.Repeat("word ", 20) + "init.lua:3: the end"
	body, bottom := a.geometry().body.height, a.geometry().chromeTop
	view := strings.Join(strings.Fields(ansi.Strip(a.View())), " ")
	if !strings.Contains(view, a.notice) {
		t.Fatalf("the notice is cut:\n%s", ansi.Strip(a.View()))
	}
	a.notice = strings.Repeat("word ", 200)
	if rows := a.longNotice(); len(rows) != 3 || !strings.HasSuffix(rows[2], "…") {
		t.Fatalf("a notice without end takes %q", rows)
	}
	a.Config.Appearance.PromptMaxLines = 20
	a.Prompt.Set(strings.Repeat("draft\n", 30))
	if g := a.geometry(); g.body.y+g.body.height > g.noticeRow {
		t.Fatalf("the notice covers the conversation above a tall prompt: %+v", g)
	}
	a.Prompt.Set("")
	a.busy = true
	if g := a.geometry(); a.longNotice() != nil || g.body.height != body+1 || g.chromeTop != bottom+1 {
		t.Fatalf("beside work the notice has more than a row: %+v", g)
	}
}
