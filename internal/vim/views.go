package vim

import "slices"

// CloneView copies navigation state while sharing the document's undo history.
func (b *Buffer) CloneView() *Buffer {
	if b.history == nil {
		b.history = &history{}
	}
	view := *b
	view.Text = slices.Clone(b.Text)
	view.Register = slices.Clone(b.Register)
	view.Pending, view.Count, view.OperatorCount = "", "", ""
	view.Yanked = false
	return &view
}

// NewView shares document history with fresh navigation and independent text storage.
func (b *Buffer) NewView() *Buffer {
	if b.history == nil {
		b.history = &history{}
	}
	return &Buffer{Text: slices.Clone(b.Text), Mode: "normal", history: b.history}
}

// SyncText rebases rune anchors and optionally discards history after an external replacement.
func (b *Buffer) SyncText(text string, resetHistory bool) {
	next := []rune(text)
	if slices.Equal(b.Text, next) {
		return
	}
	if resetHistory && b.history != nil {
		*b.history = history{}
	}
	b.take(next, ChangedText(b.Text, next))
}

// Splice puts rest in place of everything from keep on. text that is only added leaves the keys typed so far alone.
func (b *Buffer) Splice(keep int, rest []rune) {
	change := ChangedText(b.Text[keep:], rest)
	if change.Start == len(b.Text)-keep {
		b.Text = append(b.Text, rest[change.Start:]...)
		return
	}
	change.Start, change.OldEnd, change.NewEnd = change.Start+keep, change.OldEnd+keep, change.NewEnd+keep
	b.take(append(slices.Clone(b.Text[:keep]), rest...), change)
}

// take shows another text with the cursor and the anchor where they stood in what did not change. keys typed so far stay
// when nothing changed up to the cursor.
func (b *Buffer) take(next []rune, change TextChange) {
	left, right := b.Selection()
	if left >= 0 && change.Start < right && change.OldEnd > left {
		b.Mode = "normal"
	}
	if change.Start <= b.Pos {
		b.Pending, b.Count, b.OperatorCount = "", "", ""
	}
	b.Pos, b.Anchor = change.Rebase(b.Pos), change.Rebase(b.Anchor)
	b.Text = next
	b.vertical, b.Yanked = false, false
	b.clamp()
	b.Anchor = max(0, min(b.Anchor, len(b.Text)))
}
