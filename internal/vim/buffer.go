package vim

import (
	"slices"
	"strings"
)

type snapshot struct {
	Text []rune
	Pos  int
}

type history struct {
	undo, redo []snapshot
	step       int
}

type Buffer struct {
	// Notice is what the last command line after : did, or why it did nothing
	Notice             string
	Yanked             bool
	YankStart, YankEnd int
	Text               []rune
	Pos                int
	Mode               string
	Anchor             int
	Register           []rune
	Linewise, Block    bool
	Pending            string
	Count              string
	OperatorCount      string
	Search             string
	LastFind           Find
	query, operator    string
	backward           bool
	history            *history
	step               int
	vertical           bool
	preferredColumn    int

	recorded, change             change
	recording, edited, repeating bool
	replaying                    bool
	missed, failed               bool
	left                         [2]string
	times, typedFrom             int
	opened, toEnd                bool
	under                        column
}

// New creates an empty buffer in insert mode.
func New() *Buffer { return &Buffer{Mode: "insert", history: &history{}} }

// String returns the buffer's text without editor state.
func (b *Buffer) String() string { return string(b.Text) }

// Set replaces text as a step of undo of its own, and enters insert mode at the end.
func (b *Buffer) Set(s string) {
	b.vertical, b.step = false, 0
	b.save()
	b.Text = []rune(s)
	b.Pos = len(b.Text)
	b.Mode = "insert"
	b.Pending = ""
	b.Count, b.OperatorCount = "", ""
	b.step, b.times, b.recording = 0, 0, false
}

// save records a bounded undo snapshot and clears redo history, once for all edits of one step. a step ends with the
// key that leaves insert mode or the last one of a macro, and when another view of the text changes it.
func (b *Buffer) save() {
	b.edited = true
	if b.history == nil {
		b.history = &history{}
	}
	if b.step != 0 && b.step == b.history.step {
		return
	}
	b.history.step++
	b.step = b.history.step

	b.history.undo = append(b.history.undo, snapshot{append([]rune(nil), b.Text...), b.Pos})
	if len(b.history.undo) > 100 {
		b.history.undo = b.history.undo[1:]
	}

	b.history.redo = nil
}

// endStep lets the next edit begin a step of undo of its own, unless a macro runs.
func (b *Buffer) endStep() {
	if !b.replaying {
		b.step = 0
	}
}

// clamp keeps the cursor within the positions allowed by the current mode: on a character, unless its line is empty.
func (b *Buffer) clamp() {
	b.Pos = max(0, min(b.Pos, len(b.Text)))
	if b.Mode == "insert" || b.Pos == 0 || b.Text[b.Pos-1] == '\n' {
		return
	}
	if b.Pos == len(b.Text) || b.Mode == "normal" && b.Text[b.Pos] == '\n' {
		b.Pos--
	}
}

// lineStart finds the first rune position on the line containing p.
func (b *Buffer) lineStart(p int) int {
	p = min(p, len(b.Text))
	for p > 0 && b.Text[p-1] != '\n' {
		p--
	}
	return p
}

// lineEnd finds the newline or end-of-buffer position after p.
func (b *Buffer) lineEnd(p int) int {
	p = min(p, len(b.Text))
	for p < len(b.Text) && b.Text[p] != '\n' {
		p++
	}
	return p
}

// Insert inserts text at the cursor and records undo state.
func (b *Buffer) Insert(s string) {
	b.vertical = false
	b.save()
	r := []rune(s)
	b.Text = slices.Insert(b.Text, b.Pos, r...)
	b.Pos += len(r)
}

// remove deletes a bounded rune range.
func (b *Buffer) remove(a, z int) {
	b.vertical = false
	a = max(0, min(a, len(b.Text)))
	z = max(a, min(z, len(b.Text)))
	if a < z {
		b.save()
		b.Text = slices.Delete(b.Text, a, z)
	}
	b.Pos = a
	b.clamp()
}

// cut deletes a rune range into the register, which keeps what it has when there is nothing to delete.
func (b *Buffer) cut(a, z int, line bool) {
	a = max(0, min(a, len(b.Text)))
	z = max(a, min(z, len(b.Text)))
	if a < z || line {
		b.Register, b.Linewise, b.Block = slices.Clone(b.Text[a:z]), line, false
	}
	b.remove(a, z)
}

// restore moves one snapshot between undo and redo history and restores its cursor.
func (b *Buffer) restore(redo bool) {
	b.vertical = false
	if b.history == nil {
		return
	}
	source, dest := &b.history.undo, &b.history.redo
	if redo {
		source, dest = &b.history.redo, &b.history.undo
	}
	if len(*source) == 0 {
		return
	}

	*dest = append(*dest, snapshot{append([]rune(nil), b.Text...), b.Pos})
	v := (*source)[len(*source)-1]
	*source = (*source)[:len(*source)-1]
	b.Text = v.Text
	b.Pos = v.Pos
	b.history.step++
	if strings.HasPrefix(b.Mode, "visual") {
		b.Mode = "normal"
	}
	b.clamp()
}

// Selection returns a half-open rune range, or negative bounds when visual mode is inactive. for a block it goes from
// its first character to its last.
func (b *Buffer) Selection() (int, int) {
	if b.Mode == "visual" {
		return min(b.Anchor, b.Pos), max(b.Anchor, b.Pos) + 1
	}

	if b.Mode == "visual-line" {
		return b.lineStart(min(b.Anchor, b.Pos)), min(len(b.Text), b.lineEnd(max(b.Anchor, b.Pos))+1)
	}

	if b.Mode == "visual-block" {
		ranges := b.Selections()
		return ranges[0][0], ranges[len(ranges)-1][1]
	}

	return -1, -1
}

// Status formats the current mode and pending keys for display.
func (b *Buffer) Status() string {
	if b.Mode == "search" {
		return "COMMAND"
	}
	if b.OperatorCount != "" {
		return strings.ToUpper(b.Mode) + " " + b.OperatorCount + b.Pending + b.Count
	}
	return strings.ToUpper(b.Mode) + " " + b.Count + b.Pending
}

// SearchQuery returns the active search draft or the last committed query.
func (b *Buffer) SearchQuery() string {
	if b.Mode == "search" {
		return b.query
	}
	return b.Search
}
