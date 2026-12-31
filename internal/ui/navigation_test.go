package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/session"
)

func TestCountedTranscriptMotions(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "assistant", Content: strings.Repeat("line\n", 300)}}
	a.focus, a.follow, a.offset = "chat", false, 150

	for _, step := range []struct {
		keys   string
		offset int
	}{{"10k", 140}, {"1k", 139}, {"100k", 39}, {"10j", 49}, {"1G", 0}, {"30G", 29}, {"999999j", 0}} {
		a.key(key(step.keys))
		want := step.offset
		if step.keys == "999999j" {
			want = len(a.transcript(max(10, a.mainWidth()-5))) - 1
		}

		if a.chatCursor != want {
			t.Fatalf("%s: got %d, want %d", step.keys, a.chatCursor, want)
		}
	}

	a.key(key("gg"))

	if a.offset != 0 || a.follow {
		t.Fatal("batched gg did not reach the beginning")
	}
}

func TestNormalQuitDoesNotConsumeInsertOrShellInput(t *testing.T) {
	a := fixture(t)
	a.key(key("q"))

	if a.Prompt.String() != "q" {
		t.Fatal("insert q was consumed")
	}

	a.Prompt.Mode = "normal"
	if cmd := a.key(key("q")); cmd != nil || !strings.Contains(a.notice, "unsent draft") {
		t.Fatal("normal q discarded an unsent draft")
	}
	a.Prompt.Set("")
	a.Prompt.Mode = "normal"
	cmd := a.key(key("q"))
	if cmd == nil {
		t.Fatal("normal q did not quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("expected quit message")
	}
}

func TestBatchedNormalMotionsDoNotInsertDigits(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("one\ntwo\nthree")
	a.Prompt.Mode = "normal"
	a.key(key("10k"))

	if a.Prompt.String() != "one\ntwo\nthree" {
		t.Fatal("motion inserted text")
	}
}

func TestSlashSearchFollowsFocusedSurface(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("alpha beta alpha")
	a.Prompt.Mode, a.Prompt.Pos = "normal", 0
	a.key(key("/"))
	a.key(key("beta"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})

	if a.Prompt.Pos != 6 || a.Prompt.Search != "beta" || a.search != "" {
		t.Fatal("prompt search escaped its buffer")
	}

	a.Session.Messages = []session.Message{{Role: "user", Content: "needle"}, {Role: "assistant", Content: strings.Repeat("answer\n", 50)}}
	a.focus = "chat"
	a.key(key("/"))
	a.key(key("needle"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})

	if a.search != "needle" || a.Prompt.Search != "beta" || a.follow {
		t.Fatal("transcript search changed prompt search")
	}
}

func TestCountedMenuNavigationClampsToTheList(t *testing.T) {
	a := fixture(t)
	a.popup = &menu{Kind: "pins", Title: "exact pins", Items: []item{{"1 · one", "0", ""}, {"2 · two", "1", ""}}}

	a.key(key("10j"))

	if a.popup.Index != 1 {
		t.Fatal("count did not clamp to last block")
	}

	a.key(key("100k"))

	if a.popup.Index != 0 {
		t.Fatal("count did not clamp to first block")
	}
}

func TestConversationParagraphIndentAndWordMotions(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.follow = false
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "   alpha beta\n\nsecond paragraph"}}
	a.chatCursor = 1
	a.chatColumn = 8
	a.key(key("^"))

	if a.chatColumn != 3 {
		t.Fatalf("indent motion: %d", a.chatColumn)
	}

	a.key(key("w"))

	if a.chatColumn != 9 {
		t.Fatalf("word motion: %d", a.chatColumn)
	}

	a.key(key("b"))

	if a.chatColumn != 3 {
		t.Fatal("b opened blocks instead of moving")
	}

	a.key(key("}"))

	if a.chatCursor != 2 {
		t.Fatalf("paragraph motion: %d", a.chatCursor)
	}
}

// TestTranscriptTextObjectsAreCopied without a change to the draft or the mode.
func TestTranscriptTextObjectsAreCopied(t *testing.T) {
	a := fixture(t)
	a.Config.Clipboard = nil
	a.Session.Messages = []session.Message{{Role: "assistant", Content: `call run(first, "the second") now`}}
	a.focus = "chat"
	a.key(key("ggjf("))
	for keys, want := range map[string]string{
		"yi(": `first, "the second"`, `ya"`: ` "the second"`, "yiw": "(", "vlohy": "n(f",
	} {
		row, column := a.chatCursor, a.chatColumn
		a.key(key(keys))
		if got := string(a.Prompt.Register); got != want || a.chatMotionPending != "" || a.focus != "chat" {
			t.Errorf("%s copied %q with %q pending", keys, got, a.chatMotionPending)
		}
		a.chatCursor, a.chatColumn = row, column
	}
}

// TestASearchAfterYInTheConversationIsASearch, not a motion whose words are motions too.
func TestASearchAfterYInTheConversationIsASearch(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "one two\n\nthree four"}}
	a.focus = "chat"
	a.key(key("ggjy/four"))
	if !a.searchMode || a.command != "four" || a.chatMotionPending != "" {
		t.Fatalf("search %t for %q with %q pending", a.searchMode, a.command, a.chatMotionPending)
	}
}

// TestTranscriptFindsAreRepeated with the last one of the window, also by a yank.
func TestTranscriptFindsAreRepeated(t *testing.T) {
	a := fixture(t)
	a.Config.Clipboard = nil
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "one.two.three.four"}}
	a.focus = "chat"
	a.key(key("ggj0f."))
	start := a.chatColumn
	for _, step := range []struct {
		keys   string
		column int
	}{{";", 4}, {",", 0}, {"2;", 10}, {"9;", 10}, {"0t.", -1}, {";", 3}} {
		if a.key(key(step.keys)); a.chatColumn != start+step.column {
			t.Fatalf("%s leads to %d, want %d", step.keys, a.chatColumn-start, step.column)
		}
	}
	if a.key(key("y;")); string(a.Prompt.Register) != "o.three" || a.chatMotionPending != "" {
		t.Fatalf("copied %q", string(a.Prompt.Register))
	}
}

// TestPromptPagesByHalfOfWhatIsShown in normal mode, and types or edits nothing with the same keys.
func TestPromptPagesByHalfOfWhatIsShown(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.Config.Appearance.PromptMaxLines = 80, 40, 8
	text := strings.Repeat("line\n", 30)
	a.Prompt.Set(text)
	a.Prompt.Mode, a.Prompt.Pos = "normal", 0
	for _, step := range []struct {
		key tea.KeyType
		row int
	}{{tea.KeyCtrlD, 4}, {tea.KeyCtrlD, 8}, {tea.KeyCtrlU, 4}, {tea.KeyCtrlF, 12}, {tea.KeyCtrlU, 8}} {
		a.key(tea.KeyMsg{Type: step.key})
		if row := strings.Count(string(a.Prompt.Text[:a.Prompt.Pos]), "\n"); row != step.row {
			t.Fatalf("%s leads to line %d, want %d", tea.KeyMsg{Type: step.key}, row, step.row)
		}
	}
	a.key(key("2"))
	a.key(tea.KeyMsg{Type: tea.KeyCtrlD})
	if row := strings.Count(string(a.Prompt.Text[:a.Prompt.Pos]), "\n"); row != 16 {
		t.Fatalf("a count leads to line %d", row)
	}
	a.key(key("d"))
	a.key(tea.KeyMsg{Type: tea.KeyCtrlD})
	a.key(key("i"))
	a.key(tea.KeyMsg{Type: tea.KeyCtrlU})
	if a.Prompt.String() != text || a.Prompt.Mode != "insert" {
		t.Fatalf("a page key edited the draft, now in %s", a.Prompt.Mode)
	}
}

// TestUndoBringsBackTheDraftThatHistoryReplaced while it was still being typed.
func TestUndoBringsBackTheDraftThatHistoryReplaced(t *testing.T) {
	a := fixture(t)
	a.inputHistory, a.inputIndex = []string{"sent before"}, -1
	a.key(key("a draft"))
	a.key(tea.KeyMsg{Type: tea.KeyUp})
	if a.Prompt.String() != "sent before" {
		t.Fatalf("history shows %q", a.Prompt.String())
	}
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	if a.key(key("u")); a.Prompt.String() != "a draft" {
		t.Fatalf("undo left %q", a.Prompt.String())
	}
}

// TestAnInsertBegunInTheConversationIsRepeated like one begun in the prompt.
func TestAnInsertBegunInTheConversationIsRepeated(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("draft")
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	a.key(key("d"))
	a.focus = "chat"
	a.key(key("i"))
	a.key(key("ab"))
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	if a.key(key("0.")); a.Prompt.String() != "abdrafabt" || a.focus != "prompt" {
		t.Fatalf("%s holds %q", a.focus, a.Prompt.String())
	}
}

// TestPromptRepeatsAChange through mappings too, and takes the letters after i and a in a selection as arguments.
func TestPromptRepeatsAChange(t *testing.T) {
	a := fixture(t)
	a.Config.Keymaps = []keymap.Binding{
		{Mode: "prompt.normal", Keys: "Q", Input: "."}, {Mode: "prompt.normal", Keys: "w", Action: "noop"},
		{Mode: "prompt.visual", Keys: "w", Action: "noop"}, {Mode: "prompt.visual", Keys: "p", Action: "noop"},
	}
	var err error
	if a.keymaps, err = a.buildKeymaps(a.Config); err != nil {
		t.Fatal(err)
	}
	a.Prompt.Set("one two three")
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	a.key(key("0ciwx"))
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	for _, k := range []string{"e", ".", "e", "Q"} {
		a.key(key(k))
	}
	if a.Prompt.String() != "x x x" {
		t.Fatalf("repeated as %q", a.Prompt.String())
	}
	a.key(key("vi"))
	if mode := a.inputMode(); mode != "prompt.argument" {
		t.Fatalf("a text object is awaited in %s", mode)
	}
	a.key(key("pd"))
	if a.Prompt.String() != "" {
		t.Fatalf("the paragraph left %q", a.Prompt.String())
	}
}
