package ui

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
)

// the newest outputBytes of an output are shown, which is all that is kept by default, read anew at most every
// outputPace.
const (
	outputBytes = runner.OutputLimit + 2*runner.TailLimit
	outputPace  = 250 * time.Millisecond
)

// jobOutput is what a buffer shows of its job under the package's own lines. state tells what the text was made from,
// seen how much the job had written then, and serial grows with every text. it is not read again before next.
type jobOutput struct {
	text, state string
	seen        int64
	serial      uint64
	next        time.Time
	reading     bool
}

// version tells the texts of an output apart, and none from the first.
func (o *jobOutput) version() uint64 {
	if o == nil {
		return 0
	}
	return o.serial
}

// jobOutputMsg is a text that was read. after its first same bytes, which it shares with the text before it, all but gone
// characters of that one stay, up to its first kept bytes, and the rest is new.
type jobOutputMsg struct {
	output           *jobOutput
	text, state      string
	seen             int64
	same, gone, kept int
	took             time.Duration
}

// changed says how a text that was read differs from the one that is shown. all it has that is new to the reader stands
// after its first kept bytes.
func changed(shown, text string, kept int) jobOutputMsg {
	m := jobOutputMsg{text: text, same: shared(text, shown)}
	m.gone, m.kept = utf8.RuneCountInString(shown[m.same:]), max(m.same, kept)
	return m
}

// readOutputs keeps the buffers on screen that show the output of a job the same as that output.
func (a *App) readOutputs() tea.Cmd {
	if a.jobs == nil {
		return nil
	}
	maps.DeleteFunc(a.outputs, func(id string, _ *jobOutput) bool { return a.surfaceBuffers[id].Job == "" })
	live, cmds := a.jobs.Snapshot(), []tea.Cmd(nil)
	for _, view := range a.windows {
		if view.surface == nil {
			continue
		}
		buffer := a.surfaceBuffers[view.surface.window.BufferID]
		if buffer.Job == "" {
			continue
		}
		output := a.outputs[buffer.ID]
		if output == nil {
			if a.outputs == nil {
				a.outputs = map[string]*jobOutput{}
			}
			output = &jobOutput{}
			a.outputs[buffer.ID] = output
		}
		if output.reading || time.Now().Before(output.next) || a.selectsIn(output) {
			continue
		}

		var record runner.Record
		state := "saved"
		if i := slices.IndexFunc(live, func(job runner.Job) bool { return job.Record.ID == buffer.Job }); i >= 0 {
			record = live[i].Record
			state = fmt.Sprint(record.Observed, record.Status)
		}
		if state == output.state {
			continue
		}
		output.reading, output.next = true, time.Now().Add(outputPace)
		history, seen, shown := a.history(), output.seen, output.text
		cmds = append(cmds, func() tea.Msg {
			start := time.Now()
			if record.ID == "" {
				var err error
				if record, err = history.Load(buffer.Job); err != nil {
					m := changed(shown, "the output could not be read: "+unnamed(err).Error(), 0)
					m.output = output
					return m
				}
			}
			text, kept := newestOutput(record, seen, shown)
			m := changed(shown, text, kept)
			m.output, m.state, m.seen, m.took = output, state, record.Observed, time.Since(start)
			return m
		})
	}
	return tea.Batch(cmds...)
}

// receiveOutput takes a text that was read and shows it. one that arrives while the user selects in the text before it is
// read again later.
func (a *App) receiveOutput(m jobOutputMsg) {
	output := m.output
	output.reading = false
	if rest := time.Now().Add(4 * m.took); rest.After(output.next) {
		output.next = rest
	}
	if a.selectsIn(output) {
		return
	}
	output.state, output.seen = m.state, m.seen
	if output.text == m.text {
		return
	}
	output.serial++
	before := output.text
	output.text = m.text
	for _, view := range a.windows {
		if view.surface == nil || a.outputs[view.surface.window.BufferID] != output {
			continue
		}
		reader := view.surface.reader
		if before == "" || m.text == "" {
			reader.Buffer.SyncText(a.surfaceText(a.surfaceBuffers[view.surface.window.BufferID]), true)
			reader.followed()
			continue
		}
		reader.splice(len(reader.Buffer.Text)-m.gone, []rune(m.text[m.same:m.kept]))
		reader.splice(len(reader.Buffer.Text), []rune(m.text[m.kept:]))
	}
}

// shared is how many bytes two texts have in common at their start, up to a whole character.
func shared(left, right string) int {
	n := 0
	for n < min(len(left), len(right)) && left[n] == right[n] {
		n++
	}
	for n > 0 && n < len(left) && !utf8.RuneStart(left[n]) {
		n--
	}
	return n
}

// selectsIn reports whether the user selects text in a window that shows an output.
func (a *App) selectsIn(output *jobOutput) bool {
	for _, view := range a.windows {
		if view.surface != nil && a.outputs[view.surface.window.BufferID] == output && strings.HasPrefix(view.surface.reader.Buffer.Mode, "visual") {
			return true
		}
	}
	return false
}

// splice puts rest in place of the end of a view's text and keeps the line under the cursor where it is on the screen.
func (r *reader) splice(keep int, rest []rune) {
	row := func() int { return rowsIn(r.Buffer.Text[keep:max(keep, r.Buffer.Pos)]) }
	before := row()
	r.Buffer.Splice(keep, rest)
	r.Offset = max(0, r.Offset+row()-before)
	r.followed()
}

// surfaceText is what a buffer shows: its lines, and under them the output of its job.
func (a *App) surfaceText(buffer plugin.SurfaceBuffer) string {
	text := ""
	if output := a.outputs[buffer.ID]; output != nil {
		text = output.text
	}
	return under(buffer, text)
}

// wholeText is the text of a buffer with everything that is kept of its job's output.
func (a *App) wholeText(buffer plugin.SurfaceBuffer) (string, error) {
	if buffer.Job == "" {
		return under(buffer, ""), nil
	}
	record, err := a.jobRecord(buffer.Job)
	return under(buffer, outputText(record)), err
}

// under puts an output below the lines of a buffer.
func under(buffer plugin.SurfaceBuffer, output string) string {
	text := strings.Join(buffer.Lines, "\n")
	if text != "" && output != "" {
		text += "\n"
	}
	return text + output
}

// followed puts the cursor of a view that follows its text at the end.
func (r *reader) followed() {
	if r.Follow {
		r.Buffer.Pos = max(0, len(r.Buffer.Text)-1)
	}
}

// outputText is everything kept of a job's output: its start and, where that was too much, its end. a character a running
// job has not written whole is left out.
func outputText(r runner.Record) string {
	text := r.Output
	if missed := r.TailOffset - int64(len(r.Output)); r.Truncated && missed > 0 {
		text += fmt.Sprintf("\n[%d bytes are not kept here; the end of the output follows]\n%s", missed, r.Tail)
	} else if r.Truncated {
		text += r.Tail[min(int64(len(r.Tail)), -missed):]
	}
	if r.Finished.IsZero() {
		text = whole(text)
	}
	return clean(text)
}

// whole is a text without a character that is cut off at its end.
func whole(text string) string {
	for i := len(text) - 1; i >= max(0, len(text)-utf8.UTFMax); i-- {
		if utf8.RuneStart(text[i]) {
			if !utf8.FullRuneInString(text[i:]) {
				return text[:i]
			}
			break
		}
	}
	return text
}

// newestOutput is the part of an output a buffer shows, from the start of a line on unless that would leave out more than
// half of it, and how much of it stands before what the job wrote after its first seen bytes, which were shown.
func newestOutput(r runner.Record, seen int64, shown string) (text string, kept int) {
	if text = outputText(r); strings.HasPrefix(text, shown) {
		kept = len(shown)
	} else {
		before := r
		before.Output = r.Output[:min(int64(len(r.Output)), seen)]
		before.Tail = r.Tail[:max(0, min(int64(len(r.Tail)), seen-r.TailOffset))]
		kept = shared(text, outputText(before))
	}
	if len(text) <= outputBytes {
		return text, kept
	}

	start := len(text) - outputBytes
	if line := strings.IndexByte(text[start:], '\n'); line >= 0 && line < outputBytes/2 {
		start += line + 1
	}
	for !utf8.RuneStart(text[start]) {
		start++
	}
	note := "[the output before this line is not shown here]\n"
	return note + text[start:], max(0, len(note)+kept-start)
}

// unnamed is an error without the path of the file it is about.
func unnamed(err error) error {
	if path := (*os.PathError)(nil); errors.As(err, &path) {
		return path.Err
	}
	return err
}
