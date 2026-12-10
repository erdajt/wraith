// Package diff compares two texts line by line and writes what changed as unified hunks.
package diff

import (
	"fmt"
	"strings"
)

// furthest bounds the search for the shortest edit; two texts further apart are shown as one replacement.
const furthest = 1500

// edit is one line of a comparison: kept, added or removed.
type edit struct {
	kind byte
	text string
}

// Unified writes the hunks that turn before into after, each with up to context unchanged lines around it, and
// counts the lines added and removed. two equal texts have no hunks.
func Unified(before, after string, context int) (text string, added, removed int) {
	edits := compare(lines(before), lines(after))
	var out strings.Builder
	oldLine, newLine := 1, 1
	for i := 0; i < len(edits); {
		if edits[i].kind == ' ' {
			i, oldLine, newLine = i+1, oldLine+1, newLine+1
			continue
		}
		// a hunk runs from the change to the last change that follows within twice the context.
		last := i
		for scan, quiet := i+1, 0; scan < len(edits) && quiet < 2*context+1; scan++ {
			if edits[scan].kind == ' ' {
				quiet++
				continue
			}
			last, quiet = scan, 0
		}
		from, to := max(0, i-context), min(len(edits), last+1+context)
		oldStart, newStart := oldLine-(i-from), newLine-(i-from)
		oldCount, newCount := 0, 0
		var body strings.Builder
		for _, e := range edits[from:to] {
			switch e.kind {
			case ' ':
				oldCount, newCount = oldCount+1, newCount+1
			case '-':
				oldCount, removed = oldCount+1, removed+1
			case '+':
				newCount, added = newCount+1, added+1
			}
			body.WriteByte(e.kind)
			if line, ended := strings.CutSuffix(e.text, "\n"); ended {
				body.WriteString(line + "\n")
			} else {
				body.WriteString(e.text + "\n\\ no newline at end of file\n")
			}
		}
		// a side with no lines is placed after the line before it, as every unified diff does.
		if oldCount == 0 {
			oldStart--
		}
		if newCount == 0 {
			newStart--
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n%s", oldStart, oldCount, newStart, newCount, body.String())
		for _, e := range edits[i:to] {
			if e.kind != '+' {
				oldLine++
			}
			if e.kind != '-' {
				newLine++
			}
		}
		i = to
	}
	return strings.TrimSuffix(out.String(), "\n"), added, removed
}

// lines splits a text into its lines, each with the line end it has.
func lines(text string) []string {
	if text == "" {
		return nil
	}
	parts := strings.SplitAfter(text, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// compare finds a shortest way from one list of lines to another, searching only what lies between their
// common start and end.
func compare(a, b []string) []edit {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	edits := make([]edit, 0, len(a)+len(b)-head-tail)
	for _, line := range a[:head] {
		edits = append(edits, edit{' ', line})
	}
	edits = append(edits, shortest(a[head:len(a)-tail], b[head:len(b)-tail])...)
	for _, line := range a[len(a)-tail:] {
		edits = append(edits, edit{' ', line})
	}
	return edits
}

// shortest is Myers' search: reach[k] is how far along a the path on diagonal k has come, and the reaches before
// each step are kept so the path can be walked back from the end.
func shortest(a, b []string) []edit {
	n, m := len(a), len(b)
	limit := min(n+m, furthest)
	offset := limit + 1
	reach := make([]int, 2*limit+3)
	var trace [][]int
	found := false
	for d := 0; d <= limit && !found; d++ {
		trace = append(trace, append([]int(nil), reach[offset-d-1:offset+d+2]...))
		for k := -d; k <= d && !found; k += 2 {
			x := reach[offset+k-1] + 1
			if k == -d || k != d && reach[offset+k-1] < reach[offset+k+1] {
				x = reach[offset+k+1]
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			reach[offset+k] = x
			found = x >= n && y >= m
		}
	}

	edits := make([]edit, 0, n+m)
	if !found {
		for _, line := range a {
			edits = append(edits, edit{'-', line})
		}
		for _, line := range b {
			edits = append(edits, edit{'+', line})
		}
		return edits
	}
	x, y := n, m
	for d := len(trace) - 1; d >= 0; d-- {
		before := trace[d]
		k := x - y
		previous := k - 1
		if k == -d || k != d && before[k-1+d+1] < before[k+1+d+1] {
			previous = k + 1
		}
		fromX := before[previous+d+1]
		fromY := fromX - previous
		for x > fromX && y > fromY {
			x, y = x-1, y-1
			edits = append(edits, edit{' ', a[x]})
		}
		if d > 0 && x == fromX {
			edits = append(edits, edit{'+', b[y-1]})
		} else if d > 0 {
			edits = append(edits, edit{'-', a[x-1]})
		}
		x, y = fromX, fromY
	}
	for left, right := 0, len(edits)-1; left < right; left, right = left+1, right-1 {
		edits[left], edits[right] = edits[right], edits[left]
	}
	return edits
}
