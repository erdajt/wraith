package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
)

// thinkingChoices are the levels a model can be picked with: the model's own default first, then what it takes.
func thinkingChoices(thinking ollama.Thinking) []string {
	choices := []string{"auto"}
	for _, value := range thinking.Values {
		switch level := value.(type) {
		case bool:
			choices = append(choices, map[bool]string{true: "on", false: "off"}[level])
		case string:
			if level != "" && !slices.Contains(choices, level) {
				choices = append(choices, level)
			}
		}
	}
	return choices
}

// capacity writes a context size the short way a row has room for.
func capacity(tokens int) string {
	switch {
	case tokens >= 1000000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1e6), ".0") + "m context"
	case tokens >= 1000:
		return fmt.Sprintf("%dk context", tokens/1000)
	case tokens > 0:
		return fmt.Sprintf("%d context", tokens)
	}
	return ""
}

// modelMenu lists a provider's models with the thinking levels each one takes, chosen sideways on its row.
// the model in use opens selected, at the level in use. a cli's list and anthropic's keep the order they come in,
// which puts the default or the newest first; other lists are sorted by name.
func (a *App) modelMenu(kind, provider string, models []ollama.Model) *menu {
	if !slices.Contains([]string{"claude-cli", "codex-cli", "anthropic", "chatgpt"}, a.Config.Providers[provider].Kind) {
		models = slices.Clone(models)
		slices.SortStableFunc(models, func(x, y ollama.Model) int { return strings.Compare(x.Name, y.Name) })
	}
	m := &menu{Kind: kind, Prefix: provider, Title: provider + " models", Hints: "h/l thinking level", Levels: map[string][]string{}, Level: map[string]int{}}
	if a.home != nil {
		// an agent takes a model of its own and keeps the thinking level of the workspace.
		m.Title, m.Hints = "a model for "+a.named(a.conversation)+" · "+provider, ""
	}
	for i, model := range models {
		var detail []string
		for _, part := range []string{model.Label, modelSize(model.Size), capacity(model.Context)} {
			if part != "" && part != model.Name {
				detail = append(detail, part)
			}
		}
		m.Items = append(m.Items, item{model.Name, model.Name, strings.Join(detail, " · ")})
		if a.home == nil {
			m.Levels[model.Name] = thinkingChoices(model.Thinking)
		}
		if provider == a.Config.Provider && model.Name == a.Session.Model {
			m.Index = i
			m.Level[model.Name] = max(0, slices.Index(m.Levels[model.Name], a.Config.Thinking))
		}
	}
	return m
}

// level is the thinking level chosen for a model of the menu.
func (m *menu) level(model string) string {
	if levels := m.Levels[model]; len(levels) > 0 {
		return levels[min(m.Level[model], len(levels)-1)]
	}
	return "auto"
}

// turnLevel moves the selected model's thinking level one way, stopping at either end.
func (m *menu) turnLevel(step int) {
	if m.Index < 0 || m.Index >= len(m.Items) {
		return
	}
	model := m.Items[m.Index].Value
	m.Level[model] = max(0, min(len(m.Levels[model])-1, m.Level[model]+step))
}

// pickModel takes a model and the thinking level chosen with it, once the reply being written has ended.
func (a *App) pickModel(model, level string) tea.Cmd {
	return a.later("set model", "model = "+model, false, func() tea.Cmd { return a.selectModel(model, level) })
}

// selectModel saves a model with its thinking level for the provider in use and loads it.
func (a *App) selectModel(model, level string) tea.Cmd {
	if a.demo {
		a.notice = "settings are read-only in demo mode"
		return nil
	}
	if a.home != nil {
		return a.agentModel(model)
	}
	c := a.Config
	c.Model, c.Thinking = model, level
	c.Providers = maps.Clone(c.Providers)
	p := c.Providers[c.Provider]
	p.Model = model
	c.Providers[c.Provider] = p
	if err := c.Validate(); err != nil {
		a.notice = err.Error()
		return nil
	}
	if err := a.saveConfig(c); err != nil {
		a.notice = err.Error()
		return nil
	}
	a.Config, a.Info, a.Session.Model = c, ollama.Info{}, model
	a.notice = "saved model = " + model
	if level != "auto" {
		a.notice += " · thinking = " + level
	}
	a.persist("model changed")
	return a.probe()
}

// agentModel gives the agent on screen a model of its own from the provider in use. the user's conversation and
// the saved choice keep theirs, and the agent keeps its model when it is woken later.
func (a *App) agentModel(model string) tea.Cmd {
	c := a.Config
	c.Model = model
	if err := c.Validate(); err != nil {
		a.notice = err.Error()
		return nil
	}
	a.Session.Model, a.Session.OwnModel, a.Info = model, true, ollama.Info{}
	a.persist("model changed")
	a.notice = a.named(a.conversation) + " answers with " + model + " from here on · your own conversation keeps " + a.home.Session.Model
	return a.probe()
}
