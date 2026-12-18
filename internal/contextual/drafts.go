package contextual

import (
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

type RequestDraft struct {
	Start, End      int
	Command         bool
	Raw             string
	Name, Arguments string
}

// RequestDrafts projects received action bytes for display without granting execution authority.
func RequestDrafts(content string) []RequestDraft {
	runs, tools := commandSections(content, "wraith-run"), commandSections(content, "wraith-tool")
	var drafts []RequestDraft
	for len(runs)+len(tools) > 0 && len(drafts) < ollama.MaxCalls {
		command := len(tools) == 0 || len(runs) > 0 && runs[0].start < tools[0].start
		var section commandSection
		if command {
			section, runs = runs[0], runs[1:]
		} else {
			section, tools = tools[0], tools[1:]
		}
		if section.suggestion || len(drafts) > 0 && section.start < drafts[len(drafts)-1].End {
			continue
		}
		draft := RequestDraft{Start: section.start, End: section.end, Command: command, Raw: section.raw}
		if command {
			draft.Arguments = section.raw
		} else {
			outer, arguments, err := modeltool.ReadArgumentEnvelope(section.raw, "arguments", "/tool", "/name")
			tool, name := outer.Strings["/tool"], outer.Strings["/name"]
			if err == nil && tool.Complete && tool.Text == "extension" && name.Complete && modeltool.ValidName(name.Text) {
				draft.Name, draft.Arguments = name.Text, arguments
			}
		}
		drafts = append(drafts, draft)
	}
	return drafts
}
