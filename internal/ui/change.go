package ui

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/session"
)

const (
	changeLimit = 1 << 20
	diffKept    = 64 << 10
)

type fileChange struct {
	Path    string `json:"path"`
	Content string `json:"content"`

	target         string
	before         session.FileImage
	unified        string
	added, removed int
	asks           bool
	concern        string

	prepared, edited, committing, settled, uncertain bool
}

type kept struct {
	path    string
	before  []byte
	existed bool
	mode    os.FileMode
	after   [sha256.Size]byte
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
	if a.call == nil || a.call.result == nil {
		return nil
	}
	return a.call.result.change
}

// prepareChange reads the file a change is for and works out what the change would do to it and who decides.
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
	c.before, err = fileImage(target)
	if err != nil {
		return fmt.Errorf("%s: %w", c.Path, err)
	}
	if c.before.State.Exists && string(c.before.Data) == c.Content {
		return errors.New("the file already holds exactly this text: nothing was changed")
	}

	c.target = target
	c.unified, c.added, c.removed = diff.Unified(string(c.before.Data), c.Content, 3)
	c.asks, c.concern = a.changeAsks(target)
	c.prepared = true
	return nil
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

// offerChange takes the change a tool call proposed to whoever decides on it: nobody, or the user in a dialog
// that waits until their input is free. a change that cannot be made is the call's failure.
func (a *App) offerChange(result toolReplyMsg) tea.Cmd {
	c := result.change
	if c.committing {
		return nil
	}
	if !c.prepared {
		if err := a.prepareChange(c); err != nil {
			return a.refuseChange(result, err.Error())
		}
	}
	if !c.asks {
		return a.applyChange(result)
	}
	a.call.result = &result
	row := fmt.Sprintf("%s · +%d −%d", result.evidence.Message().Activity().Headline, c.added, c.removed)
	return a.propose("file change", a.Variables.Redact(row), func() tea.Cmd {
		a.changeDialog(c)
		a.cautious()
		return nil
	})
}

// changeDialog opens the question about an offered change. the user comes back to it from the diff or from
// their editor at once, as they left it by their own key.
func (a *App) changeDialog(c *fileChange) {
	a.popup = &menu{Kind: "change", Title: a.asker("file change · " + a.pathShown(c.target)), Items: []item{
		{"apply", "apply", "write the file"},
		{"edit", "edit", "open it in your editor · a change you save is applied"},
		{"view full diff", "view", "read every changed line"},
		{"ask for a different change", "modify", "write nothing and say what you want instead"},
		{"reject", "cancel", "stop this agent turn"},
	}}
}

// refuseChange answers a tool call whose change was not made with the reason, and the turn goes on.
func (a *App) refuseChange(result toolReplyMsg, why string) tea.Cmd {
	failed := *result.evidence
	failed.Output, failed.Title, failed.Error = "", "", why
	result.change, result.evidence = nil, &failed
	return a.finishCall(result)
}

// applyChange writes a change over the file it was proposed for and answers the tool call with what was done.
// a file that no longer holds what the change was made from is left alone. the row names the file and keeps the
// diff, not the text the call carried, and the conversation keeps what the file held before the turn, for /undo.
func (a *App) applyChange(result toolReplyMsg) tea.Cmd {
	if a.historyWork != nil {
		a.notice = "file history is busy · wait or /retry before deciding"
		return nil
	}
	if a.admission != nil {
		a.notice = "a new prompt is waiting · retry or cancel it before deciding"
		return nil
	}

	c := result.change
	if c.settled || c.committing {
		return nil
	}
	return a.finishChange(result, writeChange(c))
}

// finishChange publishes an observed write without repeating its filesystem effect.
func (a *App) finishChange(result toolReplyMsg, outcome fileMutation) tea.Cmd {
	c := result.change
	if outcome.err != nil && !outcome.written {
		return a.refuseChange(result, outcome.err.Error())
	}
	c.settled = true
	if outcome.err != nil {
		c.uncertain = true
		a.changed = slices.DeleteFunc(a.changed, func(k kept) bool { return k.path == c.target })
		done := *result.evidence
		done.Target, done.Output, done.Diff = c.target, "", ""
		done.Title, done.Error = "write needs verification · "+a.pathShown(c.target), outcome.err.Error()
		result.evidence = &done
		return a.finishCall(result)
	}

	a.keepChange(kept{path: c.target, before: c.before.Data, existed: c.before.State.Exists, mode: os.FileMode(c.before.State.Mode), after: sha256.Sum256([]byte(c.Content))})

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
	if len(done.Diff) > diffKept {
		done.Diff = done.Diff[:strings.LastIndexByte(done.Diff[:diffKept], '\n')+1] + "… the rest of the diff is not kept"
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
	now, err := fileImage(c.target)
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
	if c.committing && action != "cancel" && action != "modify" && action != "view" {
		return nil
	}

	switch action {
	case "apply":
		a.popup = nil
		return a.applyChange(*a.call.result)
	case "edit":
		if a.popup == nil {
			a.changeDialog(c)
		}
		return a.edit("change", "", c.Content, -1)
	case "view":
		a.showDiff("full diff · "+a.pathShown(c.target), string(c.before.Data), c.Content)
		a.popup.Hints = "esc returns to the change"
	case "modify":
		if a.changeAuthorized() {
			a.declineChange()
			if a.onScreen() {
				a.focus, a.Prompt.Mode = "prompt", "insert"
			}
			return nil
		}
		what := a.Variables.Redact(a.pathShown(c.target))
		a.popup = nil
		a.stopAgent("decline")
		a.unanswered("the user did not make the change to "+what+" and asks for a different one in their next message; the file was not changed.", "the change to "+what+" was not made: you ask for a different one", "say what to change · the file was not changed")
		if a.onScreen() {
			a.focus, a.Prompt.Mode = "prompt", "insert"
		}
	case "cancel":
		a.declineChange()
	}
	return nil
}

// changeEdited takes back the text of an offered change from the user's editor. a text they changed is theirs to
// apply, so it is written at once; one they left as it was brings the question back. an editor that only ended
// the last line, as vim does on saving, changed nothing.
func (a *App) changeEdited(text string) (tea.Cmd, bool) {
	c := a.offered()
	switch {
	case c == nil || c.committing:
		a.notice = "the change is no longer waiting"
		return nil, false
	case len(text) > changeLimit:
		a.notice = fmt.Sprintf("the new text is larger than %d kib", changeLimit>>10)
		return nil, false
	case strings.TrimSuffix(text, "\n") == strings.TrimSuffix(c.Content, "\n"):
		a.notice = "nothing changed in the editor · the change still waits for you"
		return nil, true
	case c.before.State.Exists && text == string(c.before.Data):
		return a.refuseChange(*a.call.result, "the user set the text back to what the file already held: nothing was changed"), true
	}
	c.Content, c.edited = text, true
	c.unified, c.added, c.removed = diff.Unified(string(c.before.Data), text, 3)
	cmd := a.applyChange(*a.call.result)
	return cmd, c.settled && !c.uncertain
}

// declineChange leaves the file as it is, ends the turn that asked for the change and tells the model.
func (a *App) declineChange() {
	what := "the change"
	if c := a.offered(); c != nil {
		what = "the change to " + a.Variables.Redact(a.pathShown(c.target))
	}
	authorized := a.changeAuthorized()
	a.popup = nil
	a.stopAgent("decline")
	if authorized {
		a.unanswered("the user stopped the turn after authorizing the file change; its outcome is still being saved. inspect the file before changing it again.", "turn stopped · file change outcome is being saved", "inspect the file · its write was already authorized")
		return
	}
	a.unanswered("the user declined "+what+"; the file was not changed.", "you declined "+what, "change declined")
}

// undoChanges gives every file the last turn changed back what it held before that turn, and tells the model.
// a file that no longer holds what the turn wrote was changed since by someone else, and is left alone.
func (a *App) undoChanges() tea.Cmd {
	if a.historyWork != nil {
		a.notice = "file history is busy · wait or /retry before undo"
		return nil
	}
	if a.busy {
		return a.afterTurn("undo", "the undo", a.undoChanges)
	}
	if len(a.changed) == 0 {
		a.notice = "the assistant changed no file in its last turn"
		return nil
	}
	var back, left []string
	for _, k := range a.changed {
		now, err := fileText(k.path)
		if err == nil && sha256.Sum256(now) == k.after {
			if k.existed {
				err = fsutil.Replace(k.path, k.before, k.mode)
			} else {
				err = os.Remove(k.path)
			}
		} else {
			err = errors.New("changed since")
		}
		if err != nil {
			left = append(left, a.Variables.Redact(a.pathShown(k.path)))
			continue
		}
		back = append(back, a.Variables.Redact(a.pathShown(k.path)))
	}
	a.changed = nil
	a.reportUndo(back, left)
	return nil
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
	a.unanswered("the user "+said, "you "+said, status)
}
