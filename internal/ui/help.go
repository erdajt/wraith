package ui

// helpItems builds the command reference with bindings from the active configuration.
func (a *App) helpItems() []item {
	items := make([]item, 0, len(a.pluginManifest.CommandCatalog)+16)
	for _, entry := range a.pluginManifest.CommandCatalog {
		command := a.commandPresentation(entry)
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
		{"v V · y Y · ye · yf,", "visual selection and clipboard yanks", "yank"},
		{"chat: [ ] · enter", "select a message or open its command", "select"},
		{a.Config.Keys["thinking_toggle"], "expand or collapse thinking or an activity row", "toggle"},
		{a.Config.Keys["terminal_overlay"] + " · " + a.Config.Keys["terminal_split"], "scratch shell and side shell", "shell"},
		{"terminal: esc esc", "normal mode over the shell's text; i returns to live input", "copy"},
		{a.Config.Keys["output_share"], "share output explicitly when automatic sharing is off", "share"},
		{a.Config.Keys["job_background"], "let the command the assistant is waiting on carry on in the background", "background"},
		{a.Config.Keys["agent_next"] + " · " + a.Config.Keys["agent_previous"] + " · chat: gt gT", "step through your conversation and its agents; what you send goes to the one on screen", "agents"},
		{"/jobs: x · enter", "stop a running command or agent; open its output or its conversation", "jobs"},
		{"normal: q · " + a.Config.Keys["quit"], "close a window; quit key exits all; unsent drafts require a decision", "quit"},
	}
	for _, entry := range entries {
		items = append(items, item{Label: entry[0], Value: entry[2], Detail: entry[1]})
	}
	return items
}
