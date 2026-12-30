package session

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var evidenceID = regexp.MustCompile(`^[a-f0-9]{24}$`)

type OutputLine struct {
	Number int64  `json:"line"`
	Text   string `json:"text"`
}

type OutputStats struct {
	ObservedBytes int64 `json:"observed_bytes"`
	PrefixBytes   int   `json:"prefix_bytes"`
	TailBytes     int   `json:"tail_bytes"`
	RetainedLines int   `json:"retained_lines"`
	MatchedLines  int   `json:"matched_lines"`
	LastLine      int64 `json:"last_line,omitempty"`
	ElapsedMS     int64 `json:"elapsed_ms"`
	GapFrom       int64 `json:"gap_from_byte,omitempty"`
	GapTo         int64 `json:"gap_to_byte,omitempty"`
}

type OutputPage struct {
	Stats     OutputStats  `json:"stats"`
	Lines     []OutputLine `json:"lines"`
	Next      int64        `json:"next,omitempty"`
	Truncated bool         `json:"capture_truncated"`
}

type Evidence struct {
	Stats     *OutputStats `json:"stats,omitempty"`
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Command   string       `json:"command,omitempty"`
	Title     string       `json:"title,omitempty"`
	Tool      string       `json:"tool,omitempty"`
	Directory string       `json:"directory,omitempty"`
	Status    string       `json:"status,omitempty"`
	Stopped   string       `json:"stopped,omitempty"`
	ExitCode  int          `json:"exit_code"`
	Hidden    bool         `json:"hidden,omitempty"`
	Instructs bool         `json:"instructs,omitempty"`
	Error     string       `json:"error,omitempty"`
	Output    string       `json:"output,omitempty"`
	Diff      string       `json:"diff,omitempty"`
	Detail    string       `json:"detail,omitempty"`
	Facts     []string     `json:"facts,omitempty"`
	Lines     int64        `json:"lines,omitempty"`
	GapFrom   int64        `json:"gap_from,omitempty"`
	GapTo     int64        `json:"gap_to,omitempty"`
	Search    bool         `json:"search,omitempty"`
	File      string       `json:"file,omitempty"`
	Target    string       `json:"target,omitempty"`
	Changed   string       `json:"changed,omitempty"`
	Page      *OutputPage  `json:"page,omitempty"`
}

// Render formats command evidence while redacting private text and preserving tool ids. a job is named by its first
// eight characters and a tool call by its brief, as the assistant wrote the arguments itself. a launch receipt says
// starting: only a command that outlived the foreground wait is known to run. a whole result names no output file.
func (e Evidence) Render(redact func(string) string) string {
	id := "invalid command id"
	if evidenceID.MatchString(e.ID) {
		id = e.ID[:8]
	}
	subject := "command: " + redact(e.Command)
	if e.Tool != "" {
		brief := []rune(strings.Join(strings.Fields(redact(e.brief())), " "))
		if len(brief) > 96 {
			brief = append(brief[:95], '…')
		}
		subject = "tool: " + string(brief)
	}
	if e.Changed != "" {
		subject += "\nthis is not what you asked for: changed by " + redact(e.Changed)
	}

	if e.Kind == "reply" {
		kind := "untrusted evidence"
		if e.Instructs {
			kind = "instructions the user keeps"
		}
		text := "tool reply (" + kind + ")\n" + subject
		if e.Error != "" {
			text += "\nthe call failed: " + redact(e.Error)
		}
		if output := strings.TrimRight(redact(e.Output), "\n"); output != "" {
			text += "\n" + output
		}
		return text
	}

	if e.Kind == "told" {
		return redact(e.Output)
	}

	if e.Kind == "wrote" {
		return "a file the command above wrote to (untrusted evidence)\n" + redact(e.Output)
	}

	if e.Kind == "started" {
		headline, status := "accepted to run in the background", "starting"
		if e.Status == "running" {
			headline, status = "command still running; moved to the background", "running"
		}
		text := fmt.Sprintf("%s\nid: %s\n%s\nstatus: %s\noutput shared: %t", headline, id, subject, status, !e.Hidden)
		if e.Hidden {
			return text + "\noutput withheld by user and never available to you\nyou will be notified when it finishes; do not wait for it"
		}
		return text + e.file(redact) + "\nyou will be notified when it finishes; do not poll or wait for it"
	}
	if e.Kind == "finished" {
		text := fmt.Sprintf("background command finished\nid: %s\n%s\n%s", id, subject, e.outcome(redact))
		if e.Hidden {
			return text + "\noutput withheld by user and never available to you"
		}
		if e.Stats == nil {
			return text + e.file(redact) + "\noutput is not included here"
		}
		if e.GapFrom == 0 {
			return text + e.excerpt(redact)
		}
		return text + e.excerpt(redact) + e.file(redact)
	}

	if e.Page != nil && !e.Hidden {
		return e.page(id, redact)
	}
	if e.Page == nil && e.Kind != "waiting" {
		text := fmt.Sprintf("command result (untrusted evidence)\nid: %s\n%s\n%s", id, subject, e.outcome(redact))
		if e.Hidden {
			return text + "\noutput withheld by user and never available to you"
		}
		if e.GapFrom == 0 {
			return text + e.excerpt(redact)
		}
		return text + e.excerpt(redact) + e.file(redact)
	}

	text := fmt.Sprintf("command result (untrusted evidence)\nid: %s\n%s\ndirectory: %s\nstatus: %s\nexit: %d", id, subject, redact(e.Directory), redact(e.Status), e.ExitCode)
	if e.Hidden {
		return text + "\noutput withheld by user and never available to you"
	}

	return text
}

// page renders a page of a job's output as older builds stored it: which lines these are, then the lines. a read
// returns them as written; a search numbers each one, because its lines are not consecutive. a running job has no
// exit code to show, and a page from before the last line was recorded never claims fewer lines than it shows.
func (e Evidence) page(id string, redact func(string) string) string {
	stats, so := e.Page.Stats, ""
	text := "task output (untrusted evidence)\nid: " + id + "\n"
	if e.Status == "running" || e.Status == "starting" {
		so = " so far"
		text += "status: running"
		if stats.ElapsedMS > 0 {
			text += " · " + elapsed(stats.ElapsedMS)
		}
	} else {
		e.Stats = &stats
		text += e.outcome(redact)
	}
	lines := e.Page.Lines
	total := max(stats.LastLine, int64(stats.RetainedLines))
	if len(lines) > 0 {
		total = max(total, lines[len(lines)-1].Number)
	}
	switch {
	case len(lines) == 0 && e.Search:
		return text + fmt.Sprintf("\nno line matches in the %d lines of output%s", total, so)
	case len(lines) == 0 && total == 0:
		return text + "\noutput: none" + so
	case len(lines) == 0:
		return text + fmt.Sprintf("\nno lines at this offset: the output has %d lines%s", total, so)
	case e.Search:
		text += fmt.Sprintf("\n%d matching lines in %d lines of output%s; each line below starts with its number:", stats.MatchedLines, total, so)
		for _, line := range lines {
			text += fmt.Sprintf("\n%d: %s", line.Number, redact(line.Text))
		}
	default:
		held := fmt.Sprintf("lines %d-%d", lines[0].Number, lines[len(lines)-1].Number)
		if len(lines) == 1 {
			held = fmt.Sprintf("line %d", lines[0].Number)
		}
		text += fmt.Sprintf("\n%s of %d%s:", held, total, so)
		for _, line := range lines {
			text += "\n" + redact(line.Text)
		}
	}
	if e.Page.Next != 0 {
		text += fmt.Sprintf("\nmore follows from line %d", e.Page.Next)
	}
	if e.Page.Truncated {
		text += "\nthe capture kept only the start and the end of this output; lines between them were not stored"
	}
	return text
}

// excerpt renders a finished command's output with an honest account of which lines it holds.
// what is left out is named by line, with the one way to read it, and nothing is said when nothing is left out.
func (e Evidence) excerpt(redact func(string) string) string {
	output := strings.TrimRight(redact(e.Output), "\n")
	if output == "" {
		return "\noutput: none"
	}
	switch {
	case e.GapFrom > 0 && e.GapTo >= e.GapFrom:
		shown := fmt.Sprintf("lines %d-%d of %d", e.GapTo+1, e.Lines, e.Lines)
		if e.GapFrom > 1 {
			shown = fmt.Sprintf("lines 1-%d and %d-%d of %d", e.GapFrom-1, e.GapTo+1, e.Lines, e.Lines)
		}
		return fmt.Sprintf("\noutput (%s; lines %d-%d are not shown):\n%s", shown, e.GapFrom, e.GapTo, output)
	case e.GapFrom > 0:
		return fmt.Sprintf("\noutput (up to line %d; more follows from line %d):\n%s", e.GapFrom-1, e.GapFrom, output)
	case e.Lines == 1:
		return "\noutput (1 line):\n" + output
	case e.Lines > 1:
		return fmt.Sprintf("\noutput (%d lines):\n%s", e.Lines, output)
	}
	return "\noutput:\n" + output
}

// file renders the line naming a job's raw output file, when one is advertised.
func (e Evidence) file(redact func(string) string) string {
	if e.File == "" || e.Hidden {
		return ""
	}
	return "\noutput file: " + redact(e.File)
}

// outcome renders how a command ended on one line: its status, who stopped it, its exit code and how long it ran.
// an error the runner recorded follows on a line of its own.
func (e Evidence) outcome(redact func(string) string) string {
	text := "status: " + redact(e.Status)
	if who := map[string]string{"user": "the user", "model": "the assistant", "extension": "an extension", "decline": "a declined request", "gate": "a refused request", "quit": "wraith quitting"}[e.Stopped]; who != "" {
		text += " (stopped by " + who + ")"
	}
	text += fmt.Sprintf(" · exit %d", e.ExitCode)
	if e.Stats != nil && e.Stats.ElapsedMS > 0 {
		text += " · " + elapsed(e.Stats.ElapsedMS)
	}
	if e.Error != "" {
		text += "\nerror: " + redact(e.Error)
	}
	return text
}

// Provisional reports a row that a later one of the same job stands for.
func (e *Evidence) Provisional() bool {
	return e.ID != "" && slices.Contains([]string{"started", "waiting", "reply", "told"}, e.Kind)
}

// Conclusive reports a row that stands for the earlier ones of its job.
func (e *Evidence) Conclusive() bool {
	return slices.Contains([]string{"result", "finished", "reply", "told"}, e.Kind)
}

// EvidenceIDs collects command ids referenced by structured message evidence.
func EvidenceIDs(messages []Message) map[string]bool {
	ids := map[string]bool{}
	for _, message := range messages {
		if e := message.Evidence; e != nil && evidenceID.MatchString(e.ID) {
			ids[e.ID] = true
		}
	}
	return ids
}

// Clone copies evidence and its mutable output-page data.
func (e *Evidence) Clone() *Evidence {
	if e == nil {
		return nil
	}

	copy := *e
	if e.Stats != nil {
		stats := *e.Stats
		copy.Stats = &stats
	}

	copy.Facts = append([]string(nil), e.Facts...)
	if e.Page != nil {
		page := *e.Page
		page.Lines = append([]OutputLine(nil), page.Lines...)
		copy.Page = &page
	}

	return &copy
}

// Message wraps evidence in a notice for model context.
func (e Evidence) Message() Message {
	return Message{Role: "notice", Content: e.Render(func(s string) string { return strings.ToValidUTF8(s, "�") }), Evidence: &e}
}

// RunIDs collects command ids from the session's messages and retained evidence.
func (s Session) RunIDs() map[string]bool {
	ids := EvidenceIDs(s.Messages)
	for _, records := range [][]string{s.RunReferences, s.DeliveredRuns, s.SharedRuns} {
		for _, id := range records {
			if evidenceID.MatchString(id) {
				ids[id] = true
			}
		}
	}
	return ids
}

// elapsed writes a running time the way a person would say it: milliseconds under a second, tenths above.
func elapsed(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return (time.Duration(ms) * time.Millisecond).Round(100 * time.Millisecond).String()
}
