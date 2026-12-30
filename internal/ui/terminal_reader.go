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

// newestLines are the last lines of text within limit, a longer line than a buffer holds in pieces, and the text they
// come from with its lines whole, which is what is shared: a private value cut in two is not recognized.
func newestLines(text string, limit int) (shown []string, whole string, truncated bool) {
	lines, size := strings.Split(text, "\n"), 0
	first := len(lines)
	for i := len(lines) - 1; i >= 0 && !truncated; i-- {
		for rest := lines[i]; ; {
			start := max(0, len(rest)-bufferLine)
			for start < len(rest) && !utf8.RuneStart(rest[start]) {
				start++
			}
			if truncated = size+len(rest)-start >= limit; truncated {
				break
			}
			first, size = i, size+len(rest)-start+4
			shown, rest = append(shown, rest[start:]), rest[:start]
			if rest == "" {
				break
			}
		}
	}
	slices.Reverse(shown)
	return shown, strings.Join(lines[first:], "\n"), truncated
}

// snapshotHeading is the room a package has for its own words beside what a shell printed.
const snapshotHeading = 160

// sharedShell is what a shell has printed as the assistant may read it: the newest of it that one notice holds. private
// values are hidden before the text is cut, so that no part of one is left.
func (a *App) sharedShell(p *pane) (text string, truncated bool, err error) {
	if err := a.refreshVariables(); err != nil {
		return "", false, errors.New(a.Variables.Redact(err.Error()))
	}
	lines, _, truncated := newestLines(a.Variables.Redact(clean(terminalText(p.Screen))), terminalTextLimit)
	text = strings.Join(lines, "\n")
	if room := max(1, a.resultRoom()-snapshotHeading); len(text) > room {
		_, rest, whole := strings.Cut(text[len(text)-room-1:], "\n")
		if !whole || strings.TrimSpace(rest) == "" {
			rest = strings.ToValidUTF8(text[len(text)-room:], "")
		}
		text, truncated = rest, true
	}
	return text, truncated, nil
}
