package vim

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// column is where what is typed on the first line of a block goes on the lines under it when typing ends, and where the
// cursor stands then, one behind it, or nothing when it stays after the text.
type column struct {
	lines, at int
	pads      bool
	back      int
}

// blockColumns are the first and the last column of a block, counted in characters.
func (b *Buffer) blockColumns() (int, int) {
	from, to := b.Anchor-b.lineStart(b.Anchor), b.Pos-b.lineStart(b.Pos)
	return min(from, to), max(from, to)
}

// Selections are the ranges that are selected: one for each line of a block, else one at most.
func (b *Buffer) Selections() [][2]int {
	if b.Mode != "visual-block" {
		if a, z := b.Selection(); a >= 0 {
			return [][2]int{{a, z}}
		}
		return nil
	}

	var ranges [][2]int
	left, right := b.blockColumns()
	last := b.lineEnd(max(b.Anchor, b.Pos))
	for start := b.lineStart(min(b.Anchor, b.Pos)); start <= last; {
		end := b.lineEnd(start)
		z := min(end, start+right+1)
		if b.toEnd {
			z = end
		}
		ranges = append(ranges, [2]int{min(end, start+left), z})
		start = end + 1
	}
	return ranges
}

// replaceEach puts something else in the place of ranges that follow each other.
func (b *Buffer) replaceEach(ranges [][2]int, with func(i int, part []rune) []rune) {
	text, done := make([]rune, 0, len(b.Text)), 0
	for i, r := range ranges {
		text = append(append(text, b.Text[done:r[0]]...), with(i, b.Text[r[0]:r[1]])...)
		done = r[1]
	}
	if text = append(text, b.Text[done:]...); !slices.Equal(text, b.Text) {
		b.save()
		b.Text = text
	}
}

// blockKey applies a key to a block, and reports whether it was one that does not move.
func (b *Buffer) blockKey(key string, n int) bool {
	switch key {
	case "x", "X":
		key = "d"
	case "s":
		key = "c"
	case "Y":
		key = "y"
	case "D", "C":
		b.toEnd, key = true, strings.ToLower(key)
	}

	ranges := b.Selections()
	left, right := b.blockColumns()
	start, top := b.lineStart(ranges[0][0]), ranges[0][0]
	switch key {
	case "o":
		b.Pos, b.Anchor = b.Anchor, b.Pos
		b.toEnd = false
	case "O":
		from, to := b.lineStart(b.Anchor), b.lineStart(b.Pos)
		anchor, pos := from+b.Pos-to, to+b.Anchor-from
		if anchor < max(from+1, b.lineEnd(from)) && pos < max(to+1, b.lineEnd(to)) {
			b.Anchor, b.Pos = anchor, pos
			b.toEnd = false
		}
	case "y", "d", "c":
		if key == "y" || slices.ContainsFunc(ranges, func(r [2]int) bool { return r[0] < r[1] }) {
			b.copyBlock(ranges)
		}
		b.Mode, b.Pos = "normal", top
		if key == "y" {
			b.Yanked = true
		} else {
			b.replaceEach(ranges, func(int, []rune) []rune { return nil })
		}
		if key == "c" {
			b.typeColumn(top, column{len(ranges) - 1, left, false, 0}, n)
		}
		b.clamp()
	case "I":
		b.typeColumn(top, column{len(ranges) - 1, left, false, top + 1}, n)
	case "A":
		at := column{len(ranges) - 1, right + 1, true, top + 1}
		if b.toEnd {
			at.at = math.MaxInt
		}
		if short := start + right + 1 - ranges[0][1]; short > 0 && !b.toEnd {
			b.Pos = ranges[0][1]
			b.Insert(strings.Repeat(" ", short))
			ranges[0][1] = b.Pos
		}
		b.typeColumn(ranges[0][1], at, n)
	case "~":
		for _, r := range ranges {
			b.flip(r[0], r[1])
		}
		b.Mode, b.Pos = "normal", top
		b.clamp()
	case ">", "<":
		width := 4 * n
		for i, r := range ranges {
			ranges[i][1] = r[0]
			if key == "<" {
				ranges[i][1] = r[0] + indented(b.Text[r[0]:b.lineEnd(r[0])], width)
			}
		}
		b.replaceEach(ranges, func(i int, _ []rune) []rune {
			if at := ranges[i][0]; key == "<" || at == b.lineEnd(at) {
				return nil
			}
			return []rune(strings.Repeat(" ", width))
		})
		b.Mode, b.Pos = "normal", top
		b.clamp()
	case "p", "P":
		b.putOver(key, n)
	case "r":
		b.Pending = key
	case "i", "a":
		b.Pending = key
		if n > 1 {
			b.Count = strconv.Itoa(n)
		}
	case "S", "R", "J":
	default:
		return false
	}
	return true
}

// typeColumn begins to type at a place of the first line of a block.
func (b *Buffer) typeColumn(pos int, at column, n int) {
	b.Mode, b.Pos = "insert", pos
	b.times, b.typedFrom, b.opened, b.under = n, pos, false, at
}

// typeUnder writes what was typed on the first line of a block on those under it, if there are any. lines that end
// before the block stay as they are, or are filled up with blanks when it goes behind the block.
func (b *Buffer) typeUnder(text string) {
	if b.under.back > 0 {
		b.Pos = b.under.back
	}
	if b.under.lines == 0 {
		return
	}

	var ranges [][2]int
	var blanks []int
	for start := b.lineEnd(b.Pos) + 1; len(ranges) < b.under.lines; {
		end := b.lineEnd(start)
		at := min(end-start, b.under.at)
		ranges, blanks = append(ranges, [2]int{start + at, start + at}), append(blanks, b.under.at-at)
		start = end + 1
	}
	b.replaceEach(ranges, func(i int, _ []rune) []rune {
		switch {
		case blanks[i] == 0 || b.under.at == math.MaxInt:
			return []rune(text)
		case b.under.pads:
			return []rune(strings.Repeat(" ", blanks[i]) + text)
		}
		return nil
	})
}

// copyBlock takes the lines of a block into the register.
func (b *Buffer) copyBlock(ranges [][2]int) {
	lines := make([]string, len(ranges))
	for i, r := range ranges {
		lines[i] = string(b.Text[r[0]:r[1]])
	}
	b.Register, b.Linewise, b.Block = []rune(strings.Join(lines, "\n")), false, true
}

// putBlock writes the lines of the register one under the other from the cursor on, n times beside each other.
// what is after them stays in line, and lines that are missing are added.
func (b *Buffer) putBlock(n int) {
	b.save()
	lines, width := strings.Split(string(b.Register), "\n"), 0
	for _, line := range lines {
		width = max(width, len([]rune(line)))
	}

	first := b.lineStart(b.Pos)
	column := b.Pos - first
	ranges, blanks := make([][2]int, len(lines)), make([]int, len(lines))
	for i, start := 0, first; i < len(lines); i++ {
		if start > len(b.Text) {
			b.Text = append(b.Text, '\n')
		}
		end := b.lineEnd(start)
		at := min(end-start, column)
		ranges[i], blanks[i] = [2]int{start + at, start + at}, column-at
		start = end + 1
	}
	text := b.Text
	b.replaceEach(ranges, func(i int, _ []rune) []rune {
		line, at := []rune(lines[i]), ranges[i][0]
		filled := slices.Concat(line, []rune(strings.Repeat(" ", width-len(line))))
		out := []rune(strings.Repeat(" ", blanks[i]) + strings.Repeat(string(filled), n))
		if at == len(text) || text[at] == '\n' {
			out = out[:len(out)-width+len(line)]
		}
		return out
	})
	b.Pos = first + column
	b.clamp()
}

// putBlockOver puts the register in the place of a block, or a register that is one in the place of characters. text
// from within a line goes on each line of the block, and whole lines go below it, or above it with P.
func (b *Buffer) putBlockOver(key string, n int) {
	register, linewise, block := b.Register, b.Linewise, b.Block
	each, rows, at := "", 1, min(b.Anchor, b.Pos)
	if b.Mode == "visual-block" {
		ranges := b.Selections()
		left, _ := b.blockColumns()
		if !linewise && !block && !slices.Contains(register, '\n') {
			each = strings.Repeat(string(register), n)
		}
		rows, at = len(ranges), ranges[0][0]
		b.copyBlock(ranges)
		b.replaceEach(ranges, func(i int, _ []rune) []rune {
			if start := ranges[i][0]; start-b.lineStart(start) < left {
				return nil
			}
			return []rune(each)
		})
	} else {
		b.apply("c", at, max(b.Anchor, b.Pos)+1, false)
	}
	taken, characters := b.Register, b.Block
	b.Register, b.Linewise, b.Block = register, linewise, block

	b.Mode, b.Pos = "normal", at
	switch {
	case each != "":
		b.Pos += len([]rune(each)) - 1
	case linewise && key == "p":
		for ; rows > 1; rows-- {
			b.Pos = b.lineEnd(b.Pos) + 1
		}
		b.put("p", n)
	default:
		b.put("P", n)
		if !linewise {
			b.Pos = at
		}
	}
	b.clamp()
	if key == "p" {
		b.Register, b.Linewise, b.Block = taken, false, characters
	}
}
