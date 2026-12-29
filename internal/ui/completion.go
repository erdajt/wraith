package ui

import "strings"

type commandSpec struct {
	Name, Description string
	NeedsArgument     bool
	Anywhere          bool
}

// an own command changes the user's own conversation or the provider, and is refused while an agent is on screen.
const own, anywhere = false, true

var commandSpecs = []commandSpec{
	{"reload", "reload yaml and init.lua atomically", false, own},
	{"bare", "go on without packages until the next reload or start", false, own},
	{"keymaps", "inspect active keymaps and action names", false, anywhere},
	{"env", "manage private variables and descriptions", false, own},
	{"provider", "choose or switch the model backend", false, own},
	{"login", "sign a provider profile in with chatgpt", false, own},
	{"logout", "sign a provider profile out of chatgpt", false, own},
	{"jobs", "inspect live session commands and cancel jobs", false, anywhere},
	{"background", "let the command the assistant is waiting on carry on in the background", false, anywhere},
	{"undo", "give the files the assistant changed in its last turn back what they held before", false, anywhere},
	{"file-recovery", "inspect interrupted file history and choose how to recover it", false, anywhere},
	{"history", "browse approved commands and saved output", false, anywhere},
	{"clear", "start a clean chat and retain saved history", false, own},
	{"help", "show commands and key bindings", false, anywhere},
	{"mode", "choose how the assistant runs things: blocks, manual, auto or dangerous", true, anywhere},
	{"model", "choose a model for the active provider", false, anywhere},
	{"settings", "configure the workspace", false, own},
	{"theme", "choose a color theme", false, anywhere},
	{"think", "set the thinking level of the model", false, own},
	{"context", "inspect context usage", false, anywhere},
	{"compact", "archive and compact older turns; words after it say what to keep", false, own},
	{"cancel", "end the reply and stop the agents", false, anywhere},
	{"pending", "open the request the assistant is waiting to ask", false, anywhere},
	{"instructions", "edit global user instructions", false, own},
	{"remember", "append a global instruction", true, own},
	{"pin", "preserve an exact fact in this chat", true, own},
	{"pins", "list pinned facts", false, anywhere},
	{"unpin", "remove a numbered pin", true, own},
	{"edit", "edit the draft externally", false, anywhere},
	{"edit-response", "edit the selected assistant response", false, own},
	{"resume", "choose a saved chat or resume an id", false, anywhere},
	{"archives", "browse original context snapshots", false, own},
	{"restore", "restore an archive filename", true, own},
	{"export", "export the active context", false, anywhere},
	{"retry", "retry an interrupted request", false, own},
	{"set", "set a configuration key and value", true, own},
	{"quit", "save and exit", false, own},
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
			matches = append(matches, commandSpec{Name: name + " " + choice.Text, Description: choice.Detail})
		}
	}
	return matches
}
