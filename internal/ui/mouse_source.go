package ui

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"strings"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/session"
)

func mouseHashText(h hash.Hash, values ...string) {
	for _, text := range values {
		fmt.Fprintf(h, "%d:", len(text))
		_, _ = io.WriteString(h, text)
	}
}

// mouseHashMessage checks mutable source values without retaining their backing data.
func mouseHashMessage(h hash.Hash, message session.Message) {
	mouseHashText(h, message.Role, message.Content, message.Shown, message.Thinking)
	fmt.Fprintf(h, "/%d/%t/%t/%t/", message.Thought, message.Edited, message.Interrupted, message.Automated)
	fmt.Fprintf(h, "call:%t/", message.Call != nil)
	if call := message.Call; call != nil {
		mouseHashText(h, call.ID, call.Name)
		fmt.Fprintf(h, "%d:", len(call.Arguments))
		_, _ = h.Write(call.Arguments)
	}

	e := message.Evidence
	fmt.Fprintf(h, "evidence:%t/", e != nil)
	if e == nil {
		return
	}
	mouseHashText(h, e.ID, e.Kind, e.Command, e.Title, e.Tool, e.Directory, e.Status, e.Stopped, e.Error, e.Output, e.Diff, e.Detail, e.File, e.Target)
	fmt.Fprintf(h, "facts:%d/", len(e.Facts))
	mouseHashText(h, e.Facts...)
	fmt.Fprintf(h, "/%d/%t/%d/%d/%d/%t/stats:%v/page:%t/", e.ExitCode, e.Hidden, e.Lines, e.GapFrom, e.GapTo, e.Search, e.Stats, e.Page != nil)
	if page := e.Page; page != nil {
		fmt.Fprintf(h, "%v/%d/%t/%d/", page.Stats, page.Next, page.Truncated, len(page.Lines))
		for _, line := range page.Lines {
			fmt.Fprintf(h, "%d/", line.Number)
			mouseHashText(h, line.Text)
		}
	}
}

func (a *App) mouseRowStamp(hit mouseRowHit) [32]byte {
	h := sha256.New()
	mouseHashText(h, a.Directory, a.Config.Terminal.Directory)
	index := hit.source.message
	if index >= 0 && index < len(a.Session.Messages) {
		message := a.Session.Messages[index]
		mouseHashMessage(h, message)
		fmt.Fprintf(h, "/%t/%t/%t/%t/", answered(a.Session.Messages, index), superseded(a.Session.Messages, index), a.thinkingOpen(index), a.activityOpen(index))
		if index > 0 && message.Evidence != nil && message.Evidence.Tool == "" && a.Session.Messages[index-1].Role == "assistant" {
			mouseHashText(h, contextual.Put(a.Session.Messages[index-1]))
		}
	} else if index == len(a.Session.Messages) {
		fmt.Fprintf(h, "partial:%d/", a.streamSerial)
		mouseHashMessage(h, a.partial)
	} else if strings.HasPrefix(hit.source.section, "summary") {
		mouseHashText(h, a.Session.Summary)
	} else if hit.source.section == "queued" {
		fmt.Fprintf(h, "queued:%d/", len(a.queued))
		mouseHashText(h, a.queued...)
	} else if hit.source.section == "waiting" && a.quiet() {
		mouseHashText(h, a.held.row)
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}
