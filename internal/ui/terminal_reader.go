package ui

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/terminal"
)

// terminalText flattens retained terminal rows, omitting wide-cell continuations and trailing blanks. a line the
// terminal wrapped is one line again, so that a private value in it is recognized.
func terminalText(s *terminal.Screen) string {
	var lines []string
	var line strings.Builder
	for _, rows := range [][][]terminal.Cell{s.History, s.Cells} {
		for _, row := range rows {
			wrapped, blanks := false, 0
			for _, cell := range row {
				if cell.Text != "" || cell.Wrapped {
					wrapped = cell.Wrapped
				}
				if cell.Text != "" {
					line.WriteString(strings.Repeat(" ", blanks) + cell.Text)
					blanks = 0
				} else if cell.Width >= 0 {
					blanks++
				}
			}
			if !wrapped {
				lines = append(lines, strings.TrimRight(line.String(), " "))
				line.Reset()
			}
		}
	}
	return strings.TrimRight(strings.Join(append(lines, line.String()), "\n"), "\n")
}

// bufferLine is the longest line a buffer of an extension holds.
const bufferLine = 64 << 10

// newestLines are the last lines of text within limit, a longer line than a buffer holds in pieces.
func newestLines(text string, limit int) (shown []string, truncated bool) {
	lines, size := strings.Split(text, "\n"), 0
	for i := len(lines) - 1; i >= 0 && !truncated; i-- {
		for rest := lines[i]; ; {
			start := max(0, len(rest)-bufferLine)
			for start < len(rest) && !utf8.RuneStart(rest[start]) {
				start++
			}
			held := encodedLength(rest[start:])
			if truncated = size+held >= limit; truncated {
				break
			}
			size += held + 4
			shown, rest = append(shown, rest[start:]), rest[:start]
			if rest == "" {
				break
			}
		}
	}
	slices.Reverse(shown)
	return shown, truncated
}

// encodedLength is what a line takes of a result handed to a package, where some characters are written as two.
func encodedLength(line string) int {
	return len(line) + strings.Count(line, `"`) + strings.Count(line, `\`) + strings.Count(line, "\t")
}

// snapshotHeading is the room a package has for its own words beside what a shell printed.
const snapshotHeading = 160

// sharedShell is what a shell has printed as the assistant may read it: the newest of it that one notice holds, from
// the start of a line unless that would drop half of it. private values are hidden before the text is cut, so that no
// part of one is left.
func (a *App) sharedShell(p *pane) (text string, truncated bool, err error) {
	if err := a.refreshVariables(); err != nil {
		return "", false, errors.New(a.Variables.Redact(err.Error()))
	}
	text = a.Variables.Redact(clean(terminalText(p.Screen)))
	room := max(1, a.resultRoom()-snapshotHeading)
	if len(text) <= room {
		return text, false, nil
	}

	text = strings.ToValidUTF8(text[len(text)-room:], "")
	if _, rest, found := strings.Cut(text, "\n"); found && len(rest) > room/2 {
		text = rest
	}
	return text, true, nil
}
