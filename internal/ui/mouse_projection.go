package ui

import (
	"slices"

	"github.com/erdajt/wraith/internal/markdown"
)

func mouseSpanRange(spans []markdown.CopySpan, raw bool, width, left, right int) []markdown.CopySpan {
	var selected []markdown.CopySpan
	for _, span := range spans {
		if span.Column >= width || span.Column >= right || span.Column+max(1, span.Width) <= left {
			continue
		}
		span.Width = min(span.Width, width-span.Column)
		if piece, _, ok := mouseFragment(span, raw, left, right); ok {
			selected = append(selected, piece.span)
		}
	}
	return selected
}

// matches compares canonical fragments at their original cells, not just concatenated copied text.
func (s *mouseSnapshot) matches(rows []rendered, from, to mousePoint) bool {
	if s == nil || len(s.rows) == 0 {
		return false
	}
	from, to = s.bounds(from, to)
	if len(rows) <= to.row {
		return false
	}
	for i := from.row; i <= to.row; i++ {
		old, row := s.rows[i], rows[i]
		if old.source != mouseCopySource(row) {
			return false
		}
		left, right := 0, s.width
		if i == from.row {
			left = from.column
		}
		if i == to.row {
			right = to.column + 1
		}
		raw := old.source.draft.attempt != nil
		if !slices.Equal(mouseSpanRange(old.spans, raw, s.width, left, right), mouseSpanRange(row.Copy, raw, s.width, left, right)) {
			return false
		}
	}
	return true
}

// sourceMatches ignores appended tail beyond the captured fragments but never replaces an old fragment.
func (s *mouseSnapshot) sourceMatches(rows []rendered, source mouseSource, messages int) bool {
	for i, old := range s.rows {
		if len(old.spans) == 0 || mouseDependencyKey(old.source, messages) != source {
			continue
		}
		if i >= len(rows) || old.source != mouseCopySource(rows[i]) {
			return false
		}
		for _, span := range old.spans {
			raw := old.source.draft.attempt != nil
			left, right := span.Column, span.Column+max(1, span.Width)
			if !slices.Equal(mouseSpanRange([]markdown.CopySpan{span}, raw, s.width, left, right), mouseSpanRange(rows[i].Copy, raw, s.width, left, right)) {
				return false
			}
		}
	}
	return true
}

// bounds preserves the two native margin columns so a margin-only drag selects no source.
func (s *mouseSnapshot) bounds(from, to mousePoint) (mousePoint, mousePoint) {
	from.row, to.row = min(max(0, from.row), len(s.rows)-1), min(max(0, to.row), len(s.rows)-1)
	from.column, to.column = min(max(-2, from.column), s.width-1), min(max(-2, to.column), s.width-1)
	if from.row > to.row || from.row == to.row && from.column > to.column {
		from, to = to, from
	}
	return from, to
}
