package vim

import (
	"strings"
	"testing"
)

func (m *Macros) input(b *Buffer, keys string) {
	for _, key := range typed(keys) {
		text := key
		if len(key) > 1 {
			text = ""
		}
		m.Key(b, key, text)
	}
}

// TestMacrosTypeKeysAgain as nvim does, up to the first key that fails.
func TestMacrosTypeKeysAgain(t *testing.T) {
	const text = "one two three\nfour five six\nab\n\nseven (x) nine"
	for _, tt := range []struct{ keys, want string }{
		{"QaA;[esc]jq@a", "one two three;\nfour five six;\nab\n\nseven (x) nine"},
		{"QaI- [esc]jq9@a", "- one two three\n- four five six\n- ab\n- \n- seven (x) nine"},
		{"Qaxjq@a@@2@@", "ne two three\nour five six\nb\n\neven (x) nine"},
		{"Qaxf q9@a", "netwothree\nfour five six\nab\n\nseven (x) nine"},
		{"Qaxwq99@a", "ne wo hree\nour ive ix\nb\n\neven x ine"},
		{"Qaxeq99@a", "n tw thre\nfou fiv si\na\n\nseve x nin"},
		{"Qacwx[esc]wq3@a", "x x x\nx five six\nab\n\nseven (x) nine"},
		{"Qadi(q9@aggx", "ne two three\nfour five six\nab\n\nseven () nine"},
		{"/e[enter]Qar_nq9@a", "on_ two thr__\nfour fiv_ six\nab\n\ns_v_n (x) nin_"},
		{"Qa/ive[enter]xq9@a", "one two three\nfour fve six\nab\n\nseven (x) nine"},
		{"Qa[ctrl+v]jI|[esc]jjq9@a", "|one two three\n|four five six\n|ab\n|\nseven (x) nine"},
		{"QaxqQbj@aqgg3@b", "ne two three\nur five six\nb\n\nseven (x) nine"},
		{"Qaxxuq@a", "ne two three\nfour five six\nab\n\nseven (x) nine"},
		{"Qaq9@ax", "ne two three\nfour five six\nab\n\nseven (x) nine"},
		{"Q1Q[esc]@1x", "ne two three\nfour five six\nab\n\nseven (x) nine"},
	} {
		b := normal(text)
		m := &Macros{}
		m.input(b, tt.keys)
		if b.String() != tt.want || b.Pending+b.Count != "" || m.Recording() != "" {
			t.Errorf("%s: %q with %q%q left", tt.keys, b.String(), b.Count, b.Pending)
		}
	}
}

// TestAMacroIsOneStepOfUndo and leaves the dot its last change. text is never typed as commands.
func TestAMacroIsOneStepOfUndo(t *testing.T) {
	b, m := normal("a\nb\nc\nd"), &Macros{}
	enter := func(keys string) { m.input(b, keys) }
	enter("QaA1[esc]I2[esc]jq2@a")
	if b.String() != "2a1\n2b1\n2c1\nd" {
		t.Fatalf("typed %q", b.String())
	}
	if enter("."); b.String() != "2a1\n2b1\n2c1\n2d" {
		t.Fatalf("the dot left %q", b.String())
	}
	if enter("uu"); b.String() != "2a1\nb\nc\nd" {
		t.Fatalf("undo left %q", b.String())
	}

	enter("Qb")
	b.Mode = "insert"
	enter("dd[esc]q")
	before := b.String()
	if enter("@b"); b.String() != before {
		t.Fatalf("typed text ran as commands: %q", b.String())
	}
	if enter("@z"); b.Notice != "there is no macro z" {
		t.Fatalf("a macro that is not there said %q", b.Notice)
	}
}

// TestAMacroThatNeverFailsIsStopped when it calls itself, and when the text grows without end.
func TestAMacroThatNeverFailsIsStopped(t *testing.T) {
	for _, keys := range []string{"Qa0@aq@a", "QaVyPP@aq@a"} {
		b, m := normal("some text"), &Macros{}
		m.input(b, keys)
		if !strings.Contains(b.Notice, "was stopped") || b.Mode != "normal" || len(b.Text) > 2*maxMacroText {
			t.Errorf("%s ended with %d characters in %s: %s", keys, len(b.Text), b.Mode, b.Notice)
		}
	}
}
