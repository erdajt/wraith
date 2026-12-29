package plugin

import (
	"slices"
	"strings"
	"testing"
)

// TestAQuestionToTheModelIsChecked refuses what no provider could answer before anything is sent.
func TestAQuestionToTheModelIsChecked(t *testing.T) {
	said := func(role, content string) AskMessage { return AskMessage{Role: role, Content: content} }
	hello := []AskMessage{said("user", "hello")}
	for name, c := range map[string]struct {
		options WorkspaceOptions
		refused string
	}{
		"a prompt":          {options: WorkspaceOptions{Messages: hello, MaxTokens: 1}},
		"everything":        {options: WorkspaceOptions{Messages: []AskMessage{said("system", "judge"), said("user", "a"), said("assistant", "b"), said("user", strings.Repeat("c", 255<<10))}, Format: "json", MaxTokens: 4096, TimeoutMS: 120000}},
		"no messages":       {options: WorkspaceOptions{MaxTokens: 1}, refused: "1 to 64"},
		"too many":          {options: WorkspaceOptions{Messages: slices.Repeat(hello, 65), MaxTokens: 1}, refused: "1 to 64"},
		"too much text":     {options: WorkspaceOptions{Messages: []AskMessage{said("user", strings.Repeat("c", 257<<10))}, MaxTokens: 1}, refused: "256 kib"},
		"an empty message":  {options: WorkspaceOptions{Messages: []AskMessage{said("user", " ")}, MaxTokens: 1}, refused: "needs text"},
		"an answer last":    {options: WorkspaceOptions{Messages: append(hello, said("assistant", "hi")), MaxTokens: 1}, refused: "last message"},
		"a late system":     {options: WorkspaceOptions{Messages: append(hello, said("system", "judge"), hello[0]), MaxTokens: 1}, refused: "only the first"},
		"an unknown role":   {options: WorkspaceOptions{Messages: append([]AskMessage{said("tool", "x")}, hello...), MaxTokens: 1}, refused: "from the user or the assistant"},
		"no limit":          {options: WorkspaceOptions{Messages: hello}, refused: "max_tokens"},
		"too high a limit":  {options: WorkspaceOptions{Messages: hello, MaxTokens: 4097}, refused: "max_tokens"},
		"too long a wait":   {options: WorkspaceOptions{Messages: hello, MaxTokens: 1, TimeoutMS: 120001}, refused: "timeout_ms"},
		"an unknown format": {options: WorkspaceOptions{Messages: hello, MaxTokens: 1, Format: "xml"}, refused: "format"},
	} {
		err := WorkspaceQuery{Kind: "model.ask", Options: c.options}.Validate()
		if (err == nil) != (c.refused == "") || err != nil && !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
