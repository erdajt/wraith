package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/session"
)

const (
	changeLimit = 1 << 20
	diffKept    = 64 << 10
	diffCut     = "… the rest of the diff is not kept"
)

// fileChange is a change to a file a tool proposes: the whole text the file is to hold, and the state of the file the
// tool made it from, when it says so. settle is set while the user
// is asked about it. standing is set when nobody was, and says until it is written whether that still holds. editor
// is the edit of the user's the text comes from.
type fileChange struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Expect  string `json:"expect"`

	target         string
	before         session.FileImage
	unified        string
	added, removed int
	concern        string
	settle         func(toolReplyMsg, decision) tea.Cmd
	standing       func() bool
	editor         *editorCompletion

	prepared, edited, committing, settled, uncertain bool
}

// resolved follows the links of a path as far as it exists, so a file is judged by where it really is.
func resolved(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	rest := ""
	for at := path; ; {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(at)
		if parent == at {
			return path
		}
		rest, at = filepath.Join(filepath.Base(at), rest), parent
	}
}

// within reports whether a path is a directory or lies under it.
func within(directory, path string) bool {
	rel, err := filepath.Rel(directory, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// pathShown names a file as the conversation sees it: from its directory when it lies under it.
func (a *App) pathShown(path string) string {
	if directory := resolved(a.runDirectory()); within(directory, path) {
		if rel, err := filepath.Rel(directory, path); err == nil {
			return rel
		}
	}
	return path
}

// offered is the change the conversation's tool call waits to make.
func (a *App) offered() *fileChange {
	if a.made() == nil || a.made().result == nil {
		return nil
	}
	return a.made().result.change
}

// prepareChange reads the file a change is for and works out what the change would do to it.
// neither the file nor the new text may be larger than changeLimit.
func (a *App) prepareChange(c *fileChange) error {
	if strings.TrimSpace(c.Path) == "" || strings.ContainsRune(c.Path, 0) {
		return errors.New("the change names no file")
	}
	if len(c.Content) > changeLimit {
		return fmt.Errorf("the new text is larger than %d kib", changeLimit>>10)
	}
	target := c.Path
	if !filepath.IsAbs(target) {
		target = filepath.Join(a.runDirectory(), target)
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("resolve change path: %w", err)
	}
	target = resolved(filepath.Clean(target))
	c.before, err = session.ObserveFile(target)
	if err != nil {
		return fmt.Errorf("%s: %w", c.Path, err)
	}
	if c.Expect != "" && c.Expect != c.before.State.Token() {
		return fmt.Errorf("%s changed since it was read: read it again before you change it", c.Path)
	}
	if c.before.State.Exists && string(c.before.Data) == c.Content {
		return errors.New("the file already holds exactly this text: nothing was changed")
	}

	c.target = target
	c.unified, c.added, c.removed = diff.Unified(string(c.before.Data), c.Content, 3)
	c.prepared = true
	return nil
}

// shortDiff keeps the lines of a diff that are saved and shown to gates, and reports whether any were left out.
func shortDiff(unified string) (string, bool) {
	if len(unified) <= diffKept {
		return unified, false
	}
	return unified[:strings.LastIndexByte(unified[:diffKept], '\n')+1], true
}

// changeAsks says whether the user decides on a change to a file, and why when auto mode leaves it to them.
// manual mode asks for every change and dangerous mode for none. auto mode makes a change inside the working
// directory itself and asks for one outside it, to git's own files or to wraith's configuration. a working
// directory that is the root or the user's home bounds nothing: there it asks for everything under the root
// and for the hidden files of the home, where a shell's and ssh's own settings are.
func (a *App) changeAsks(target string) (bool, string) {
	switch a.mode() {
	case "dangerous":
		return false, ""
	case "auto":
		directory := resolved(a.runDirectory())
		home, _ := os.UserHomeDir()
		hidden := false
		if rel, err := filepath.Rel(resolved(home), target); home != "" && err == nil {
			hidden = strings.HasPrefix(rel, ".") && !strings.HasPrefix(rel, "..")
		}
		switch {
		case !within(directory, target):
			return true, "the file is outside the working directory"
		case directory == string(filepath.Separator):
			return true, "the working directory is the root of the file system"
		case home != "" && directory == resolved(home) && hidden:
			return true, "the file is one of the hidden files of your home directory"
		case slices.Contains(strings.Split(target, string(filepath.Separator)), ".git"):
			return true, "the file is one of git's own"
		case within(resolved(a.Paths.Config), target):
			return true, "the file is part of wraith's configuration"
		}
		return false, ""
	}
	return true, ""
}

// approveChange is the hook that puts a proposed change to whoever decides on it: nobody, or the user. it comes last
// and works out a change that was not prepared as the hooks before it left it, so what is decided on is what is
// written.
func (a *App) approveChange(_ context.Context, reply toolReplyMsg, settle func(toolReplyMsg, decision, error) tea.Cmd) tea.Cmd {
	c := reply.change
	if c == nil {
		return settle(reply, decision{Verdict: "allow"}, nil)
	}
	if !c.prepared {
		if err := a.prepareChange(c); err != nil {
			return settle(refused(reply, err.Error()), decision{Verdict: "allow"}, nil)
		}
	}
	asks, concern := a.changeAsks(c.target)
	if !asks {
		c.standing = func() bool {
			asks, _ := a.changeAsks(c.target)
			return !asks
		}
		return settle(reply, decision{Verdict: "allow"}, nil)
	}

	c.concern = concern
	c.settle = func(reply toolReplyMsg, d decision) tea.Cmd {
		d.Asked = true
		return settle(reply, d, nil)
	}
	a.made().returning.closed = func() {
		c.settle = nil
		a.closeQuestion("change")
	}
	row := fmt.Sprintf("%s · +%d −%d", reply.evidence.Message().Activity().Headline, c.added, c.removed)
	return a.propose(a.changeQuestion(c, a.Variables.Redact(row)))
}

// changeQuestion asks about an offered change. the user comes back to it from the diff or from their editor at
// once, as they left it by their own key.
func (a *App) changeQuestion(c *fileChange, row string) *question {
	q := &question{
		owner: "change", label: "file change", row: row, settled: []string{"apply"}, whole: true,
		answer:  func(_ *menu, choice string) tea.Cmd { return a.changeAction(choice) },
		decline: a.declineChange,
	}
	q.open = func() tea.Cmd {
		a.popup = &menu{Kind: "change", Title: a.asker("file change · " + a.pathShown(c.target)), Asks: q, Items: []item{
			{"apply", "apply", "write the file"},
			{"edit", "edit", "open it in your editor · a change you save is applied"},
			{"view full diff", "view", "read every changed line"},
			{"ask for a different change", "modify", "write nothing and say what you want instead"},
			{"reject", "cancel", "stop this agent turn"},
		}}
		a.cautious()
		return nil
	}
	return q
}

// refused is the reply of a call whose change was not made, with the reason.
func refused(reply toolReplyMsg, why string) toolReplyMsg {
	failed := *reply.evidence
	failed.Output, failed.Title, failed.Error = "", "", why
	failed.Detail, failed.Facts = "", nil
	reply.change, reply.evidence = nil, &failed
	return reply
}

// finishChange publishes an observed write without repeating its filesystem effect.
func (a *App) finishChange(result toolReplyMsg, outcome fileMutation) tea.Cmd {
	c := result.change
	if outcome.err != nil && !outcome.written {
		return a.finishCall(refused(result, outcome.err.Error()))
	}
	c.settled = true
	if outcome.err != nil {
		c.uncertain = true
		done := *result.evidence
		done.Target, done.Output, done.Diff = c.target, "", ""
		done.Title, done.Error = "write needs verification · "+a.pathShown(c.target), outcome.err.Error()
		result.evidence = &done
		return a.finishCall(result)
	}

	done := *result.evidence
	done.Target = c.target
	if named, err := json.Marshal(map[string]string{"path": c.Path}); err == nil {
		done.Command = done.Tool + " " + a.Variables.Redact(string(named))
	}
	if done.Title == "" {
		done.Title = "changed " + a.pathShown(c.target)
		if !c.before.State.Exists {
			done.Title = "created " + a.pathShown(c.target)
		}
	}
	done.Title += fmt.Sprintf(" · +%d −%d", c.added, c.removed)
	done.Diff = a.Variables.Redact(c.unified)
	if kept, cut := shortDiff(done.Diff); cut {
		done.Diff = kept + diffCut
	}
	if c.edited {
		done.Output += "\nthe user changed your text before saving it, so the file does not hold exactly what you wrote: read it before you change it again."
	}
	result.evidence = &done
	return a.finishCall(result)
}

// writeChange refuses changed file identity, contents or permissions before replacing text.
func writeChange(c *fileChange) fileMutation {
	if len(c.Content) > changeLimit {
		return fileMutation{err: fmt.Errorf("the new text is larger than %d kib", changeLimit>>10)}
	}
	now, err := session.ObserveFile(c.target)
	if err != nil || resolved(c.target) != c.target || now.State != c.before.State {
		return fileMutation{err: fmt.Errorf("%s changed while the change waited: read it again before you change it", c.Path)}
	}

	directory, err := fileDirectory(filepath.Dir(c.target), true)
	if err != nil {
		return fileMutation{err: fmt.Errorf("the file was not written: %w", err)}
	}
	defer directory.Close()
	mode := os.FileMode(0o644)
	if c.before.State.Exists {
		mode = os.FileMode(c.before.State.Mode)
	}
	outcome := (fileTarget{path: c.target, directory: directory}).replace(c.before, []byte(c.Content), mode)
	if outcome.err != nil {
		if outcome.written {
			outcome.err = fmt.Errorf("the file was replaced, but its final state or durability could not be verified; inspect it before retrying: %w", outcome.err)
		} else {
			outcome.err = fmt.Errorf("the file was not written: %w", outcome.err)
		}
	}
	return outcome
}

// changeAction carries out what the user chose for an offered change.
func (a *App) changeAction(action string) tea.Cmd {
	c := a.offered()
	if c == nil {
		a.popup = nil
		return nil
	}

	switch action {
	case "view":
		a.showDiff("full diff · "+a.pathShown(c.target), string(c.before.Data), c.Content)
		a.popup.Hints = "esc returns to the change"
		return nil
	case "modify":
		what := a.Variables.Redact(a.pathShown(c.target))
		cmd := a.stopChange("the user did not make the change to "+what+" and asks for a different one in their next message; the file was not changed.", "the change to "+what+" was not made: you ask for a different one", "say what to change · the file was not changed")
		if a.onScreen() {
			a.focus, a.Prompt.Mode = "prompt", "insert"
		}
		return cmd
	case "cancel":
		return a.declineChange()
	}

	switch {
	case c.settle == nil:
		return nil
	case a.historyWork != nil:
		a.notice = "file history is busy · wait or /retry before deciding"
		return nil
	case a.admission != nil:
		a.notice = "a new prompt is waiting · retry or cancel it before deciding"
		return nil
	case action == "edit":
		if a.popup == nil {
			a.changeQuestion(c, "").open()
		}
		return a.edit("change", "", c.Content, -1)
	}
	return c.settle(*a.made().result, decision{Verdict: "allow"})
}

// changeEdited takes back what the user's editor left of an offered change that is not to be written: a text too
// large to be, one they left as it was, which brings the question back, or the one the file already held. an editor
// that only ended the last line, as vim does on saving, changed nothing.
func (a *App) changeEdited(text string) (tea.Cmd, bool) {
	c := a.offered()
	switch {
	case c == nil || c.settle == nil:
		a.notice = "the change is no longer waiting"
	case len(text) > changeLimit:
		a.notice = fmt.Sprintf("the new text is larger than %d kib", changeLimit>>10)
	case strings.TrimSuffix(text, "\n") == strings.TrimSuffix(c.Content, "\n"):
		a.notice = "nothing changed in the editor · the change still waits for you"
		return nil, true
	case c.before.State.Exists && text == string(c.before.Data):
		return c.settle(refused(*a.made().result, "the user set the text back to what the file already held: nothing was changed"), decision{Verdict: "allow"}), true
	}
	return nil, false
}

// declineChange leaves the file as it is, ends the turn that asked for the change and tells the model.
func (a *App) declineChange() tea.Cmd {
	what := "the change"
	if c := a.offered(); c != nil {
		what = "the change to " + a.Variables.Redact(a.pathShown(c.target))
	}
	return a.stopChange("the user declined "+what+"; the file was not changed.", "you declined "+what, "change declined")
}

// stopChange ends the turn that proposed a change, for the reason given. a change that was decided on already may be
// on its way to the file: then the model is told that instead.
func (a *App) stopChange(why, shown, status string) tea.Cmd {
	if c := a.offered(); c != nil && c.settle != nil {
		return c.settle(*a.made().result, decision{Verdict: "stop", Text: why, Shown: shown, status: status})
	}
	if a.changeAuthorized() {
		why, shown, status = "the user stopped the turn after authorizing the file change; its outcome is still being saved. inspect the file before changing it again.", "turn stopped · file change outcome is being saved", "inspect the file · its write was already authorized"
	}
	a.stopAgent("decline")
	a.unanswered(why, shown, status)
	return nil
}

// undoChanges restores the latest captured assistant turn through durable history.
func (a *App) undoChanges() tea.Cmd {
	if a.busy && a.historyWork == nil {
		return a.afterTurn("undo", "the undo", a.undoChanges)
	}
	return a.startHistoryUndo(a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords)
}

func (a *App) reportUndo(back, left []string) {
	if len(back) == 0 {
		a.notice = "nothing undone · changed since the assistant wrote them: " + strings.Join(left, ", ")
		return
	}
	said := "undid the file changes of the last turn: " + strings.Join(back, ", ") + " hold again what they held before it."
	status := fmt.Sprintf("%d files hold what they held before the last turn", len(back))
	if len(back) == 1 {
		status = back[0] + " holds what it held before the last turn"
	}
	if len(left) > 0 {
		said += " not undone, because they were changed again since: " + strings.Join(left, ", ") + "."
		status += " · left alone, changed since: " + strings.Join(left, ", ")
	}
	a.news("the user "+said, "you "+said, status)
}
