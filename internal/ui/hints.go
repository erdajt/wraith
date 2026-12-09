package ui

import (
	"regexp"
	"strings"

	"github.com/erdajt/wraith/internal/config"
)

// keyed finds the part of a notice that names a key or a command to use next: "ctrl+c cancels", "press esc",
// "/retry", ":w sends".
var keyed = regexp.MustCompile(`^(press |then |or )?((ctrl|alt|shift)\+\S+|enter|esc|tab|space|:[a-z]+!?|/[a-z][a-z-]*)( |;|$)`)

// untipped drops the parts of a notice that only name a key or a command. what happened stays; what to press
// next is a tip, and is drawn only for a user who wants tips.
func untipped(text string) string {
	parts := strings.Split(text, " · ")
	kept := parts[:1]
	for _, part := range parts[1:] {
		if !keyed.MatchString(part) {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}

// hintColor chooses the semantic color for a keybinding's action.
func hintColor(action string, p palette) string {
	words := strings.Fields(strings.ToLower(action))
	if len(words) == 0 {
		return p.Accent
	}
	switch strings.TrimPrefix(words[0], "/") {
	case "quit", "q", "exit", "close", "closes":
		return p.HintQuit
	case "refresh", "reload", "retry", "terminal-restart":
		return p.HintRefresh
	case "cancel", "cancels", "reject", "rejects", "reset", "resets", "dismisses", "clear", "clears", "remove", "unpin", "normal/cancel":
		return p.HintCancel
	default:
		return p.Accent
	}
}

// keyHints colors keybinding descriptions while retaining muted separators.
func keyHints(text string, p palette) string {
	if !p.Tips {
		return ""
	}
	parts := strings.Split(clean(text), " · ")
	for i, part := range parts {
		key, action, _ := strings.Cut(part, " ")
		if action == "" {
			parts[i] = bold(hintColor(key, p), key)
			continue
		}
		c := hintColor(action, p)
		parts[i] = bold(c, key)
		parts[i] += ink(c, " "+action)
	}
	return strings.Join(parts, ink(p.Muted, " · "))
}

// noticeText colors recognized bindings and commands within a sanitized notice.
func (a *App) noticeText(text string, p palette) string {
	if !p.Tips {
		text = untipped(text)
	}
	phrases := [][2]string{
		{a.Config.Keys["send"] + " sends", "send"},
		{a.Config.Keys["send"] + " send", "send"},
		{a.Config.Keys["editor"] + " editor", "edit"},
		{"press " + a.Config.Keys["cancel"], "cancel"},
		{a.Config.Keys["terminal_unfocus"] + " returns focus", "focus"},
		{"shift+pgup scrolls", "scroll"}, {"enter to execute", "run"},
		{"enter runs the command", "run"}, {"enter inserts the command", "run"},
		{"enter executes", "run"}, {"esc returns to normal mode", "return"},
		{"press esc", "return"}, {":w", "send"},
		{"/retry", "retry"}, {"/terminal-restart", "terminal-restart"},
		{"/cancel", "cancel"}, {"/help", "help"}, {"/resume", "resume"}, {"/think", "think"}, {"/jobs", "jobs"},
	}
	replacements := make([]string, 0, len(phrases)*2)
	for _, phrase := range phrases {
		replacements = append(replacements, phrase[0], bold(hintColor(phrase[1], p), phrase[0]))
	}
	return strings.NewReplacer(replacements...).Replace(clean(text))
}

// tip is a key tip together with what joins it to the text before it. with tips off neither is drawn.
func tip(lead, text string, p palette) string {
	if !p.Tips {
		return ""
	}
	return lead + keyHints(text, p)
}

// opening is the notice a new workspace starts with: the three things to know first, for a user who wants tips.
func opening(c config.Config) string {
	if !c.Tips {
		return ""
	}
	return "/help commands · " + c.Keys["send"] + " send · " + c.Keys["editor"] + " editor"
}
