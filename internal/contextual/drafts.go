package contextual

import (
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

type RequestDraft struct {
	Start, End, Line int
	Command          bool
	Raw              string
	Name, Arguments  string
}

// RequestDrafts projects received action bytes for display without granting execution authority.
func RequestDrafts(content string) (drafts []RequestDraft, prose string, omitted int) {
	runs, tools := commandSections(content, "wraith-run"), commandSections(content, "wraith-tool")
	var out strings.Builder
	end, line := 0, 0
	for len(runs)+len(tools) > 0 {
		command := len(tools) == 0 || len(runs) > 0 && runs[0].start < tools[0].start
		var section commandSection
		if command {
			section, runs = runs[0], runs[1:]
		} else {
			section, tools = tools[0], tools[1:]
		}
		if section.suggestion || section.start < end {
			continue
		}
		gap := content[end:section.start]
		out.WriteString(gap)
		line += strings.Count(gap, "\n")
		end = section.end
		if len(drafts) == ollama.MaxCalls {
			omitted++
			if gap != "" {
				last := strings.LastIndexByte(gap[:len(gap)-1], '\n') + 1
				if strings.TrimSpace(gap[last:]) != "" {
					out.WriteByte('\n')
					line++
				}
			}
			continue
		}
		draft := RequestDraft{Start: section.start, End: section.end, Line: line, Command: command, Raw: section.raw}
		out.WriteByte('\n')
		line++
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
	if len(drafts) == 0 {
		return drafts, content, omitted
	}
	out.WriteString(content[end:])
	return drafts, out.String(), omitted
}
