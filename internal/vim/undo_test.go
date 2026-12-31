package vim

import "testing"

// TestOneUndoTakesBackOneChange with all the text typed in it, and redo brings all of it back.
func TestOneUndoTakesBackOneChange(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input []string
		after string
		steps []string
	}{
		{"an insert", []string{"A", "x", "enter", "y", "backspace", "z", "esc"}, "one twox\nz", []string{"one two"}},
		{"a changed word", []string{"c", "i", "w", "n", "e", "w", "esc"}, "new two", []string{"one two"}},
		{"an opened line", []string{"o", "x", "y", "esc"}, "one two\nxy", []string{"one two"}},
		{"two inserts", []string{"A", "x", "y", "esc", "I", "z", "esc"}, "zone twoxy",
			[]string{"one twoxy", "one two"}},
		{"a cursor key between", []string{"A", "x", "left", "y", "esc"}, "one twoyx", []string{"one twox", "one two"}},
		{"nothing typed", []string{"x", "i", "esc", "A", "esc"}, "ne two", []string{"one two"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := normal("one two")
			b.history = &history{}
			b.input(tt.input...)
			if b.String() != tt.after {
				t.Fatalf("typed %q", b.String())
			}
			for _, want := range tt.steps {
				if keys(b, "u"); b.String() != want {
					t.Fatalf("undo left %q, want %q", b.String(), want)
				}
			}
			for range tt.steps {
				b.input("ctrl+r")
			}
			if b.String() != tt.after {
				t.Fatalf("redo left %q", b.String())
			}
		})
	}
}

// TestTypingInTwoViewsUndoesInTheOrderItWasTyped keeps the insert of one view out of the step of another.
func TestTypingInTwoViewsUndoesInTheOrderItWasTyped(t *testing.T) {
	first := normal("one")
	first.history = &history{}
	second := first.NewView()
	first.input("A", "x")
	second.SyncText(first.String(), false)
	second.input("I", "y", "esc")
	first.SyncText(second.String(), false)
	first.input("z", "esc")

	for _, want := range []string{"yonex", "onex", "one"} {
		if keys(first, "u"); first.String() != want {
			t.Fatalf("undo left %q, want %q", first.String(), want)
		}
	}
}

// TestAStepEndsWithWhatIsNoKey keeps what is typed apart from a text set over it, and from what follows an insert
// that was ended from outside.
func TestAStepEndsWithWhatIsNoKey(t *testing.T) {
	b := normal("one")
	b.input("A", "x")
	b.Set("other")
	if b.input("esc", "u"); b.String() != "onex" {
		t.Fatalf("undo left %q of a text that was replaced", b.String())
	}

	b.input("A", "y")
	b.Mode = "normal"
	if b.input("0", "x", "u"); b.String() != "onexy" {
		t.Fatalf("undo left %q of an insert ended from outside", b.String())
	}
}

// input presses keys as a terminal reports them: only a printable key carries text.
func (b *Buffer) input(keys ...string) {
	for _, key := range keys {
		text := key
		if len(key) > 1 {
			text = ""
		}
		b.Key(key, text)
	}
}
