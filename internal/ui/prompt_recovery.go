package ui

import (
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/vim"
)

type promptClaim struct {
	owner  *conversation
	buffer *vim.Buffer
	saved  string
}

// claimedPrompt retains the owner of recovered input across watch navigation.
func (a *App) claimedPrompt() *promptClaim {
	if a.promptClaim != nil && a.promptClaim.buffer == a.Prompt {
		return a.promptClaim
	}
	return nil
}

// queuedPromptClaim snapshots the saved baseline that accepted words replace.
func (a *App) queuedPromptClaim() *string {
	claim := a.claimedPrompt()
	if claim == nil || claim.owner != a.conversation {
		return nil
	}
	saved := claim.saved
	return &saved
}

// recoverPrompt opens saved child input only when the shared input is free.
func (a *App) recoverPrompt() {
	if a.Session.Draft == "" || a.queuedSaved != nil && a.Session.Draft == *a.queuedSaved {
		return
	}
	if a.Prompt.String() != "" {
		if claim := a.claimedPrompt(); claim == nil || claim.owner != a.conversation {
			a.notice += " · saved input retained; finish or clear this draft, then watch again"
		}
		return
	}

	a.resetPrompt(a.Session.Draft)
	a.promptClaim = &promptClaim{owner: a.conversation, buffer: a.Prompt, saved: a.Session.Draft}
	a.notice += " · saved unsent input restored"
}

// saveConversationDraft keeps accepted child words before their owner can leave the workspace.
func (a *App) saveConversationDraft(c *conversation, input, discard bool) error {
	claim := a.claimedPrompt()
	input = input && claim != nil && claim.owner == c
	if len(c.queued) == 0 && !input {
		return nil
	}

	candidate := c.Session.Clone()
	if c.queuedSaved != nil && candidate.Draft == *c.queuedSaved || input && candidate.Draft == claim.saved {
		candidate.Draft = ""
	}
	var words []string
	if !discard {
		words = slices.Clone(c.queued)
		if input && a.Prompt.String() != "" {
			words = append(words, a.Prompt.String())
		}
	}
	if candidate.Draft != "" {
		words = append(words, candidate.Draft)
	}
	candidate.Draft = strings.Join(words, "\n\n")
	if err := a.Store.Save(candidate); err != nil {
		return err
	}

	c.Session = candidate
	c.queued, c.given, c.queuedSaved, c.queuedDraft = nil, nil, nil, false
	if input {
		a.Prompt.Set("")
		a.promptClaim = nil
	}
	return nil
}
