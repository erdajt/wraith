package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// BenchmarkLongChat takes one step of a workspace with a status line in conversations of growing length.
func BenchmarkLongChat(b *testing.B) {
	for _, length := range []int{10, 400, 1600} {
		steps := map[string]tea.Msg{
			"key":    tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")},
			"wheel":  tea.MouseMsg{X: 10, Y: 10, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress},
			"motion": tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")},
		}
		for _, name := range []string{"key", "wheel", "motion"} {
			b.Run(fmt.Sprintf("%s/%d", name, length), func(b *testing.B) {
				a := longChat(b, length)
				if name == "motion" {
					a.focus = "chat"
				}
				a.View()
				b.ReportAllocs()
				for b.Loop() {
					a.Update(steps[name])
					a.View()
				}
			})
		}
	}
}

// longChat is a workspace whose conversation has messages of prose, lists and code.
func longChat(b *testing.B, length int) *App {
	b.Helper()
	a := pluginFixture(b, `wraith.events.on("status_changed", function() end)`)
	a.width, a.height = 120, 40
	for i := range length {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: role, Content: fmt.Sprintf("message %d\n\n%s\n\n- one `item`\n- **another**\n\n```go\nfunc f() {}\n```", i, strings.Repeat("words of a sentence that wraps. ", 12))})
	}
	return a
}
