package contextual

import (
	"fmt"
	"math"
	"strings"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// Messages assembles system instructions, retained context and conversation messages.
func Messages(s session.Session, instructions string) []session.Message {
	system := System
	if strings.TrimSpace(instructions) != "" {
		system += "\n\nPersistent user instructions:\n" + instructions
	}
	if len(s.Pins) > 0 {
		system += "\n\nExact user-pinned context:\n- " + strings.Join(s.Pins, "\n- ")
	}
	if s.Summary != "" {
		system += "\n\nCompacted working state:\n" + s.Summary
	}
	if len(s.Facts) > 0 {
		system += "\n\nHistorical facts (retain attribution and corrections):\n- " + strings.Join(s.Facts, "\n- ")
	}

	out := []session.Message{{Role: "system", Content: system}}
	for _, m := range s.Messages {
		role := m.Speaker()
		if role != "user" && role != "assistant" {
			continue
		}
		content := m.Content
		if m.Notice() {
			content = session.Frame(content)
		}
		out = append(out, session.Message{Role: role, Content: content, Evidence: m.Evidence, Automated: m.Notice(), Call: m.Call})
	}

	return out
}

// Estimate approximates token usage from content bytes and per-message overhead.
func Estimate(messages []session.Message) int {
	n := 16
	for _, m := range messages {
		n += 12 + (len(m.Content)+2)/3
		if m.Call != nil {
			n += (len(m.Call.Name)+len(m.Call.Arguments)+2)/3 + 8
		}
	}
	return n
}

// Used adjusts the input estimate using observed prompt usage when it was higher.
func Used(s session.Session, instructions string) int {
	n := Estimate(Messages(s, instructions))
	if s.Usage.InputEstimate > 0 && s.Usage.Prompt > s.Usage.InputEstimate {
		n = int(math.Ceil(float64(n) * float64(s.Usage.Prompt) / float64(s.Usage.InputEstimate)))
	}
	return n
}

// NeedsCompact reports whether estimated chat usage reaches the configured threshold.
func NeedsCompact(s session.Session, c config.Config, instructions string) bool {
	return ChatUsed(s, c, instructions) >= int(float64(c.Context)*c.Compact.Threshold)
}

// Fits checks that input, reserved output and overhead fit the context window.
func Fits(s session.Session, c config.Config, instructions string) error {
	n := ChatUsed(s, c, instructions)
	reserve := ollama.Options{Context: c.Context, Predict: c.ReplyLimit}.Reserve()
	if c.Context < 128 || n > c.Context-128 || reserve > c.Context-128-n {
		return fmt.Errorf("context budget: about %d input + %d output tokens exceeds %d; compact, trim the prompt, or increase context", n, reserve, c.Context)
	}
	return nil
}

// Decision chooses whether to ask, compact or wait based on mode and prior declines.
func Decision(mode string, declines int, over bool) string {
	if !over || mode == "manual" {
		return "none"
	}
	if mode == "auto" || declines >= 3 {
		return "compact"
	}
	return "ask"
}
