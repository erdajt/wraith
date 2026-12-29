package ui

const latestUserPreviewBytes = 1024

type latestUserCache struct {
	session, content, thinking string
	index                      int
	edited, interrupted        bool
	id, text                   string
	truncated                  bool
}

// latestUserStatus retains one bounded preview and the existing content address.
func (a *App) latestUserStatus() map[string]any {
	shown := a.shown.Session
	for index := len(shown.Messages) - 1; index >= 0; index-- {
		message := shown.Messages[index]
		if message.Role != "user" || message.Notice() {
			continue
		}

		cached := &a.latestUser
		if cached.session != shown.ID || cached.index != index || cached.content != message.Content || cached.thinking != message.Thinking || cached.edited != message.Edited || cached.interrupted != message.Interrupted {
			preview := workspacePreview(message.Content, latestUserPreviewBytes)
			*cached = latestUserCache{
				session: shown.ID, index: index, content: message.Content, thinking: message.Thinking,
				edited: message.Edited, interrupted: message.Interrupted,
				id: workspaceMessageID(shown, index), text: workspacePreview(preview, latestUserPreviewBytes),
				truncated: len(message.Content) > latestUserPreviewBytes || len(preview) > latestUserPreviewBytes,
			}
		}
		return map[string]any{"id": cached.id, "text": cached.text, "truncated": cached.truncated}
	}

	a.latestUser = latestUserCache{}
	return nil
}

// workingStatus distinguishes running work from permission waits and completed tool replies.
func (c *conversation) workingStatus(waited bool) bool {
	if c.agentStopped || c.ended || c.ending != "" || c.held != nil || c.decision != nil {
		return false
	}
	if c.popup != nil && (c.popup.Kind == "overflow" || c.popup.Kind == "compact-notes") {
		return false
	}

	if c.busy || c.policyCancel != nil {
		return true
	}
	if c.proposal != nil {
		return false
	}
	if c.made() != nil && c.made().result != nil {
		result := c.made().result
		if result.read != nil && !result.read.settled || result.change != nil && !result.change.settled {
			return false
		}
	}

	return waited || c.made() != nil && c.made().result == nil
}
