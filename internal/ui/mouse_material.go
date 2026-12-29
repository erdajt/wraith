package ui

import "github.com/erdajt/wraith/internal/contextual"

func (a *App) mouseMaterial(source mouseSource) (mouseMaterial, bool) {
	var input mouseMaterial
	index := source.message
	switch source.section {
	case "message":
		if index < 0 || index >= len(a.Session.Messages) {
			return input, false
		}
		input.message = a.Session.Messages[index]
		input.context = [4]bool{answered(a.Session.Messages, index), a.thinkingOpen(index), a.activityOpen(index)}
		if input.message.Role == "assistant" {
			input.mention = contextual.Put(input.message)
		}
		if index > 0 && input.message.Evidence != nil && input.message.Evidence.Tool == "" {
			previous := a.Session.Messages[index-1]
			input.fixed = append(input.fixed, previous.Role)
			if previous.Role == "assistant" {
				input.fixed = append(input.fixed, contextual.Put(previous))
			}
		}
	case "partial", "draft":
		if index != len(a.Session.Messages) || !a.busy || a.streamStopped || a.compacting || a.executing || a.partial.Role != "assistant" {
			return input, false
		}
		input.serial = a.streamSerial
		if d := a.drafts; d != nil {
			if d.owner != a.conversation || d.serial != a.streamSerial || d.status != "" {
				return input, false
			}
			input.attempt = d.attempt
			input.context[2] = d.native
		}
		if source.section == "draft" {
			d := a.liveDrafts(index)
			s := d.source(source.draft)
			if s == nil {
				return input, false
			}
			input.fixed = []string{s.name, s.projection.field}
			input.growing = []string{s.projection.body}
			if s.native {
				if s.index < 0 || s.index >= len(d.calls) || !d.calls[s.index].seen || d.calls[s.index].limited {
					return input, false
				}
				call := &d.calls[s.index]
				input.growing = append(input.growing, call.name.String(), call.arguments.String())
			} else {
				input.growing = append(input.growing, a.partial.Content)
			}
			return input, true
		}

		input.message = a.partial
		input.message.Content, input.message.Thinking, input.message.Thought = "", "", 0
		content := a.partial.Content
		if d := a.drafts; d != nil && d.native {
			content = content[:min(d.proseEnd, len(content))]
		}
		input.growing = []string{content, a.partial.Thinking}
		input.mention = content
		if d := a.liveDrafts(index); d != nil {
			input.growing = append(input.growing, d.prose)
			input.mention = d.prose
		}
		input.context[0], input.context[1] = a.thinkingOpen(index), a.activityOpen(index)
	case "summary":
		input.fixed = []string{a.Session.Summary}
	case "queued":
		input.fixed = a.queued
	default:
		return input, false
	}
	return input, true
}

func mouseBudgetText(budget *mentionBudget, values ...string) bool {
	for _, value := range values {
		if len(value) > budget.bytes {
			return false
		}
		budget.bytes -= len(value)
	}
	return true
}

// mouseMaterialBudget counts raw dependencies before hashing or expanding them.
func mouseMaterialBudget(input mouseMaterial, budget *mentionBudget) bool {
	entries := 1 + len(input.fixed) + len(input.growing)
	if entries > budget.entries {
		return false
	}
	budget.entries -= entries
	m := input.message
	if !mouseBudgetText(budget, m.Role, m.Content, m.Shown, m.Thinking) || !mouseBudgetText(budget, input.fixed...) || !mouseBudgetText(budget, input.growing...) {
		return false
	}
	if call := m.Call; call != nil {
		if !mouseBudgetText(budget, call.ID, call.Name) || len(call.Arguments) > budget.bytes {
			return false
		}
		budget.bytes -= len(call.Arguments)
	}

	if e := m.Evidence; e != nil {
		if !mouseBudgetText(budget, e.ID, e.Kind, e.Command, e.Title, e.Tool, e.Directory, e.Status, e.Stopped, e.Error, e.Output, e.Diff, e.File, e.Target) {
			return false
		}
		if page := e.Page; page != nil {
			if len(page.Lines) > budget.entries {
				return false
			}
			budget.entries -= len(page.Lines)
			for _, line := range page.Lines {
				if !mouseBudgetText(budget, line.Text) {
					return false
				}
			}
		}
	}
	return true
}

func mouseCopySource(row rendered) mouseSource {
	source := mouseSource{message: row.Message, line: row.Source, section: row.Section, draft: row.Draft}
	if source.draft.attempt != nil {
		source.part = row.Part
	}
	return source
}

func (g *mouseGuard) allows(source mouseSource) bool {
	dependency := g.sources[mouseDependencyKey(source, g.messages)]
	return !g.invalid && dependency != nil && !dependency.invalid
}

func (g *mouseGuard) invalidate(source mouseSource) {
	if dependency := g.sources[mouseDependencyKey(source, g.messages)]; dependency != nil {
		dependency.invalid = true
	}
}
