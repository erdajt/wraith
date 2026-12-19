package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/markdown"
	"github.com/rivo/uniseg"
)

const draftPreviewBytes = 4096

type draftTail struct {
	text        string
	line, start int
}

func previewTail(body string) draftTail {
	start := max(0, len(body)-draftPreviewBytes)
	for start < len(body) && !utf8.RuneStart(body[start]) {
		start++
	}
	end := len(body)
	for n := 0; n < config.MaxPreviewLines; n++ {
		at := strings.LastIndexByte(body[start:end], '\n')
		if at < 0 {
			break
		}
		end = start + at
		if n == config.MaxPreviewLines-1 {
			start = end + 1
		}
	}
	text := body[start:]
	return draftTail{text: text, line: strings.Count(body, "\n") - strings.Count(text, "\n"), start: start - strings.LastIndexByte(body[:start], '\n') - 1}
}

func (a *App) liveDrafts(index int) *draftStream {
	d := a.drafts
	if index == len(a.Session.Messages) && a.busy && !a.compacting && !a.executing && a.partial.Role == "assistant" && d != nil && d.owner == a.conversation && d.serial == a.streamSerial && len(d.sources) > 0 {
		return d
	}
	return nil
}

func (d *draftStream) source(ref draftRef) *draftSource {
	if d == nil || ref.attempt == nil || ref.attempt != d.attempt {
		return nil
	}
	for i := range d.sources {
		s := &d.sources[i]
		if s.index == ref.index && s.native == ref.native && s.projection.field == ref.field {
			return s
		}
	}
	return nil
}

// openDraft consumes the cached row even when its request has been replaced.
func (a *App) openDraft(ref draftRef) bool {
	if ref.attempt == nil {
		return false
	}
	if a.liveDrafts(len(a.Session.Messages)).source(ref) == nil {
		a.notice = "preview changed; select the request again"
	} else {
		a.inspectDraft(ref)
	}
	return true
}

func (a *App) draftRows(d *draftStream, s draftSource, index, width int) []rendered {
	p := a.Config.Palette()
	status := d.status
	if status == "" {
		status = "generating"
	}
	if s.limited {
		status += " · preview limit"
	}
	suffix := " · " + status
	if p.Tips && width > ansi.StringWidth(suffix)+24 {
		suffix += " · enter views"
	}
	header := ansi.Truncate("  ⎿ "+strings.ReplaceAll(clean(s.title()), "\n", " "), max(0, width-ansi.StringWidth(suffix)), "…") + suffix
	ref := draftRef{attempt: d.attempt, index: s.index, native: s.native, field: s.projection.field}
	rows := []rendered{{Draft: ref, Block: -1, Message: index, Section: "draft-header", Text: ink(p.Second, ansi.Truncate(header, width, "…"))}}
	if a.Config.Appearance.PreviewLines == 0 || s.projection.body == "" {
		return rows
	}
	lines := strings.Split(s.tail.text, "\n")
	for n := max(0, len(lines)-a.Config.Appearance.PreviewLines); n < len(lines); n++ {
		part := 0
		if n == 0 {
			part = s.tail.start
		}
		gutter := fmt.Sprintf("    %d │ ", s.tail.line+n+1)
		text := gutter + expandTabs(lines[n], 0)
		column, limit := ansi.StringWidth(gutter), width
		if ansi.StringWidth(text) > width {
			limit--
		}

		end, cells := 0, 0
		clusters := uniseg.NewGraphemes(lines[n])
		for clusters.Next() {
			_, size := displayCluster(clusters.Str(), cells)
			if column+cells+size > limit {
				break
			}
			_, end = clusters.Positions()
			cells += size
		}

		var copies []markdown.CopySpan
		if end > 0 || lines[n] == "" && column <= limit {
			copies = []markdown.CopySpan{{Text: lines[n][:end], Offset: len(gutter), Column: column, Width: cells}}
		}
		rows = append(rows, rendered{Copy: copies, Draft: ref, Block: -1, Message: index, Section: "draft-body", Source: s.tail.line + n, Part: part, Text: ink(p.Muted, ansi.Truncate(text, width, "…"))})
	}
	return rows
}
