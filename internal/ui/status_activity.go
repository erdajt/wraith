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
	active, asks                            bool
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

// approval ends what a conversation says while a check asks the user about a call, and yours while anything else does.
const (
	approval = " · waiting for approval"
	yours    = " · waiting for you"
)

// thinks reports whether the model reasons right now and has said so.
func (c *conversation) thinks() bool { return c.phase == "thinking" && !c.thinkingSince.IsZero() }

// activity projects current ownership without formatting text during layout.
func (c *conversation) activity(jobs commandActivity) activitySource {
	active := c.workingStatus(jobs.here > 0)
	if c.agentStopped || c.ended || c.ending != "" || c.decision != nil ||
		c.popup.asks("room") {
		return activitySource{}
	}

	if active {
		switch {
		case c.busy:
			if d := c.drafts; c.phase == "responding" && !c.streamStopped && d != nil && d.owner == c && d.serial == c.streamSerial && d.status == "" {
				for i := len(d.sources) - 1; i >= 0; i-- {
					source := d.sources[i]
					if !source.limited && (source.name != "" || source.projection.subject != "") {
						return activitySource{active: true, prefix: "preparing ", name: source.name, subject: source.projection.subject, fallback: "request"}
					}
				}
			}
			return activitySource{active: true, subject: c.phase, fallback: "working"}
		case c.made() != nil:
			if result := c.made().result; result != nil {
				return activitySource{active: true, prefix: "writing ", subject: result.change.Path, fallback: "file"}
			}
			if jobs.call != "" {
				return activitySource{active: true, prefix: "running ", subject: jobs.call, fallback: "command"}
			}
			return activitySource{active: true, prefix: "running ", name: c.taken().Name, subject: c.taken().about(), fallback: "tool"}
		case jobs.here > 0:
			prefix := "waiting for "
			if jobs.here > 1 {
				prefix = fmt.Sprintf("waiting for %d jobs · ", jobs.here)
			}
			return activitySource{active: true, prefix: prefix, subject: jobs.title, fallback: "job"}
		}
	}

	call := c.taken()
	if call != nil && (c.popup.asks("package") || c.held != nil && c.held.owner == "package") {
		suffix := yours
		if call.gating.asking != nil {
			suffix = approval
		}
		return activitySource{asks: true, name: call.Name, subject: call.about(), suffix: suffix, fallback: "request"}
	}
	if call != nil && call.gating.asking != nil && c.held == nil {
		return activitySource{prefix: "waiting for the ", subject: call.gating.began[call.gating.passed].name, suffix: " check", fallback: "check"}
	}
	if c.held != nil {
		return activitySource{asks: true, subject: c.held.label, suffix: yours, fallback: "request"}
	}
	return activitySource{}
}

func (a *App) activity(c *conversation) activitySource {
	var jobs commandActivity
	if (len(a.awaited) > 0 || c.made() != nil && len(c.made().jobs) > 0) && c.workingStatus(true) {
		jobs = a.commandActivity(c)
	}
	return c.activity(jobs)
}
