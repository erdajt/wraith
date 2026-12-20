package markdown

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

type CopySpan struct {
	Text, Before                        string
	Start, Offset, Column, Width, Field int
}

// TextRows retains canonical fragments while excluding a generated leading prefix.
func TextRows(text string, width, hang, prefix int) []Row {
	rows, cells, copies := hungLines(text, width, hang, true)
	return sourceRows(text, rows, cells, copies, prefix)
}

func sourceRows(text string, rows []string, cells []int, copies []CopySpan, prefix int) []Row {
	removed := len(ansi.Strip(ansi.Cut(text, 0, prefix)))
	out := make([]Row, len(rows))
	for i, line := range rows {
		span := copies[i]
		if span.Start < removed {
			n := min(removed-span.Start, len(span.Text))
			width := ansi.StringWidth(span.Text[:n])
			span.Text, span.Start = span.Text[n:], span.Start+n
			span.Column, span.Width = span.Column+width, span.Width-width
			span.Offset += n
		}

		out[i] = Row{Text: line, Cell: cells[i]}
		if span.Start >= removed {
			span.Start -= removed
			span.Before = span.Before[len(span.Before)-min(len(span.Before), span.Start):]
			out[i].Copy = []CopySpan{span}
		}
	}
	return out
}

func textLines(text string, width int, hard, capture bool) (rows []string, cells []int, copies []CopySpan) {
	wrapped := ""
	if hard {
		wrapped = ansi.Hardwrap(text, max(1, width), true)
	} else {
		wrapped = ansi.Wrap(text, max(1, width), "")
	}
	return positionLines(text, wrapped, !hard, capture)
}

func positionLines(text, wrapped string, carry, capture bool) (rows []string, cells []int, copies []CopySpan) {
	plain := ansi.Strip(text)
	at, source, cell, worn := 0, 0, 0, ""
	scanned, width := 0, 0
	for i, row := range strings.Split(wrapped, "\n") {
		shown := ansi.Strip(row)
		if carry {
			row, worn = carried(row, worn)
		}
		if skip := strings.Index(plain[min(at, len(plain)):], shown); skip > 0 && strings.TrimSpace(plain[at:at+skip]) == "" {
			at += skip
		}
		at = min(at, len(plain))
		if carry {
			for scanned < at {
				cluster, _ := ansi.FirstGraphemeCluster(plain[scanned:], ansi.GraphemeWidth)
				if scanned+len(cluster) > at {
					break
				}
				scanned += len(cluster)
				width += ansi.StringWidth(cluster)
			}
			cell = width + ansi.StringWidth(plain[scanned:at])
		}
		rows, cells = append(rows, row), append(cells, cell)
		at += len(shown)
		cell += ansi.StringWidth(shown)

		if capture {
			before := source
			if i > 0 && (shown == "" || !strings.HasPrefix(plain[source:], shown)) {
				next := strings.IndexFunc(plain[source:], func(r rune) bool { return r == '\n' || !unicode.IsSpace(r) })
				if next >= 0 && plain[source+next] == '\n' {
					source += next + 1
				}
			}
			if skip := strings.Index(plain[source:], shown); skip > 0 && strings.TrimSpace(plain[source:source+skip]) == "" {
				source += skip
			}
			copies = append(copies, CopySpan{Text: plain[source : source+len(shown)], Before: plain[before:source], Start: source, Width: ansi.StringWidth(shown)})
			source += len(shown)
		}
	}
	return rows, cells, copies
}

func hungLines(text string, width, hang int, capture bool) (rows []string, cells []int, copies []CopySpan) {
	if hang <= 0 || hang*3 > width || ansi.StringWidth(text) <= width {
		return textLines(text, width, false, capture)
	}
	rows, cells, copies = textLines(ansi.TruncateLeft(text, hang, ""), width-hang, false, capture)
	head, pad := ansi.Cut(text, 0, hang), strings.Repeat(" ", hang)
	plainHead := ansi.Strip(head)
	for i := range rows {
		rows[i], cells[i] = pad+rows[i], cells[i]+hang
		if capture {
			copies[i].Start += len(plainHead)
			copies[i].Column += hang
			copies[i].Offset += len(pad)
		}
	}

	rows[0], cells[0] = head+strings.TrimPrefix(rows[0], pad), 0
	if capture {
		copies[0].Text = plainHead + copies[0].Text
		copies[0].Start, copies[0].Offset, copies[0].Column = 0, 0, 0
		copies[0].Width += hang
	}
	return rows, cells, copies
}

// RemapCopy maps ordinary painted bytes through wrapping; raw draft notation uses its own mapping.
func RemapCopy(spans, frames []CopySpan) [][]CopySpan {
	out := make([][]CopySpan, len(frames))
	used, done, started := make([]int, len(spans)), make([]bool, len(spans)), make([]bool, len(spans))
	first := 0
	for i, frame := range frames {
		left, right := frame.Start, frame.Start+len(frame.Text)
		for first < len(spans) && (done[first] || spans[first].Offset+len(spans[first].Text) < left) {
			first++
		}
		for j := first; j < len(spans); j++ {
			span := spans[j]
			if span.Offset > right {
				break
			}
			if done[j] {
				continue
			}
			start, end := max(left, span.Offset)-span.Offset, min(right, span.Offset+len(span.Text))-span.Offset
			if start > end {
				continue
			}
			if start == end && span.Text != "" && !(start > 0 && span.Text[start-1] == '\n' && (start == len(span.Text) || span.Text[start] == '\n')) {
				continue
			}

			before := span.Text[used[j]:start]
			if strings.TrimSpace(before) != "" {
				before = ""
			} else if !started[j] {
				before = span.Before + before
			}

			offset := span.Offset + start - left
			text := span.Text[start:end]
			out[i] = append(out[i], CopySpan{Text: text, Before: before, Start: span.Start + start, Offset: offset, Column: ansi.StringWidth(frame.Text[:offset]), Width: ansi.StringWidth(text), Field: span.Field})
			used[j], done[j], started[j] = end, end == len(span.Text), true
		}
	}
	return out
}
