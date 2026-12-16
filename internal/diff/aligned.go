package diff

import "strings"

type Row struct {
	Before, After int
	Changed       bool
}

// aligned rows reference source lines; -1 is display padding, never source text.
// source lines include the empty line after a final newline, as in a text buffer.
func Aligned(before, after string) []Row {
	edits := compare(strings.Split(before, "\n"), strings.Split(after, "\n"))
	rows := make([]Row, 0, len(edits))
	old, next := 0, 0
	for i := 0; i < len(edits); {
		if edits[i].kind == ' ' {
			rows = append(rows, Row{Before: old, After: next})
			old, next, i = old+1, next+1, i+1
			continue
		}

		startOld, startNext := old, next
		for i < len(edits) && edits[i].kind != ' ' {
			if edits[i].kind == '-' {
				old++
			} else {
				next++
			}
			i++
		}
		for n := 0; n < max(old-startOld, next-startNext); n++ {
			row := Row{Before: -1, After: -1, Changed: true}
			if startOld+n < old {
				row.Before = startOld + n
			}
			if startNext+n < next {
				row.After = startNext + n
			}
			rows = append(rows, row)
		}
	}
	return rows
}
