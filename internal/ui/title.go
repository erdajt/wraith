package ui

import (
	"context"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

const (
	titleTimeout  = 30 * time.Second
	titleAttempts = 3
	titleExcerpt  = 400
	titleLength   = 60
)

const titleTask = "Name this conversation for the user's list of conversations. Reply with the title alone: three to six words, lowercase, no quotes and no full stop. Name the subject of the work, never the greeting. When the conversation has no subject yet, reply with the single word none."

type titleMsg struct {
	owner *conversation
	id    string
	reply string
	err   error
}

// startTitle asks the model to name the user's conversation; the user's first words stand in until it does.
func (a *App) startTitle() {
	if a.titledFor != a.Session.ID {
		a.titledFor, a.titled = a.Session.ID, 0
	}
	if a.demo || a.withheld() != "" || !a.Config.Titles || a.Session.Named || a.Session.Parent != "" || a.titling == a.Session.ID || a.titled >= titleAttempts {
		return
	}
	excerpt := func(text string) string {
		r := []rune(strings.TrimSpace(a.Variables.Redact(text)))
		return string(r[:min(len(r), titleExcerpt)])
	}
	var said []string
	for _, m := range a.Session.Messages {
		if (m.Role == "user" || m.Role == "assistant") && !m.Notice() && contextual.Put(m) != "" && len(said) < 6 {
			said = append(said, m.Role+": "+excerpt(contextual.Put(m)))
		}
	}
	think, err := a.Info.Think("off")
	predict := 32
	if err != nil {
		think, _ = a.Info.Think("low")
		predict = 512
	}
	call := ollama.Request{
		Model: a.Session.Model, Think: think, KeepAlive: a.Config.KeepAlive,
		Messages: []session.Message{{Role: "system", Content: titleTask}, {Role: "user", Content: strings.Join(said, "\n\n")}},
		Options:  ollama.Options{Context: a.contextLimit(), Predict: predict, Threads: a.Config.Threads},
	}
	a.titling = a.Session.ID
	a.titled++
	client, m := a.Client, titleMsg{owner: a.conversation, id: a.Session.ID}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), titleTimeout)
		defer cancel()
		response, err := client.Chat(ctx, call, nil)
		m.reply, m.err = response.Message.Content, err
		a.post(m)
	}()
}

// finishTitle keeps a usable answer as the title of the conversation it was asked about.
func (a *App) finishTitle(m titleMsg) tea.Cmd {
	if a.titling == m.id {
		a.titling = ""
	}
	title := titleFrom(m.reply)
	if m.err != nil || title == "" || a.Session.ID != m.id || a.Session.Named {
		return nil
	}
	a.Session.Title, a.Session.Named = a.Variables.Redact(title), true
	if err := a.Store.Save(a.Session); err != nil {
		a.notice = "save failed: " + err.Error()
	}
	return nil
}

// firstWords is the title a conversation has until the model names it: the start of the prompt, on one line.
func firstWords(text string) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	return string(r[:min(len(r), titleLength)])
}

// titleFrom reads a title out of a model's answer; none and anything that is not a short line are no title.
func titleFrom(reply string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	line = strings.Join(strings.Fields(clean(line)), " ")
	line = strings.TrimFunc(line, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r) })
	if r := []rune(line); len(r) > titleLength {
		line = strings.TrimSpace(string(r[:titleLength]))
	}
	if line == "" || strings.EqualFold(line, "none") {
		return ""
	}
	return line
}
