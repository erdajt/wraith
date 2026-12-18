package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPromptViewportMeasuresVisibleRows(t *testing.T) {
	for _, tt := range []struct {
		name, text              string
		width, cap, pos, edge   int
		wantWidth, above, below int
		rows                    []string
	}{
		{"empty", "", 50, 6, 0, 0, 50, 0, 0, []string{" "}},
		{"full width", strings.Repeat("x", 50), 50, 6, 0, 0, 50, 0, 0, []string{strings.Repeat("x", 50)}},
		{"end cursor", strings.Repeat("x", 50), 50, 6, 50, 0, 50, 0, 0, []string{strings.Repeat("x", 50), " "}},
		{"bottom", "one\ntwo\nthree\nfour\nfive", 50, 2, 23, 0, 46, 3, 0, []string{"four", "five "}},
		{"top", "one\ntwo\nthree\nfour\nfive", 50, 2, 23, -1, 46, 0, 3, []string{"one", "two"}},
		{"middle", "one\ntwo\nthree\nfour\nfive", 50, 1, 8, 0, 42, 2, 2, []string{"three"}},
		{"bottom without moving cursor", "one\ntwo\nthree\nfour\nfive", 50, 2, 0, 1, 46, 3, 0, []string{"four", "five"}},
		{"wide rewrap", strings.Repeat("界", 50), 50, 1, 0, 0, 42, 0, 2, []string{strings.Repeat("界", 21)}},
		{"combining", strings.Repeat("e\u0301", 50), 50, 1, 100, 0, 40, 1, 0, []string{strings.Repeat("e\u0301", 10) + " "}},
		{"tiny width", "abc", 1, 1, 0, 0, 1, 0, 2, []string{"a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := fixture(t)
			a.Prompt.Set(tt.text)
			a.Prompt.Pos = tt.pos
			if tt.edge != 0 {
				a.scrollPrompt(tt.edge)
			}
			v := a.promptViewport(tt.width, tt.cap)
			var rows []string
			for _, row := range v.rows {
				rows = append(rows, ansi.Strip(row.text))
			}
			if !reflect.DeepEqual(rows, tt.rows) || v.width != tt.wantWidth || v.start != tt.above || v.total-v.start-v.height != tt.below {
				t.Fatalf("viewport %+v rows %q", v, rows)
			}
			if a.Prompt.String() != tt.text || a.Prompt.Pos != tt.pos || a.focus != "prompt" {
				t.Fatal("viewport changed canonical editor state")
			}
			if again := a.promptViewport(tt.width, tt.cap); &again.rows[0] != &v.rows[0] {
				t.Fatal("unchanged viewport rebuilt its cached rows")
			}
		})
	}
}

func TestPromptScrollKeepsPresentationChangesButFollowsEditorInput(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("one\ntwo\nthree\nfour\nfive")
	a.scrollPrompt(-1)
	for _, change := range []func(){
		func() { a.notice = "working" },
		func() { a.Config.Theme = "catppuccin-mocha" },
		func() { a.focus = "chat" },
		func() { a.focus = "prompt"; a.width = 80 },
	} {
		change()
		if v := a.promptViewport(a.width, 2); v.start != 0 {
			t.Fatal("presentation change discarded the chosen top edge")
		}
	}
	position := a.Prompt.Pos
	a.feedInput("<Right>")
	if v := a.promptViewport(50, 2); v.start != 3 || a.Prompt.Pos != position {
		t.Fatal("native motion at EOF did not resume follow without changing text")
	}
	for name, change := range map[string]func(*App){
		"text":          func(a *App) { a.Prompt.Text[0] = 'O' },
		"cursor":        func(a *App) { a.Prompt.Pos-- },
		"selection":     func(a *App) { a.Prompt.Mode, a.Prompt.Anchor = "visual", 1 },
		"query":         func(a *App) { a.Prompt.Search = "four" },
		"session":       func(a *App) { a.shown.Session.ID += "new" },
		"same id owner": func(a *App) { c := *a.shown; a.shown = &c },
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.Prompt.Set("one\ntwo\nthree\nfour\nfive")
			a.scrollPrompt(-1)
			change(a)
			a.promptViewport(50, 2)
			if a.promptScroll.edge != 0 {
				t.Fatal("changed semantic identity kept a manual viewport")
			}
		})
	}
}
