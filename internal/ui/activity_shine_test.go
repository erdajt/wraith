package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestActivityShineMovesForegroundWithoutChangingSources(t *testing.T) {
	for _, background := range []string{"theme", "inherit"} {
		for _, width := range []int{50, 100} {
			a := fixture(t)
			a.width, a.height, a.busy, a.agentStopped = width, 30, true, false
			a.Config.Appearance.Background = background
			a.Session.Messages = []session.Message{{Role: "user", Content: "question"}}
			a.partial, a.phase = session.Message{Role: "assistant", Content: "answer"}, "abc界éxyz"
			a.notice = ""
			canonical := append([]rendered(nil), a.transcript(width-5)...)
			p := a.Config.Palette()
			var baseline *terminal.Screen
			for _, frame := range []int{3, 7, 8} {
				a.frame = a.workingSince + frame
				screen := terminal.NewScreen(width, a.height, 0)
				v := a.View()
				screen.Feed([]byte(strings.ReplaceAll(v, "\n", "\r\n")))
				rows := strings.Split(ansi.Strip(v), "\n")
				found := 0
				for y, row := range rows {
					at := strings.Index(row, a.phase)
					if at < 0 {
						continue
					}
					x := ansi.StringWidth(row[:at])
					found++
					base := p.Muted
					if y == a.geometry().noticeRow {
						base = p.Accent
					}
					first, fifth := base, p.FG
					if frame == 3 {
						first, fifth = p.FG, base
					} else if frame == 7 {
						fifth = p.Accent
					}
					if screen.Cells[y][x].Style.FG != color(first, false) || screen.Cells[y][x+5].Style.FG != color(fifth, false) || screen.Cells[y][x+3].Text != "界" || screen.Cells[y][x+3].Width != 2 || screen.Cells[y][x+5].Text != "é" {
						t.Fatalf("frame %d row %d lost literal sweep/grapheme positions", frame, y)
					}
					if frame == 7 && (screen.Cells[y][x+3].Style.FG != color(p.FG, false) || screen.Cells[y][x+2].Style.FG != color(p.Accent, false)) {
						t.Fatal("wide cluster or neighboring shoulder lost its highlight")
					}
					if baseline != nil {
						for offset := range 9 {
							before, after := baseline.Cells[y][x+offset], screen.Cells[y][x+offset]
							before.Style.FG = after.Style.FG
							if !reflect.DeepEqual(before, after) {
								t.Fatal("shine changed text, width, background or other cell attributes")
							}
						}
					}
				}
				if found != 2 || !reflect.DeepEqual(canonical, a.transcript(width-5)) {
					t.Fatalf("width=%d background=%s: found %d activity labels, canonical unchanged=%t", width, background, found, reflect.DeepEqual(canonical, a.transcript(width-5)))
				}
				baseline = screen
			}

			a.Config.Appearance.ActivityShine = false
			var previous string
			for _, frame := range []int{3, 8} {
				a.frame = a.workingSince + frame
				view := a.View()
				screen := terminal.NewScreen(width, a.height, 0)
				screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
				for y, row := range strings.Split(ansi.Strip(view), "\n") {
					if at := strings.Index(row, a.phase); at >= 0 {
						tint := p.Muted
						if y == a.geometry().noticeRow {
							tint = p.Accent
						}
						x := ansi.StringWidth(row[:at])
						if screen.Cells[y][x].Style.FG != color(tint, false) || screen.Cells[y][x+5].Style.FG != color(tint, false) {
							t.Fatal("disabled shine retained moving foreground")
						}
					}
				}
				if view == previous {
					t.Fatal("disabling shine stopped other response motion")
				}
				previous = view
			}
		}
	}
}

func TestActivityShineKeepsFeedbackCountsAndEllipses(t *testing.T) {
	for _, tt := range []struct {
		name, phase, notice string
		queued              bool
		x, frame            int
		literal             bool
	}{
		{"literal exact fit", strings.Repeat("x", 41) + "…", "", false, 47, 44, true},
		{"inserted wide clip", strings.Repeat("x", 40) + "界tail", "", false, 46, 43, false},
		{"queued literal", strings.Repeat("x", 30) + "…", "", true, 36, 33, true},
		{"queued wide clip", strings.Repeat("x", 29) + "界tail", "", true, 35, 32, false},
		{"hidden label", "abc界éxyz", strings.Repeat("feedback", 10), true, 2, 8, false},
		{"visible feedback", "abc界éxyz", "4 copied", true, 2, 8, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.busy, a.agentStopped, a.Config.Tips = 50, 30, true, false, false
			a.phase, a.notice = tt.phase, tt.notice
			if tt.queued {
				a.queued = []string{"next"}
			}
			var before *terminal.Screen
			for _, frame := range []int{0, tt.frame} {
				a.frame = a.workingSince + frame
				screen := terminal.NewScreen(a.width, a.height, 0)
				screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
				y := a.geometry().noticeRow
				if before != nil {
					cell, prior := screen.Cells[y][tt.x], before.Cells[y][tt.x]
					want := "…"
					if tt.notice != "" {
						want = tt.notice[:1]
					}
					if cell.Text != want {
						t.Fatalf("expected %q at checked cell, got %q", want, cell.Text)
					}
					if tt.literal {
						if cell.Text != "…" || cell.Style.FG != color(a.Config.Palette().FG, false) || prior.Style.FG != color(a.Config.Palette().Accent, false) {
							t.Fatal("literal source ellipsis was excluded from activity shine")
						}
					} else if !reflect.DeepEqual(cell, prior) {
						t.Fatal("inserted ellipsis or feedback acquired shine")
					}
					if tt.queued {
						row := ansi.Strip(screen.Lines(false, "", "")[y])
						at := strings.Index(row, "1 queued")
						if at < 0 {
							t.Fatal("queue count disappeared")
						}
						start := ansi.StringWidth(row[:at])
						if !reflect.DeepEqual(screen.Cells[y][start:start+8], before.Cells[y][start:start+8]) {
							t.Fatal("queue count acquired shine")
						}
					}
				}
				before = screen
			}
		})
	}
}

func TestActivityShinePreservesFadingFeedbackAndInactiveApproval(t *testing.T) {
	a, _, _ := firstEmblemPrompt(t, "hello", 24, 35)
	a.notice = "/retry copied"
	p := a.Config.Palette()
	for _, frame := range []int{3, 8} {
		a.frame = a.workingSince + frame
		view := a.View()
		if a.handoff == nil || !a.showHandoff() {
			t.Fatal("fixture lost the fading handoff")
		}
		notice, from, to := a.workspaceNotice(p, true)
		original := terminal.NewScreen(a.width, 1, 0)
		original.Feed([]byte(base(p, "  "+ink(p.Accent, ansi.Truncate(notice, a.width-4, "…")), a.width)))
		painted := terminal.NewScreen(a.width, a.height, 0)
		painted.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
		row := painted.Cells[a.geometry().noticeRow]
		for x := range a.width {
			if x >= from+2 && x < to+2 {
				continue
			}
			if !reflect.DeepEqual(row[x], original.Cells[0][x]) {
				t.Fatalf("fading shine changed feedback or hint at cell %d", x)
			}
		}
	}

	a.cancel()
	a.busy, a.handoff, a.notice = false, nil, ""
	a.proposal = &proposal{Title: "review command"}
	before := a.View()
	a.frame += 8
	if after := a.View(); after != before || !strings.Contains(ansi.Strip(after), "review command · waiting for approval") {
		t.Fatal("inactive approval acquired motion or lost its status")
	}
}
