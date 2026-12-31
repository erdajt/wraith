package ui

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/markdown"
	"github.com/rivo/uniseg"
)

const (
	mouseCopyBytes = 1 << 20
	mouseCopySpans = 4096
	mouseCopyRows  = 512
	mouseCopyCells = 65536
)

type mousePoint struct{ row, column int }
type mouseRange struct{ row, left, right int }

type mouseSource struct {
	message, line, part int
	section             string
	draft               draftRef
}

type mouseRow struct {
	source mouseSource
	spans  []markdown.CopySpan
}

type mouseSnapshot struct {
	rows  []mouseRow
	width int
}

type mousePiece struct {
	span       markdown.CopySpan
	head, tail bool
}

// captureMouseRows detaches only paintable source; coordinates exclude the native left margin.
func captureMouseRows(rows []rendered, width int) (*mouseSnapshot, error) {
	if err := mouseCopyBounds(rows, width); err != nil {
		return nil, err
	}
	snapshot := &mouseSnapshot{rows: make([]mouseRow, len(rows)), width: width}
	for i, row := range rows {
		source := mouseCopySource(row)
		source.section = strings.Clone(source.section)
		source.draft.field = strings.Clone(source.draft.field)
		snapshot.rows[i].source = source
		for _, span := range row.Copy {
			if span.Column >= width {
				continue
			}
			span.Width = min(span.Width, width-span.Column)
			piece, _, ok := mouseFragment(span, source.draft.attempt != nil, 0, width)
			if !ok {
				continue
			}
			piece.span.Text = strings.Clone(piece.span.Text)
			piece.span.Before = strings.Clone(piece.span.Before)
			snapshot.rows[i].spans = append(snapshot.rows[i].spans, piece.span)
		}
	}
	return snapshot, nil
}

func mouseCopyBounds(rows []rendered, width int) error {
	if width <= 0 || width > mouseCopyCells || len(rows) > mouseCopyRows {
		return errors.New("mouse selection exceeds visible row limits")
	}
	bytes, spans, cells := 0, 0, 0
	maxInt := int(^uint(0) >> 1)
	for _, row := range rows {
		for _, text := range []string{row.Section, row.Draft.field} {
			if len(text) > mouseCopyBytes-bytes {
				return errors.New("mouse selection exceeds text limit")
			}
			bytes += len(text)
		}
		if len(row.Copy) > mouseCopySpans-spans {
			return errors.New("mouse selection exceeds fragment limit")
		}
		spans += len(row.Copy)
		for _, span := range row.Copy {
			if span.Start < 0 || span.Offset < 0 || span.Column < 0 || span.Width < 0 || span.Field < 0 ||
				span.Start > maxInt-len(span.Text) || span.Offset > maxInt-len(span.Text) ||
				span.Column > mouseCopyCells || span.Width > mouseCopyCells-cells {
				return errors.New("mouse selection has invalid source geometry")
			}
			cells += span.Width
			for _, text := range []string{span.Text, span.Before} {
				if len(text) > mouseCopyBytes-bytes {
					return errors.New("mouse selection exceeds text limit")
				}
				bytes += len(text)
			}
		}
	}

	return nil
}

// mouseFragment returns the same whole painted clusters used by copying and highlighting.
func mouseFragment(span markdown.CopySpan, raw bool, left, right int) (mousePiece, mouseRange, bool) {
	if span.Text == "" {
		return mousePiece{span: span, head: true, tail: true}, mouseRange{}, span.Column >= left && span.Column < right
	}
	start, end, first, last, cells := -1, 0, 0, 0, 0
	clusters := uniseg.NewGraphemes(span.Text)
	for clusters.Next() {
		size := clusters.Width()
		if raw {
			_, size = displayCluster(clusters.Str(), cells)
		}
		column := span.Column + cells
		cells += size
		if cells > span.Width {
			break
		}
		if size > 0 && column < right && column+size > left {
			from, to := clusters.Positions()
			if start < 0 {
				start, first = from, column
			}
			end, last = to, column+size
		}
	}
	if start < 0 {
		return mousePiece{}, mouseRange{}, false
	}

	piece := mousePiece{span: span, head: start == 0, tail: end == len(span.Text)}
	piece.span.Text, piece.span.Start = span.Text[start:end], span.Start+start
	piece.span.Column, piece.span.Width = first, last-first
	if !piece.head {
		piece.span.Before = ""
	}
	return piece, mouseRange{left: first, right: last}, true
}

// lineTaker returns the text to take for the selected part of a source line, and whether to take it.
type lineTaker func(source mouseSource, selected string) (string, bool)

func (s *mouseSnapshot) selectText(from, to mousePoint) (string, []mouseRange) {
	return s.selectLines(from, to, func(_ mouseSource, text string) (string, bool) { return text, true })
}

// selectLines collects the selected part of each source line as take returns it, without the lines it leaves out.
func (s *mouseSnapshot) selectLines(from, to mousePoint, take lineTaker) (string, []mouseRange) {
	if s == nil || len(s.rows) == 0 {
		return "", nil
	}
	from, to = s.bounds(from, to)

	type sourcePieces struct {
		source mouseSource
		pieces []mousePiece
	}
	var groups []sourcePieces
	indices := make(map[mouseSource]int)
	var ranges []mouseRange
	for i := from.row; i <= to.row; i++ {
		left, right := 0, s.width
		if i == from.row {
			left = from.column
		}
		if i == to.row {
			right = to.column + 1
		}
		row := s.rows[i]
		for _, span := range row.spans {
			piece, selected, ok := mouseFragment(span, row.source.draft.attempt != nil, left, right)
			if !ok {
				continue
			}
			at, found := indices[row.source]
			if !found {
				at = len(groups)
				indices[row.source] = at
				groups = append(groups, sourcePieces{source: row.source})
			}
			groups[at].pieces = append(groups[at].pieces, piece)
			if selected.right > selected.left {
				selected.row = i
				ranges = append(ranges, selected)
			}
		}
	}

	var lines []string
	for _, group := range groups {
		text, taken := take(group.source, joinMousePieces(group.pieces))
		if taken && (text != "" || group.source.section != "body:table") {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n"), ranges
}

func joinMousePieces(pieces []mousePiece) string {
	slices.SortStableFunc(pieces, func(a, b mousePiece) int {
		if a.span.Field != b.span.Field {
			return cmp.Compare(a.span.Field, b.span.Field)
		}
		return cmp.Compare(a.span.Start, b.span.Start)
	})
	var fields []string
	var field strings.Builder
	for i, piece := range pieces {
		if i > 0 {
			previous := pieces[i-1]
			if previous.span.Field != piece.span.Field {
				fields = append(fields, field.String())
				field.Reset()
			} else if previous.tail && piece.head && piece.span.Start-previous.span.Start-len(previous.span.Text) == len(piece.span.Before) {
				field.WriteString(piece.span.Before)
			}
		}
		field.WriteString(piece.span.Text)
	}
	fields = append(fields, field.String())
	for len(fields) > 0 && fields[0] == "" {
		fields = fields[1:]
	}
	for len(fields) > 0 && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	return strings.Join(fields, "\t")
}
