package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Activity is how a notice draws in a transcript: one headline, with the detail and the facts folded under it.
type Activity struct {
	Headline string
	Detail   []string
	Facts    []string
}

// brief names what a job did: a shell command as it is, and a model tool's call, which is recorded
// as the tool's name and its json arguments, as the name and what the call is about.
func (e Evidence) brief() string {
	encoded, found := strings.CutPrefix(e.Command, e.Tool+" ")
	var arguments map[string]any
	if e.Tool == "" || !found || json.Unmarshal([]byte(encoded), &arguments) != nil {
		return e.Command
	}
	name := e.Tool
	keys := []string{"description", "label", "message", "prompt"}
	rest := make([]string, 0, len(arguments))
	for key := range arguments {
		rest = append(rest, key)
	}
	slices.Sort(rest)
	for _, key := range append(keys, rest...) {
		if text, ok := arguments[key].(string); ok && strings.TrimSpace(text) != "" {
			return name + " · " + text
		}
	}
	return name
}

// Brief names a job on one short line: its title when it has one, a model tool's call as the tool and what the
// call is about, and otherwise the start of the command.
func Brief(title, tool, command string) string {
	text := title
	if title == "" || tool != "" {
		text = Evidence{Tool: tool, Command: command}.brief()
	}
	// the cut comes first so that a very long command is not split into words only to be thrown away.
	if cut := []rune(text); len(cut) > 4*maxBrief {
		text = string(cut[:4*maxBrief])
	}
	text = strings.Join(strings.Fields(text), " ")
	if cut := []rune(text); len(cut) > maxBrief {
		text = string(cut[:maxBrief-1]) + "…"
	}
	return text
}

// maxBrief bounds a job's name to what one row of a narrow screen holds.
const maxBrief = 96

// Activity describes a notice by what happened rather than by the text sent to the model.
func (m Message) Activity() Activity {
	e := m.Evidence
	if e == nil {
		lines := strings.Split(strings.TrimSpace(m.Content), "\n")
		return Activity{Headline: lines[0], Detail: lines[1:]}
	}

	job := "job " + e.ID
	if evidenceID.MatchString(e.ID) {
		job = "job " + e.ID[:8]
	}
	command := strings.Join(strings.Fields(e.brief()), " ")
	// a tool call is named by a label or the start of a message, which is shorter than a command worth reading.
	limit := 72
	if e.Tool != "" {
		limit = 48
	}
	if cut := []rune(command); len(cut) > limit {
		command = string(cut[:limit-1]) + "…"
	}
	// a titled command is named by its title, with as much of the command as fits beside it.
	titled := e.Title != "" && e.Tool == ""
	if titled {
		if cut := []rune(command); len(cut) > 40 {
			command = string(cut[:39]) + "…"
		}
		command = strings.Join(strings.Fields(e.Title), " ") + " · " + command
	}
	if e.Kind == "reply" {
		// a tool answered in place names its own row when it can; otherwise the call does.
		headline := command
		if e.Title != "" {
			headline = strings.Join(strings.Fields(e.Title), " ")
		}
		activity := Activity{Headline: e.note(headline)}
		if output := strings.TrimRight(e.Output, "\n"); output != "" {
			activity.Detail = strings.Split(output, "\n")
		}
		return activity
	}
	facts := []string{"id: " + e.ID}
	if e.Directory != "" {
		facts = append(facts, "directory: "+e.Directory)
	}
	if e.File != "" && !e.Hidden {
		facts = append(facts, "output file: "+e.File)
	}

	switch e.Kind {
	case "started":
		if e.Tool != "" {
			// a tool call is named by what it does; its job id is among the facts.
			return Activity{Headline: e.note(command + " · running"), Facts: facts}
		}
		headline := "started " + job
		if e.Status == "running" {
			headline = job + " moved to the background"
		}
		return Activity{Headline: e.note(headline + " · " + command), Facts: facts}
	case "finished":
		ending := e.ending()
		if ending == "exit 0" {
			ending = "finished · exit 0"
		}
		return Activity{Headline: e.note(job + " " + ending + " · " + command), Facts: facts}
	case "waiting":
		return Activity{Headline: job + " is still running", Facts: facts}
	case "output":
		return e.read(job)
	}

	headline := "ran " + command + " · " + e.ending()
	if titled {
		headline = command + " · " + e.ending()
	}
	if e.Tool != "" {
		headline = command + " · " + e.ending()
		if e.Status == "completed" && e.ExitCode == 0 {
			headline = command + " · done"
		}
	}
	// a time too short to read as anything but zero says nothing.
	if e.Stats != nil {
		if took := (time.Duration(e.Stats.ElapsedMS) * time.Millisecond).Round(100 * time.Millisecond); took > 0 {
			headline += " · " + took.String()
		}
	}
	activity := Activity{Headline: e.note(headline), Facts: facts}
	if output := strings.TrimRight(e.Output, "\n"); output != "" && !e.Hidden {
		activity.Detail = strings.Split(output, "\n")
	}
	return activity
}

// read describes one page of a job's output as an older build stored it.
func (e Evidence) read(job string) Activity {
	if e.Page == nil || len(e.Page.Lines) == 0 {
		headline := "read " + job + " · no lines"
		if e.Error != "" {
			headline = "read " + job + " · " + e.Error
		}
		return Activity{Headline: e.note(headline)}
	}

	lines := e.Page.Lines
	headline := fmt.Sprintf("read %s · lines %d-%d", job, lines[0].Number, lines[len(lines)-1].Number)
	if matched := e.Page.Stats.MatchedLines; matched > 0 {
		headline = fmt.Sprintf("searched %s · %d matching lines", job, matched)
	} else if retained := e.Page.Stats.RetainedLines; retained > 0 {
		headline += fmt.Sprintf(" of %d", retained)
	}
	if e.Status == "running" {
		headline += " · running"
	}
	detail := make([]string, len(lines))
	for i, line := range lines {
		detail[i] = fmt.Sprintf("%6d  %s", line.Number, line.Text)
	}
	return Activity{Headline: e.note(headline), Detail: detail}
}

// ending words how a command ended, with its exit code when that says more than the status.
func (e Evidence) ending() string {
	status := strings.ReplaceAll(e.Status, "_", " ")
	if who := map[string]string{"user": "you", "model": "the assistant", "extension": "an extension", "decline": "a declined request", "quit": "wraith quitting"}[e.Stopped]; who != "" {
		status += " by " + who
	}
	if e.Status == "completed" && e.ExitCode == 0 {
		return "exit 0"
	}
	return fmt.Sprintf("%s · exit %d", status, e.ExitCode)
}

// note appends what must stay visible on a folded row: an error, withheld output, a truncated capture.
func (e Evidence) note(headline string) string {
	if e.Error != "" && e.Kind != "output" {
		headline += " · " + strings.Join(strings.Fields(e.Error), " ")
	}
	if e.Hidden {
		headline += " · output withheld"
	}
	if e.Page != nil && e.Page.Truncated {
		headline += " · capture truncated"
	}
	return headline
}
