package ui

import (
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
)

type draftStream struct {
	attempt   *draftAttempt
	owner     *conversation
	serial    uint64
	recipes   map[string]plugin.ToolPreview
	calls     [ollama.MaxCalls]draftCall
	scheduled bool
	revision  uint64
	text      string
	sources   []draftSource
	status    string
}

type draftCall struct {
	name, arguments strings.Builder
	seen, limited   bool
}

type draftRefresh struct{ stream *draftStream }

// startDrafts freezes presentation recipes for one response attempt.
func (a *App) startDrafts(previous *draftStream) {
	d := &draftStream{attempt: new(draftAttempt), owner: a.conversation, serial: a.streamSerial}
	if previous != nil {
		d.recipes = previous.recipes
	} else if a.Client.Tools == a.pluginManifest.ToolCatalog {
		d.recipes = make(map[string]plugin.ToolPreview)
		for _, tool := range a.pluginManifest.Tools {
			if tool.Preview != (plugin.ToolPreview{}) {
				d.recipes[tool.Name] = tool.Preview
			}
		}
	}
	a.drafts = d
}

// takeDrafts coalesces the text and the bounded fragments of calls without admitting any.
func (a *App) takeDrafts(m streamMsg) tea.Cmd {
	d := a.drafts
	if d == nil || d.status != "" {
		return nil
	}
	changed := m.Chunk.Message.Content != ""
	for _, delta := range m.Chunk.Drafts {
		if delta.Index < 0 || delta.Index >= len(d.calls) {
			continue
		}
		call := &d.calls[delta.Index]
		if call.limited {
			continue
		}
		changed = changed || !call.seen || delta.Name != "" || delta.Arguments != ""
		call.seen = true
		if len(delta.Name) > 128-call.name.Len() || len(delta.Arguments) > modeltool.MaxArguments-call.arguments.Len() {
			call.limited = true
			continue
		}
		call.name.WriteString(delta.Name)
		call.arguments.WriteString(delta.Arguments)
	}
	if !changed || d.scheduled {
		return nil
	}
	d.scheduled = true
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return draftRefresh{d} })
}

// refresh caches source values once per coalesced update; rendering consumes only this snapshot.
func (d *draftStream) refresh(content string) {
	previous := d.sources
	d.text, d.sources = content, nil
	for index := range d.calls {
		call := &d.calls[index]
		if call.seen {
			source := draftSource{index: index, name: call.name.String(), arguments: call.arguments.String(), limited: call.limited, command: call.name.String() == contextual.CommandTool}
			d.sources = append(d.sources, d.project(source, previous))
		}
	}
	for i := range d.sources {
		s := &d.sources[i]
		reused := false
		for _, old := range previous {
			if old.index == s.index && old.projection.body == s.projection.body {
				s.tail, reused = old.tail, true
				break
			}
		}
		if !reused {
			s.tail = previewTail(s.projection.body)
		}
	}
	if !slices.Equal(previous, d.sources) {
		d.revision++
	}
}

// refreshDrafts ignores obsolete attempts before touching their scheduling state.
func (a *App) refreshDrafts(d *draftStream) tea.Cmd {
	if a.drafts != d || a.streamSerial != d.serial || a.ended || a.streamStopped || d.status != "" || !d.scheduled {
		return nil
	}
	d.scheduled = false
	d.refresh(a.partial.Content)
	a.updateInspection(d)
	return nil
}

// endDrafts freezes the first terminal state, including bytes received before cancellation.
func (a *App) endDrafts(status, content string) {
	if d := a.drafts; d != nil && d.status == "" {
		d.refresh(content)
		d.status, d.scheduled = status, false
		a.updateInspection(d)
	}
}
