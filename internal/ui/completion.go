package ui

import "strings"

type commandSpec struct {
	Name, Description string
	NeedsArgument     bool
}

var commandSpecs = []commandSpec{
	{"reload", "reload yaml and init.lua atomically", false},
	{"bare", "go on without packages until the next reload or start", false},
	{"keymaps", "inspect active keymaps and action names", false},
	{"env", "manage private variables and descriptions", false},
	{"provider", "choose or switch the model backend", false},
	{"login", "sign a provider profile in with chatgpt", false},
	{"logout", "sign a provider profile out of chatgpt", false},
	{"jobs", "inspect live session commands and cancel jobs", false},
	{"background", "let the command the assistant is waiting on carry on in the background", false},
	{"undo", "give the files the assistant changed in its last turn back what they held before", false},
	{"file-recovery", "inspect interrupted file history and choose how to recover it", false},
	{"history", "browse approved commands and saved output", false},
	{"clear", "start a clean chat and retain saved history", false},
	{"help", "show commands and key bindings", false},
	{"mode", "choose how the assistant runs things: blocks, manual, auto or dangerous", true},
	{"model", "choose a model for the active provider", false},
	{"settings", "configure the workspace", false},
	{"theme", "choose a color theme", false},
	{"think", "set the thinking level of the model", false},
	{"context", "inspect context usage", false},
	{"compact", "archive and compact older turns; words after it say what to keep", false},
	{"cancel", "end the reply and stop the agents", false},
	{"pending", "open the request the assistant is waiting to ask", false},
	{"instructions", "edit global user instructions", false},
	{"remember", "append a global instruction", true},
	{"pin", "preserve an exact fact in this chat", true},
	{"pins", "list pinned facts", false},
	{"unpin", "remove a numbered pin", true},
	{"edit", "edit the draft externally", false},
	{"edit-response", "edit the selected assistant response", false},
	{"resume", "choose a saved chat or resume an id", false},
	{"archives", "browse original context snapshots", false},
	{"restore", "restore an archive filename", true},
	{"export", "export the active context", false},
	{"retry", "retry an interrupted request", false},
	{"set", "set a configuration key and value", true},
	{"quit", "save and exit", false},
}

// matchingCommands returns prefix matches with exact command names first.
func matchingCommands(query string) []commandSpec {
	var exact, matches []commandSpec
	for _, cmd := range commandChoices(query) {
		if cmd.Name == query {
			exact = append(exact, cmd)
		} else if strings.HasPrefix(cmd.Name, query) {
			matches = append(matches, cmd)
		}
	}
	return append(exact, matches...)
}

// slashDraft reports whether the prompt is editing a single-line slash command.
func (a *App) slashDraft() (string, bool) {
	text := a.Prompt.String()
	active := a.focus == "prompt" && a.Prompt.Mode == "insert" && !a.commandMode && !a.searchMode && strings.HasPrefix(text, "/") && !strings.ContainsRune(text, '\n')
	return strings.TrimPrefix(text, "/"), active
}

// commandDraft reports the command name being typed on the colon line or after a slash in the prompt.
func (a *App) commandDraft() (text, prefix string, active bool) {
	if a.commandMode {
		return a.command, ":", true
	}
	text, active = a.slashDraft()
	return text, "/", active
}

// completions resolves visible command choices and a valid selection index.
func (a *App) completions() ([]commandSpec, int, bool) {
	query, _, active := a.commandDraft()
	if !active || strings.ContainsRune(query, '\t') {
		return nil, 0, false
	}
	matches := a.pluginCommands(query)
	if strings.ContainsRune(query, ' ') {
		if matches = a.argumentChoices(query); len(matches) == 0 {
			return nil, 0, false
		}
	}
	index := 0
	if query == a.completionQuery {
		index = min(a.completionIndex, max(0, len(matches)-1))
	}
	return matches, index, true
}

// argumentChoices are the words a command offers for the start of its argument that begin with what is typed.
// each is the whole line it makes, so choosing one is choosing what runs.
func (a *App) argumentChoices(query string) []commandSpec {
	name, argument, _ := strings.Cut(query, " ")
	command, _, err := a.resolvePluginCommand(name)
	if err != nil || strings.ContainsRune(argument, ' ') {
		return nil
	}
	var matches []commandSpec
	for _, choice := range command.Choices {
		if strings.HasPrefix(choice.Text, argument) {
			matches = append(matches, commandSpec{name + " " + choice.Text, choice.Detail, false})
		}
	}
	return matches
}
