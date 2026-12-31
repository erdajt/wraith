package ui

// helpItems builds the command reference with bindings from the active configuration.
func (a *App) helpItems() []item {
	items := make([]item, 0, len(a.pluginManifest.CommandCatalog)+16)
	waits := true
	for _, entry := range a.pluginManifest.CommandCatalog {
		if a.idleCommand(entry) {
			waits = false
			continue
		}
		command := a.commandPresentation(entry)
		if command.Name == "h" || command.Name == "?" {
			continue
		}
		items = append(items, item{Label: "/" + command.Name, Value: command.Name, Detail: command.Description})
	}

	entries := [][3]string{
		{a.Config.Keys["send"] + " · :w", "send the prompt", "send"},
		{a.Config.Keys["editor"], "edit the focused prompt or message; user-message edits fork", "edit"},
		{a.Config.Keys["focus"], "switch prompt and conversation focus", "focus"},
		{a.Config.Leader, "open command binding hints", "commands"},
		{"/settings.appearance", "open categories directly; ? explains settings", "settings"},
		{"insert: up/down", "recall submitted input and restore the draft", "recall"},
		{"normal: / n N", "search the focused buffer and highlight matches", "search"},
		{"h j k l · w b e · 0 ^ $ · { }", "cursor motions; numeric prefixes repeat", "move"},
		{"v V ctrl+v · y Y · ye · yf,", "visual selection and clipboard yanks", "yank"},
		{":s/old/new/ · Qa … q · @a", "replace text; record keys and type them again", "replace"},
		{"chat: [ ] · enter", "select a message or open its command", "select"},
		{a.Config.Keys["thinking_toggle"], "expand or collapse thinking or an activity row", "toggle"},
		{a.Config.Keys["job_background"], "let the assistant go on without what it is waiting for", "background"},
		{"normal: q · " + a.Config.Keys["quit"], "close a window; quit key exits all; leaving with an unsent draft requires a decision; :q! empties the prompt of all windows", "quit"},
	}
	for _, entry := range entries {
		if entry[2] == "background" && !waits {
			continue
		}
		items = append(items, item{Label: entry[0], Value: entry[2], Detail: entry[1]})
	}
	return items
}
