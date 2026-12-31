package ui

import (
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestProjectedReaderKeepsSourceSelectionAndViewport(t *testing.T) {
	p := fixture(t).Config.Palette()
	source := "\t界 first\nneedle é\nlast\n"
	r := newReader(source)
	projection := []int{0, -1, -1, 1, 2, 3}
	r.key(key("Vj"), 4)
	r.Offset = 1
	before := *r.Buffer
	var styled []int
	lines := r.projectedLines(24, 3, p, true, func(i int, text string) string {
		styled = append(styled, i)
		return ink(p.FG, expandTabs(text, 0))
	}, projection)
	if lines[0] != strings.Repeat(" ", 24) || lines[1] != lines[0] || !reflect.DeepEqual(styled, []int{1}) {
		t.Fatalf("padding acquired source styling: %q, source rows %v", lines, styled)
	}
	if !reflect.DeepEqual(*r.Buffer, before) || r.Offset != 1 || r.Follow || r.Buffer.String() != source || !reflect.DeepEqual(projection, []int{0, -1, -1, 1, 2, 3}) {
		t.Fatal("projected rendering changed canonical text, navigation or projection")
	}
	copied, exit := r.key(key("y"), 4)
	if exit || copied != "\t界 first\nneedle é\n" {
		t.Fatalf("yank copied display padding or lost source characters: %q", copied)
	}
	r.key(key("/last"), 4)
	r.key(tea.KeyMsg{Type: tea.KeyEnter}, 4)
	if r.Buffer.Pos != len([]rune("\t界 first\nneedle é\n")) {
		t.Fatal("search did not land on the canonical source position")
	}
	r.Offset = 1
	lines = r.projectedLines(24, 2, p, true, nil, projection)
	if r.Offset != 1 || strings.TrimSpace(strings.Join(lines, "")) != "" {
		t.Fatal("projected viewport followed an off-screen cursor")
	}
	if empty := r.projectedLines(24, 2, p, true, nil, []int{}); strings.TrimSpace(strings.Join(empty, "")) != "" {
		t.Fatal("empty projection rendered source rows")
	}
	ordinary := r.lines(24, 2, p)
	if !strings.Contains(ansi.Strip(strings.Join(ordinary, "\n")), "last") {
		t.Fatal("ordinary reader stopped following its cursor")
	}
}

func TestReaderSupportsSearchVisualYankAndReadOnlyMotions(t *testing.T) {
	r := newReader("   first\n\nneedle evidence\nlast")
	r.key(key("}"), 8)
	r.key(key("j^"), 8)
	r.key(key("v5l"), 8)
	copied, exit := r.key(key("y"), 8)
	if copied != "needle" || exit {
		t.Fatalf("yank %q", copied)
	}

	r.key(key("/"), 8)
	r.key(key("first"), 8)
	r.key(tea.KeyMsg{Type: tea.KeyEnter}, 8)

	if r.Buffer.Pos != 3 {
		t.Fatalf("search position %d", r.Buffer.Pos)
	}

	original := r.Buffer.String()
	r.key(key("dd"), 8)

	if r.Buffer.String() != original {
		t.Fatal("reader mutated text")
	}
}

// TestReaderCopiesTextObjects with y and in visual mode, and nothing else edits the text or leaves it.
func TestReaderCopiesTextObjects(t *testing.T) {
	text := "run(\"a b\", [c])\nnext\n\nlast"
	for keys, want := range map[string]string{
		"f(yi(": `"a b", [c]`, `ya"`: `"a b"`, "f[yi]": "c", "yap": "run(\"a b\", [c])\nnext\n\n",
		"f[vi]y": "c", "f[va(y": `("a b", [c])`, "y/ b": `run("a`, "f(vlohy": `n("`,
	} {
		r := newReader(text)
		copied, exit := r.key(key(keys), 8)
		if r.Buffer.Mode == "search" {
			copied, exit = r.key(tea.KeyMsg{Type: tea.KeyEnter}, 8)
		}
		if copied != want || exit || r.Buffer.String() != text {
			t.Errorf("%s copied %q, left %t", keys, copied, exit)
		}
	}
	r := newReader(text)
	copied, exit := r.key(key("vidaxaw"), 8)
	if copied != "" || exit || r.Buffer.Mode != "visual" || r.Buffer.String() != text {
		t.Fatalf("an object left %q in %s", r.Buffer.String(), r.Buffer.Mode)
	}
}

// TestReaderFindsWholeWordsAndRepeatsCharacterFinds, and marks no longer word that holds the one found.
func TestReaderFindsWholeWordsAndRepeatsCharacterFinds(t *testing.T) {
	r := newReader("cat category\nthe cat; so; it;")
	r.key(key("*"), 8)
	if r.Buffer.Pos != 17 {
		t.Fatalf("* leads to %d", r.Buffer.Pos)
	}
	p := fixture(t).Config.Palette()
	want := highlightRange("cat category", 0, 3, p.Warn, p)
	if marked := highlightMatches("cat category", r.Buffer.SearchQuery(), p); marked != want {
		t.Fatalf("marked %q", marked)
	}
	r.key(key("f;;"), 8)
	if r.Buffer.Pos != 24 {
		t.Fatalf("; leads to %d", r.Buffer.Pos)
	}
	r.key(key(">>.<<"), 8)
	if text := r.Buffer.String(); text != "cat category\nthe cat; so; it;" {
		t.Fatalf("edited %q", text)
	}
}

func TestSearchHighlightPreservesTextAndThemeColors(t *testing.T) {
	a := fixture(t)
	p := a.Config.Palette()
	source := "界 needle NEEDLE"
	result := highlightMatches(source, "needle", p)
	if ansi.Strip(result) != source || strings.Count(result, color(p.Warn, true)) < 2 {
		t.Fatalf("highlight damaged text: %q", result)
	}
}
