package ui

import "strings"

var subcommands = map[string][]commandSpec{
	"settings": {
		{"settings.model", "model, thinking, context and startup", false, own},
		{"settings.execution", "agent or blocks mode and command budgets", false, own},
		{"settings.context", "compaction policy and limits", false, own},
		{"settings.environment", "variable persistence across chats and directories", false, own},
		{"settings.appearance", "themes, transparency, thinking and mouse", false, own},
		{"settings.terminals", "pane geometry, colors and shell", false, own},
		{"settings.keys", "leader, bindings and editor", false, own},
		{"settings.packages", "what the installed packages let you choose", false, own},
	},
}

// commandChoices offers child commands only after a recognized parent and dot.
func commandChoices(query string) []commandSpec {
	if parent, _, ok := strings.Cut(query, "."); ok {
		return subcommands[parent]
	}
	return commandSpecs
}
