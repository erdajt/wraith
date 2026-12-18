package ui

import "strings"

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
		a.inspection = &menu{Kind: "draft-preview", Preview: &preview{draft: ref, follow: true}}
		a.visualMode, a.keyPending = "", nil
		a.updateInspection(d)
		a.flushInspection()
		return
	}
}

func (a *App) updateInspection(d *draftStream) {
	m := d.owner.inspection
	if m == nil || m.Preview.draft.attempt != d.attempt {
		return
	}
	p := m.Preview
	p.status = d.status
	for _, source := range d.sources {
		if source.index != p.draft.index || source.native != p.draft.native {
			continue
		}
		m.Title = source.title()
		latest := source.projection
		latest.subject = ""
		if latest != p.latest {
			latest.body, latest.before = strings.Clone(latest.body), strings.Clone(latest.before)
			p.latest, p.pending = latest, true
		}
		return
	}
}

// flushInspection leaves in-progress input on the exact text it started against.
func (a *App) flushInspection() {
	if a.shown == nil || a.shown.inspection == nil || len(a.keyPending) > 0 {
		return
	}
	p := a.shown.inspection.Preview
	if !p.pending || p.commandMode {
		return
	}
	for _, r := range p.readers {
		if r != nil && (r.Buffer.Mode != "normal" || r.Buffer.Pending != "" || r.Buffer.Count != "" || r.Buffer.OperatorCount != "") {
			return
		}
	}
	latest := p.latest
	if p.readers[0] == nil || p.draft.field != latest.field || p.beforeField != latest.beforeField {
		p.readers = [2]*reader{newReader(latest.body), nil}
		p.active, p.offset = 0, 0
		p.lines, p.changed = [2][]int{}, [2]map[int]bool{}
		if latest.beforeField != "" {
			p.readers[1], p.active = p.readers[0], 1
			p.readers[0] = newReader(latest.before)
			p.align()
		}
		p.draft.field, p.beforeField = latest.field, latest.beforeField
	} else {
		r := p.readers[p.active]
		offset := r.Offset
		if p.readers[1] != nil {
			offset = p.offset
		}
		row := p.cursorRow() - offset
		if p.readers[1] == nil {
			r.Buffer.SyncText(latest.body, true)
			r.Offset = max(0, p.cursorRow()-row)
		} else {
			p.readers[0].Buffer.SyncText(latest.before, true)
			p.readers[1].Buffer.SyncText(latest.body, true)
			p.align()
			p.offset = max(0, p.cursorRow()-row)
		}
	}
	p.pending, p.keepOffset = false, true
	if p.follow {
		p.tail()
	}
}

func (p *preview) tail() {
	b := p.readers[p.active].Buffer
	b.Pos, p.keepOffset = max(0, len(b.Text)-1), false
}
