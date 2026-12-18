package ui

// preview input follows the shown conversation, including lent approvals.
func (a *App) previewMenu() *menu {
	if a.onScreen() && a.inspection != nil {
		return a.inspection
	}
	if a.popup != nil && a.popup.Preview != nil {
		return a.popup
	}
	return nil
}

func (a *App) inspectDraft(ref draftRef) {
	d := a.drafts
	if !a.onScreen() || a.editing || a.lent != nil || a.pluginDialog != nil || a.popup != nil || a.inspection != nil || d == nil || d.owner != a.conversation || ref.attempt == nil || d.attempt != ref.attempt {
		return
	}
	for _, source := range d.sources {
		if source.index != ref.index || source.native != ref.native || ref.field != "" && ref.field != source.projection.field {
			continue
		}
		ref.field = source.projection.field
		p := &preview{draft: ref, status: d.status}
		p.readers[0] = newReader(cleanText(source.projection.body))
		if source.projection.beforeField != "" {
			p.readers[1], p.active = p.readers[0], 1
			p.readers[0] = newReader(cleanText(source.projection.before))
			p.align()
		}
		title := source.name
		if title == "" {
			title = "request"
		}
		if source.projection.subject != "" {
			title += " · " + source.projection.subject
		}
		a.inspection = &menu{Kind: "draft-preview", Title: title, Preview: p}
		a.visualMode, a.keyPending = "", nil
		return
	}
}
