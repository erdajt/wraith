package ui

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/variables"
	"github.com/erdajt/wraith/internal/vim"
)

type editorOrigin struct {
	owner, shown   *conversation
	permission     *menu
	proposal       *proposal
	input          *vim.Buffer
	key, draft     string
	digest, target [32]byte
	runtime        *plugin.Runtime
	variables      variables.Snapshot
	invalid        bool
	next           int
}

type editorResumeMsg struct {
	origin  *editorOrigin
	ordinal int
	message tea.Msg
	last    bool
}

func (origin *editorOrigin) capture(a *App) {
	origin.shown, origin.input = a.shown, a.Prompt
	origin.draft, origin.digest, origin.runtime = a.Prompt.String(), configDigest(a.Config), a.plugins
	a.within(origin.owner, func() tea.Cmd {
		origin.key, origin.target, origin.variables = a.keyOwner(), a.pluginTarget(), a.Variables
		return nil
	})
}

// reconcileEditor makes intervening input changes revoke an editor's continuation permanently.
func (a *App) reconcileEditor() {
	origin := a.editorOrigin
	if origin == nil || origin.invalid {
		return
	}
	select {
	case <-a.done:
		origin.invalid = true
		return
	default:
	}
	if !slices.Contains(a.conversations(), origin.owner) || origin.shown != a.shown || origin.input != a.Prompt || origin.draft != a.Prompt.String() || origin.digest != configDigest(a.Config) || origin.runtime != a.plugins {
		origin.invalid = true
		return
	}
	a.within(origin.owner, func() tea.Cmd {
		origin.invalid = origin.key != a.keyOwner() || origin.target != a.pluginTarget() || !origin.variables.Equal(a.Variables)
		return nil
	})
}

// resumeEditorTail checks actual delivery without mistaking its own effects for unrelated input.
func (a *App) resumeEditorTail(message editorResumeMsg) tea.Cmd {
	origin := message.origin
	if origin == nil || origin.next != message.ordinal {
		return nil
	}
	origin.next++
	select {
	case <-a.done:
		origin.invalid = true
	default:
	}
	if a.editorOrigin != origin || origin.invalid {
		if message.last && a.editorOrigin == origin {
			a.editorOrigin = nil
		}
		return a.discardEditorTail(message.message)
	}

	a.editorOrigin = nil
	cmd := a.within(origin.owner, func() tea.Cmd {
		if effect, ok := message.message.(pluginResultMsg); ok {
			effect.Owner, effect.Draft, effect.Digest, effect.Target = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget()
			message.message = effect
		}
		_, next := a.Update(message.message)
		return next
	})
	if a.editorOrigin == nil && !message.last {
		select {
		case <-a.done:
			return cmd
		default:
		}
		if !slices.Contains(a.conversations(), origin.owner) || origin.shown != a.shown {
			origin.invalid = true
		} else {
			origin.capture(a)
		}
		a.editorOrigin = origin
	}
	return cmd
}

// discardEditorTail releases unconsumed callback ownership without replaying queued keys.
func (a *App) discardEditorTail(message tea.Msg) tea.Cmd {
	if effect, ok := message.(pluginResultMsg); ok {
		said := a.shown.notice
		a.missedEdit(&effect, a.notice)
		a.shown.notice = said
		discardPluginSchedules(effect)
		discardPluginResources(effect)
		discardPluginSurfaces(effect)
		if next := remainingPluginSchedules(effect); len(next.IDs) > 0 {
			return func() tea.Msg { return next }
		}
	}
	return nil
}
