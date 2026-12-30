package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Activity is how a notice draws in a transcript: one headline, with the detail and the facts folded under it.
// Directory is where a command ran, for a reader to show when it is not where commands run now. Told marks a
// detail that is what the model was told and not output, so a folded row does not count its lines.
type Activity struct {
	Headline  string
	Detail    []string
	Facts     []string
	Directory string
	Diff      bool
	Told      bool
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
	keys := []string{"description", "label", "message", "prompt", "path"}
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
// the text is cut before its words are joined, so a very long command is not split only to be thrown away.
func Brief(title, tool, command string) string {
	text := title
	if title == "" || tool != "" {
		text = Evidence{Tool: tool, Command: command}.brief()
	}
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

// Activity describes a notice by what happened rather than by the text sent to the model. a notice worded for
// the model leads with its line for the user and folds what the model was told under it.
// a tool call gets a shorter line than a command worth reading and is named by what it does. a row that does not
// name its job has the job among the facts. a time too short to read as anything but zero is left out, and a
// command that failed with an exit code says so by the code alone.
func (m Message) Activity() Activity {
	e := m.Evidence
	if e == nil {
		lines := strings.Split(strings.TrimSpace(m.Content), "\n")
		if m.Shown != "" {
			return Activity{Headline: m.Shown, Detail: lines, Told: true}
		}
		return Activity{Headline: lines[0], Detail: lines[1:]}
	}

	job := "job " + e.ID
	if evidenceID.MatchString(e.ID) {
		job = "job " + e.ID[:8]
	}
	command := strings.Join(strings.Fields(e.brief()), " ")
	limit := 72
	if e.Tool != "" {
		limit = 48
	}
	if cut := []rune(command); len(cut) > limit {
		command = string(cut[:limit-1]) + "…"
	}
	titled := e.Title != "" && e.Tool == ""
	if titled {
		if cut := []rune(command); len(cut) > 40 {
			command = string(cut[:39]) + "…"
		}
		command = strings.Join(strings.Fields(e.Title), " ") + " · " + command
	}
	if e.Kind == "reply" || e.Kind == "wrote" || e.Kind == "told" {
		headline := command
		if e.Title != "" {
			headline = strings.Join(strings.Fields(e.Title), " ")
		}
		activity := Activity{Headline: e.note(headline), Facts: e.Facts, Directory: e.Directory}
		if e.ID != "" {
			activity.Facts = append([]string{job}, e.Facts...)
		}
		if e.Diff != "" {
			activity.Detail, activity.Diff = strings.Split(e.Diff, "\n"), true
		} else if e.Detail != "" {
			activity.Detail = strings.Split(strings.TrimRight(e.Detail, "\n"), "\n")
		} else if e.Kind == "told" && len(e.Facts) == 0 {
			told := Message{Content: e.Output, Shown: e.Title}.Activity()
			activity.Headline, activity.Detail, activity.Told = told.Headline, told.Detail, told.Told
		} else if output := strings.TrimRight(e.Output, "\n"); output != "" && len(e.Facts) == 0 {
			activity.Detail = strings.Split(output, "\n")
			activity.Told = len(activity.Detail) == 1
		}
		return activity
	}
	var facts []string
	if e.File != "" && !e.Hidden {
		facts = append(facts, "output file: "+e.File)
	}

	switch e.Kind {
	case "started":
		if e.Tool != "" {
			return Activity{Headline: e.note(command + " · running"), Facts: append([]string{job}, facts...), Directory: e.Directory}
		}
		headline := "started " + job
		if e.Status == "running" {
			headline = job + " moved to the background"
		}
		return Activity{Headline: e.note(headline + " · " + command), Facts: facts, Directory: e.Directory}
	case "finished":
		ending := e.ending()
		if ending == "exit 0" {
			ending = "finished · exit 0"
		}
		return Activity{Headline: e.note(job + " " + ending + " · " + command), Facts: facts, Directory: e.Directory}
	case "waiting":
		return Activity{Headline: job + " is still running", Facts: facts, Directory: e.Directory}
	case "output":
		return e.read(job)
	}

	ending := e.ending()
	if e.ExitCode > 0 {
		ending = strings.TrimPrefix(ending, "failed · ")
	}
	headline := "ran " + command + " · " + ending
	if titled {
		headline = command + " · " + ending
	}
	if e.Tool != "" {
		headline = command + " · " + ending
		if e.Status == "completed" && e.ExitCode == 0 {
			headline = command + " · done"
		}
	}
	if e.Stats != nil {
		if took := (time.Duration(e.Stats.ElapsedMS) * time.Millisecond).Round(100 * time.Millisecond); took > 0 {
			headline += " · " + took.String()
		}
	}
	activity := Activity{Headline: e.note(headline), Facts: append([]string{job}, facts...), Directory: e.Directory}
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

// ending words how a command ended, with the exit code of a command that had one: a command that was stopped or
// never started has none, and a tool's says nothing its status does not.
func (e Evidence) ending() string {
	status := strings.ReplaceAll(e.Status, "_", " ")
	if who := map[string]string{"user": "you", "model": "the assistant", "extension": "an extension", "decline": "a declined request", "gate": "a refused request", "quit": "wraith quitting"}[e.Stopped]; who != "" {
		status += " by " + who
	}
	if e.Status == "completed" && e.ExitCode == 0 {
		return "exit 0"
	}
	if e.ExitCode > 0 && e.Tool == "" {
		return fmt.Sprintf("%s · exit %d", status, e.ExitCode)
	}
	return status
}

// restated reports whether an error only says again how the command ended, which its row already says.
func (e Evidence) restated() bool {
	return e.Error == fmt.Sprintf("exit status %d", e.ExitCode) || slices.Contains([]string{"context canceled", "context deadline exceeded", "signal: killed"}, e.Error)
}

// note appends what must stay visible on a folded row: an error, withheld output, a truncated capture.
func (e Evidence) note(headline string) string {
	if e.Changed != "" {
		headline += " · changed by " + strings.Replace(e.Changed, "the user", "you", 1)
	}
	if e.Error != "" && e.Kind != "output" && !e.restated() {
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
