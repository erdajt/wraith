package ui

import (
	"strings"

	"github.com/erdajt/wraith/internal/terminal"
)

// terminalText flattens retained terminal rows, omitting wide-cell continuations and trailing blanks.
func terminalText(s *terminal.Screen) string {
	var lines []string
	for _, rows := range [][][]terminal.Cell{s.History, s.Cells} {
		for _, row := range rows {
			var line strings.Builder
			for _, cell := range row {
				if cell.Width < 0 {
					continue
				}
				if cell.Text == "" {
					line.WriteByte(' ')
				} else {
					line.WriteString(cell.Text)
				}
			}
			lines = append(lines, strings.TrimRight(line.String(), " "))
		}
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}
