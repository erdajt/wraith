package ui

import (
	"fmt"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/rivo/uniseg"
)

const activityLabelBytes = 256
const activitySourceBytes = modeltool.MaxArguments + 256

type activitySource struct {
	active                                  bool
	prefix, name, subject, suffix, fallback string
}

// text redacts complete display sources before reserving room for the operation and decision.
func (s activitySource) text(c *conversation) string {
	if s.fallback == "" {
		return ""
	}

	subject := s.fallback
	if len(s.name)+len(s.subject) <= activitySourceBytes {
		raw := s.subject
		if s.name != "" {
			raw = s.name
			if s.subject != "" {
				raw += " · " + s.subject
			}
		}
		if text := strings.Join(strings.Fields(clean(strings.ToValidUTF8(c.Variables.Redact(raw), "�"))), " "); text != "" {
			subject = text
		}
	}

	limit := activityLabelBytes - len(s.prefix) - len(s.suffix)
	if len(subject) > limit {
		end := 0
		clusters := uniseg.NewGraphemes(subject)
		for clusters.Next() {
			_, next := clusters.Positions()
			if next > limit-len("…") {
				break
			}
			end = next
		}
		subject = subject[:end] + "…"
	}
	return s.prefix + subject + s.suffix
}

// approval ends what a conversation says while it waits for the user.
const approval = " · waiting for approval"

// activity projects current ownership without formatting text during layout.
func (c *conversation) activity(jobs commandActivity) activitySource {
	active := c.workingStatus(jobs.here > 0)
	if c.agentStopped || c.ended || c.ending != "" || c.decision != nil ||
		c.popup.asks("room") {
		return activitySource{}
	}

	if active {
		switch {
		case c.policyCancel != nil:
			return activitySource{active: true, fallback: "checking command policy"}
		case c.busy:
			if c.executing {
				return activitySource{active: true, prefix: "running ", subject: c.activeRun.Title, fallback: "command"}
			}
			if d := c.drafts; c.phase == "responding" && !c.streamStopped && d != nil && d.owner == c && d.serial == c.streamSerial && d.status == "" {
				for i := len(d.sources) - 1; i >= 0; i-- {
					source := d.sources[i]
					if !source.limited && (source.name != "" || source.projection.subject != "") {
						return activitySource{active: true, prefix: "preparing ", name: source.name, subject: source.projection.subject, fallback: "request"}
					}
				}
			}
			return activitySource{active: true, subject: c.phase, fallback: "working"}
		case c.made() != nil && c.made().result == nil:
			return activitySource{active: true, prefix: "running ", subject: c.taken().Name, fallback: "tool"}
		case jobs.here > 0:
			prefix := "waiting for "
			if jobs.here > 1 {
				prefix = fmt.Sprintf("waiting for %d jobs · ", jobs.here)
			}
			return activitySource{active: true, prefix: prefix, subject: jobs.title, fallback: "job"}
		}
	}

	if c.made() != nil && c.made().result != nil {
		result := c.made().result
		if change := result.change; change != nil && !change.settled {
			prefix := "change "
			if change.prepared {
				prefix = "create "
				if change.before.State.Exists {
					prefix = "edit "
				}
			}
			return activitySource{prefix: prefix, subject: change.Path, suffix: approval, fallback: "file"}
		}
		if read := result.read; read != nil && read.settle != nil {
			return activitySource{prefix: "read ", subject: read.Path, suffix: approval, fallback: "file"}
		}
	}
	if c.proposal != nil {
		if extension := c.proposal.Extension; extension != nil {
			return activitySource{subject: extension.Definition.Name, suffix: approval, fallback: "tool"}
		}
		return activitySource{subject: c.proposal.Title, suffix: approval, fallback: "command"}
	}
	call := c.taken()
	if call != nil && (c.popup.asks("package") || c.held != nil && c.held.owner == "package") {
		waits := activitySource{name: call.Name, suffix: approval, fallback: "request"}
		if call.prepared != nil && call.prepared.details != nil {
			waits.subject = call.prepared.details.Path
		}
		return waits
	}
	if call != nil && call.gating.asking != nil && c.held == nil {
		return activitySource{prefix: "waiting for the ", subject: call.gating.began[call.gating.passed].name, suffix: " check", fallback: "check"}
	}
	if c.held != nil {
		return activitySource{subject: c.held.label, suffix: approval, fallback: "request"}
	}
	return activitySource{}
}

func (a *App) activity(c *conversation) activitySource {
	var jobs commandActivity
	if len(a.awaited) > 0 && !c.workingStatus(false) && c.workingStatus(true) {
		jobs = a.commandActivity(c)
	}
	return c.activity(jobs)
}
