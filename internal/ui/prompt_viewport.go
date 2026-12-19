package ui

import (
	"slices"
	"strconv"
)

type promptIdentity struct {
	owner                 *conversation
	session, query        string
	position, left, right int
	text                  []rune
}

type promptScroll struct {
	identity promptIdentity
	edge     int
}

type promptViewport struct {
	rows                        []promptRow
	width, height, start, total int
}

func (a *App) promptIdentity() promptIdentity {
	left, right := a.Prompt.Selection()
	return promptIdentity{a.shown, a.shown.Session.ID, a.Prompt.SearchQuery(), a.Prompt.Pos, left, right, a.Prompt.Text}
}

func (id promptIdentity) matches(other promptIdentity) bool {
	return id.owner == other.owner && id.session == other.session && id.query == other.query &&
		id.position == other.position && id.left == other.left && id.right == other.right && slices.Equal(id.text, other.text)
}

func (a *App) scrollPrompt(edge int) {
	if _, owned := a.surfaceRegion("prompt"); owned {
		a.notice = "an extension owns the prompt presentation"
		return
	}

	a.projectedPrompt(0)
	id := a.promptIdentity()
	id.text = a.promptCache.text
	a.promptScroll = promptScroll{id, edge}
	a.promptFrame = promptFrame{}
}

func (a *App) reconcilePromptScroll() {
	if a.promptScroll.edge != 0 && !a.promptScroll.identity.matches(a.promptIdentity()) {
		a.promptScroll = promptScroll{}
	}
}

func (a *App) promptViewport(width, cap int) promptViewport {
	width, cap = max(1, width), max(1, cap)
	a.reconcilePromptScroll()
	projection := a.projectedPrompt(width)
	if len(projection.rows) > cap {
		rail := len(strconv.Itoa(len(a.Prompt.Text)+1)) + 2
		if cap == 1 {
			rail *= 2
		}
		width = max(1, width-rail)
		projection = a.projectedPrompt(width)
	}

	height, start := min(cap, len(projection.rows)), 0
	if a.promptCache.state.focused {
		start = max(0, projection.cursorRow-height+1)
	}

	switch a.promptScroll.edge {
	case -1:
		start = 0
	case 1:
		start = len(projection.rows) - height
	}
	start = min(start, len(projection.rows)-height)
	return promptViewport{projection.rows[start : start+height], width, height, start, len(projection.rows)}
}
