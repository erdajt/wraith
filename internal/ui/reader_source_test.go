package ui

import (
	"encoding/json"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
)

func TestPreviewRetainsSourceControlsWithoutExecutingThem(t *testing.T) {
	source := "\x1b[31m\x1b]52;c;intrusion\a\r\x00\x7f\u0085\u202e\t界é👩‍💻\n"
	for _, kind := range []string{"single", "diff", "draft"} {
		t.Run(kind, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.Config.Clipboard = 160, 24, nil
			switch kind {
			case "single":
				a.showPreview("question-preview", "source", source)
			case "diff":
				a.showDiff("source", strings.ReplaceAll(source, "\x00", ""), source)
			case "draft":
				draftsCommands(a).startDrafts(nil)
				arguments, err := json.Marshal(map[string]string{"command": source})
				if err != nil {
					t.Fatal(err)
				}
				a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Index: 0, Name: "request_command", Arguments: string(arguments)}}}})
				a.refreshDrafts(a.drafts)
				a.inspectDraft(draftRef{attempt: a.drafts.attempt, field: "/command"})
			}
			m := a.previewMenu()
			if m == nil || a.inputReader().Buffer.String() != source {
				t.Fatal("preview changed canonical source")
			}
			frame := strings.Join(a.previewFrame(m), "\n")
			for _, control := range []string{"\x1b]52;", "\r", "\x00", "\x7f", "\u0085", "\u202e"} {
				if strings.Contains(frame, control) {
					t.Fatalf("source control reached terminal: %q", control)
				}
			}
			for _, notation := range []string{"^[[31m", "^[]52;c;intrusion^G^M^@^?<0085><202e>", "界é👩‍💻"} {
				if !strings.Contains(ansi.Strip(frame), notation) {
					t.Fatalf("missing inert source notation %q", notation)
				}
			}
			if kind == "diff" && (!m.Preview.changed[0][0] || !m.Preview.changed[1][0]) {
				t.Fatal("control-only change vanished from diff")
			}
			a.feedInput("ggVGy")
			if string(a.Prompt.Register) != source {
				t.Fatalf("yank copied display notation: %q", string(a.Prompt.Register))
			}
			a.previewKey(m, key("/\x1b]52;c;intrusion\a"))
			footer := a.previewFrame(m)[a.height-1]
			if strings.Contains(footer, "\x1b]52;") || strings.ContainsRune(footer, '\a') {
				t.Fatal("search footer emitted source controls")
			}
			a.previewKey(m, tea.KeyMsg{Type: tea.KeyEnter})
			if a.inputReader().Buffer.Pos != len([]rune("\x1b[31m")) {
				t.Fatal("search did not navigate canonical controls")
			}
		})
	}
}

func TestReaderHighlightsCanonicalCellsInClippedViewport(t *testing.T) {
	a := fixture(t)
	p := a.Config.Palette()
	source := "a\u202e\t界éz"
	r := newReader(source)
	r.Buffer.Pos, r.Buffer.Anchor, r.Buffer.Mode = 6, 1, "visual"
	frame := r.lines(6, 1, p)[0]
	if ansi.StringWidth(frame) != 6 || ansi.Strip(frame) != "> 界éz" || !strings.Contains(frame, color(p.Second, true)) {
		t.Fatalf("clipped source selection or cursor shifted: %q", frame)
	}
	r.Buffer.Mode, r.Buffer.Search = "normal", "\u202e\t界"
	frame = r.lines(6, 1, p)[0]
	if !strings.Contains(frame, color(p.Warn, true)) || ansi.Strip(frame) != "> 界éz" {
		t.Fatal("left-edge search range was not clipped to source cells")
	}
	for _, query := range []string{"a", "202e", "^"} {
		r.Buffer.Search = query
		if strings.Contains(r.lines(6, 1, p)[0], color(p.Warn, true)) {
			t.Fatalf("offscreen or notation-only query highlighted: %q", query)
		}
	}
	r.Buffer.Mode, r.Buffer.Pos, r.Buffer.Search = "insert", len(r.Buffer.Text), ""
	if frame := r.lines(6, 1, p)[0]; ansi.StringWidth(frame) != 6 || ansi.Strip(frame) != " 界éz " {
		t.Fatalf("insert cursor at source end escaped viewport: %q", frame)
	}
	styled := styledSurfaceLine(source, 0, []plugin.SurfaceSpan{
		{Start: plugin.SurfacePosition{Column: 2}, End: plugin.SurfacePosition{Column: 3}, Style: plugin.SurfaceStyle{Foreground: "accent"}},
		{Start: plugin.SurfacePosition{Column: 3}, End: plugin.SurfacePosition{Column: 4}, Style: plugin.SurfaceStyle{Foreground: "warn"}},
	}, p)
	if ansi.Strip(styled) != "a<202e> 界éz" || !strings.Contains(styled, surfaceStyle(" ", plugin.SurfaceStyle{Foreground: "accent"}, p)) || !strings.Contains(styled, surfaceStyle("界", plugin.SurfaceStyle{Foreground: "warn"}, p)) {
		t.Fatal("typed styles used different source cell widths")
	}
	for _, test := range []struct {
		text, source, query string
		offset, left, right int
	}{
		{"界EéZ", "界EéZ", "É", 0, 3, 4},
		{"a^[[31mz", "a\x1b[31mz", "\x1b", 0, 1, 3},
		{"a^[[31mz", "a\x1b[31mz", "^[", 0, 0, 0},
		{"> 界éz", source, "\u202e\t界", 6, 0, 4},
	} {
		got := highlightMatches(test.text, test.query, p, searchSource{test.source, test.offset})
		want := test.text
		if test.left < test.right {
			want = highlightRange(test.text, test.left, test.right, p.Warn, p)
		}
		if got != want {
			t.Fatalf("canonical match highlighted wrong cells: %q", got)
		}
	}
}

func BenchmarkReaderDenseSearch(b *testing.B) {
	r := newReader(strings.Repeat("a", modeltool.MaxArguments))
	r.Buffer.Search, r.Buffer.Pos = "a", len(r.Buffer.Text)-1
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r.lines(80, 1, palette{})
	}
}
