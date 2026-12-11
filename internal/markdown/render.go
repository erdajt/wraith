package markdown

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/editor"
)

var heading = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.+?)\s*#*\s*$`)
var callout = regexp.MustCompile(`^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$`)
var list = regexp.MustCompile(`^(\s*)(?:[-+*]|([0-9]+)[.)])\s+(.*)$`)
var rule = regexp.MustCompile(`^ {0,3}(?:\*\s*){3,}$|^ {0,3}(?:-\s*){3,}$|^ {0,3}(?:_\s*){3,}$`)

type Span struct {
	Column, Width, Field, Cell int
}

// Row is one rendered row. Indent is how many of its leading cells hold no source text: a wrapped row hangs under
// the text it continues, and Cell is the source cell of what follows the indent.
type Row struct {
	Part         int
	Region       string
	Spans        []Span
	Text         string
	Block        int
	Source, Cell int
	Indent       int
}

// Render renders markdown into terminal rows with code-block indices and an updated block count.
// only a shell fence is numbered and offered through /blocks: it is a command to run, where any other fence
// is source, data or output to read. a negative block numbers nothing.
func Render(source string, width int, p config.Palette, block int, transforms ...func(string) string) ([]Row, int) {
	width = max(4, width)
	var out []Row
	active, localBlock := -1, 0
	transform := func(text string) string {
		for _, apply := range transforms {
			text = apply(text)
		}
		return text
	}
	sourceLine := 0
	add := func(s string) {
		s = transform(s)
		rows, cells := Lines(s, width)
		for i, line := range rows {
			out = append(out, Row{Text: line, Block: active, Source: sourceLine, Cell: cells[i]})
		}
	}
	code := func(s string) {
		s = transform(s)
		cell := 0
		for _, line := range strings.Split(ansi.Hardwrap(s, width, true), "\n") {
			out = append(out, Row{Text: line, Block: active, Source: sourceLine, Cell: cell})
			cell += ansi.StringWidth(line)
		}
	}
	quote := func(bar, s string) {
		rows, cells := Lines(transform(s), max(1, width-2))
		for i, line := range rows {
			out = append(out, Row{Text: bar + line, Block: active, Source: sourceLine, Cell: cells[i]})
		}
	}
	lines := strings.Split(source, "\n")
	fence := ""
	noted := ""

	for i := 0; i < len(lines); i++ {
		sourceLine = i
		line := lines[i]
		trim := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))

		if fence != "" {
			if indent <= 3 && strings.HasPrefix(trim, fence) && strings.Trim(trim, string(fence[0])+" \t") == "" {
				add(paint(p.Border, "╰"+strings.Repeat("─", min(width-1, 40))))
				fence = ""
				active = -1
			} else {
				code(paint(p.Border, "│ ") + paint(p.Accent, line))
			}
			continue
		}

		if indent <= 3 && (strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~")) {
			n := 0
			for n < len(trim) && trim[n] == trim[0] {
				n++
			}
			fence = trim[:n]
			active = localBlock
			localBlock++
			language := strings.TrimSpace(trim[n:])
			name, _, _ := strings.Cut(language, " ")
			if block >= 0 && editor.Shell(name) {
				block++
				tip := ""
				if p.Tips {
					tip = paint(p.Muted, " · /blocks")
				}
				add(paint(p.Border, "╭─ ") + paint(p.Second, fmt.Sprintf("%s · block %d", language, block)) + tip)
			} else {
				add(paint(p.Border, "╭─ ") + paint(p.Second, language))
			}
			continue
		}

		if i+1 < len(lines) && tableSeparator(lines[i+1]) && strings.Contains(line, "|") {
			table, consumed := renderTable(lines[i:], width, p, transform)
			for _, row := range table {
				row.Source += i
				row.Block = -1
				out = append(out, row)
			}
			i += consumed - 1
			continue
		}

		if m := heading.FindStringSubmatch(line); m != nil {
			titled := p
			titled.FG = p.Second
			if len(m[1]) <= 2 {
				titled.FG = p.Accent
			}
			add(inline(m[2], titled, ";1", 0))
			continue
		}

		if rule.MatchString(line) {
			add(paint(p.Border, strings.Repeat("─", min(width, 40))))
			continue
		}

		if !strings.HasPrefix(trim, ">") {
			noted = ""
		}
		if strings.HasPrefix(trim, ">") {
			quoted := strings.TrimSpace(strings.TrimPrefix(trim, ">"))
			if m := callout.FindStringSubmatch(quoted); m != nil {
				marked := p
				marked.FG = p.Accent
				if m[1] == "WARNING" || m[1] == "CAUTION" {
					marked.FG = p.Warn
				}
				text := inline(strings.ToLower(m[1]), marked, ";1", 0)
				if m[2] != "" {
					text += " " + inline(m[2], p, "", 0)
				}
				noted = marked.FG
				quote(paint(noted, "│ "), text)
				continue
			}
			bar := p.Border
			if noted != "" {
				bar = noted
			}
			quote(paint(bar, "│ "), inline(quoted, p, "", 0))
			continue
		}

		if m := list.FindStringSubmatch(line); m != nil {
			marker := "• "
			if m[2] != "" {
				marker = m[2] + ". "
			}

			text := m[3]
			if strings.HasPrefix(text, "[ ] ") {
				marker = "☐ "
				text = text[4:]
			}
			if strings.HasPrefix(text, "[x] ") || strings.HasPrefix(text, "[X] ") {
				marker = "☑ "
				text = text[4:]
			}
			hang := ansi.StringWidth(m[1] + marker)
			rows, cells := Hung(transform(m[1]+paint(p.Second, marker)+inline(text, p, "", 0)), width, hang)
			for i, line := range rows {
				out = append(out, Row{Text: line, Block: active, Source: sourceLine, Cell: cells[i], Indent: min(i, 1) * hang})
			}
			continue
		}

		add(inline(line, p, "", 0))
	}

	return out, block
}

// Lines wraps styled text between words, breaking a word only when it is wider than a row, and reports the cell
// at which each row starts in the unwrapped text. the spaces a break swallows stay in that count, so a column
// on screen still finds its character in the source.
func Lines(text string, width int) (rows []string, cells []int) {
	plain := ansi.Strip(text)
	at, worn := 0, ""
	for _, row := range strings.Split(ansi.Wrap(text, max(1, width), ""), "\n") {
		shown := ansi.Strip(row)
		row, worn = carried(row, worn)
		if skip := strings.Index(plain[min(at, len(plain)):], shown); skip > 0 && strings.TrimSpace(plain[at:at+skip]) == "" {
			at += skip
		}
		at = min(at, len(plain))
		rows, cells = append(rows, row), append(cells, ansi.StringWidth(plain[:at]))
		at += len(shown)
	}
	return rows, cells
}

// Hung wraps like Lines and hangs every row after the first under the text that follows the first hang cells: a
// list item under its words, not its marker. the rows after the first start with that many spaces, and their cells
// count from the text behind them. a row too narrow to give the indent away is wrapped as Lines wraps it.
func Hung(text string, width, hang int) (rows []string, cells []int) {
	if hang <= 0 || hang*3 > width || ansi.StringWidth(text) <= width {
		return Lines(text, width)
	}
	rows, cells = Lines(ansi.TruncateLeft(text, hang, ""), width-hang)
	head, pad := ansi.Cut(text, 0, hang), strings.Repeat(" ", hang)
	for i := range rows {
		rows[i], cells[i] = pad+rows[i], cells[i]+hang
	}
	rows[0], cells[0] = head+strings.TrimPrefix(rows[0], pad), 0
	return rows, cells
}

// carried gives a row the colours the row before it ended in, closes the ones it ends in itself, and
// returns those for the next row, so text wrapped in the middle of a colour keeps it on every row.
func carried(row, worn string) (string, string) {
	after := worn
	for rest := row; ; {
		start := strings.Index(rest, "\x1b[")
		if start < 0 {
			break
		}
		end := strings.IndexFunc(rest[start+2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
		if end < 0 {
			break
		}
		code := rest[start : start+end+3]
		switch {
		case code == "\x1b[0m" || code == "\x1b[m":
			after = ""
		case strings.HasSuffix(code, "m"):
			after += code
		}
		rest = rest[start+end+3:]
	}
	if after != "" {
		row += "\x1b[0m"
	}
	return worn + row, after
}

// tableSeparator recognizes a table separator with at least two columns.
func tableSeparator(line string) bool {
	cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
	if len(cells) < 2 {
		return false
	}

	for _, cell := range cells {
		cell = strings.Trim(strings.TrimSpace(cell), ":")
		if len(cell) < 3 || strings.Trim(cell, "-") != "" {
			return false
		}
	}
	return true
}
