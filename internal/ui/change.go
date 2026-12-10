package ui

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/fsutil"
)

// changeLimit is the largest file a tool may change, as it is and as it would be.
const changeLimit = 1 << 20

// diffKept is how much of a change's diff stays with its row in the conversation.
const diffKept = 64 << 10

// fileChange is a change to one file that a tool answered in place proposes in place of making it. the workspace
// decides who is asked, shows what would change, writes the file and keeps what it held before.
// before is the file as it was when the change was proposed; the change is written only over that.
type fileChange struct {
	Path    string `json:"path"`
	Content string `json:"content"`

	target         string
	before         []byte
	existed        bool
	mode           os.FileMode
	unified        string
	added, removed int
	asks           bool
	concern        string

	prepared, edited, settled bool
}

// kept is what a file held before a turn changed it, and what the turn last wrote to it.
type kept struct {
	path    string
	before  []byte
	existed bool
	mode    os.FileMode
	after   [sha256.Size]byte
}

// resolved follows the links of a path as far as it exists, so a file is judged by where it really is.
func resolved(path string) string {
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
	if directory := resolved(a.Directory); within(directory, path) {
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
func (a *App) prepareChange(c *fileChange) error {
	if strings.TrimSpace(c.Path) == "" || strings.ContainsRune(c.Path, 0) {
		return errors.New("the change names no file")
	}
	if len(c.Content) > changeLimit {
		return fmt.Errorf("the new text is larger than %d kib", changeLimit>>10)
	}
	target := c.Path
	if !filepath.IsAbs(target) {
		target = filepath.Join(a.Directory, target)
	}
	target = resolved(filepath.Clean(target))
	info, err := os.Stat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.before, c.existed, c.mode = nil, false, 0o644
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file", c.Path)
	default:
		if c.before, err = fsutil.ReadLimit(target, changeLimit); err != nil {
			return fmt.Errorf("%s: %w", c.Path, err)
		}
		c.existed, c.mode = true, info.Mode().Perm()
	}
	if c.existed && string(c.before) == c.Content {
		return errors.New("the file already holds exactly this text: nothing was changed")
	}
	c.target = target
	c.unified, c.added, c.removed = diff.Unified(string(c.before), c.Content, 3)
	c.asks, c.concern = a.changeAsks(target)
	c.prepared = true
	return nil
}

// changeAsks says whether the user decides on a change to a file, and why when auto mode leaves it to them.
// manual mode asks for every change and dangerous mode for none. auto mode makes a change inside the working
// directory itself and asks for one outside it, to git's own files or to wraith's configuration.
func (a *App) changeAsks(target string) (bool, string) {
	switch a.mode() {
	case "dangerous":
		return false, ""
	case "auto":
		switch {
		case !within(resolved(a.Directory), target):
			return true, "the file is outside the working directory"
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
	if !c.prepared {
		if err := a.prepareChange(c); err != nil {
			return a.refuseChange(result, err.Error())
		}
	}
	if !c.asks {
		return a.applyChange(result)
	}
	a.call.result = &result
	return a.raise("file change", func() tea.Cmd {
		a.popup = &menu{Kind: "change", Title: a.asker("file change · " + a.pathShown(c.target)), Items: []item{
			{"apply", "apply", "write the file"},
			{"edit", "edit", "open it in your editor · a change you save is applied"},
			{"view full diff", "view", "read every changed line"},
			{"reject", "cancel", "stop this agent turn"},
		}}
		a.cautious()
		return nil
	})
}

// refuseChange answers a tool call whose change was not made with the reason, and the turn goes on.
func (a *App) refuseChange(result toolReplyMsg, why string) tea.Cmd {
	failed := *result.evidence
	failed.Output, failed.Title, failed.Error = "", "", why
	result.change, result.evidence = nil, &failed
	return a.finishCall(result)
}

// applyChange writes a change over the file it was proposed for and answers the tool call with what was done.
// a file that no longer holds what the change was made from is left alone. the row keeps the diff, and the
// conversation what the file held before the turn, for /undo.
func (a *App) applyChange(result toolReplyMsg) tea.Cmd {
	c := result.change
	now, err := os.ReadFile(c.target)
	if c.existed != (err == nil) || c.existed && string(now) != string(c.before) {
		return a.refuseChange(result, c.Path+" changed while the change waited: read it again before you change it")
	}
	if err = fsutil.Replace(c.target, []byte(c.Content), c.mode); err != nil {
		return a.refuseChange(result, "the file was not written: "+err.Error())
	}
	c.settled = true

	if a.changedIn != a.generation {
		a.changedIn, a.changed = a.generation, nil
	}
	index := slices.IndexFunc(a.changed, func(k kept) bool { return k.path == c.target })
	if index < 0 {
		a.changed = append(a.changed, kept{path: c.target, before: c.before, existed: c.existed, mode: c.mode})
		index = len(a.changed) - 1
	}
	a.changed[index].after = sha256.Sum256([]byte(c.Content))

	// the row names the file; the text the call carried is in the file now and in the diff.
	done := *result.evidence
	if named, err := json.Marshal(map[string]string{"path": c.Path}); err == nil {
		done.Command = done.Tool + " " + a.Variables.Redact(string(named))
	}
	if done.Title == "" {
		done.Title = "changed " + a.pathShown(c.target)
		if !c.existed {
			done.Title = "created " + a.pathShown(c.target)
		}
	}
	done.Title += fmt.Sprintf(" · +%d −%d", c.added, c.removed)
	done.Diff = c.unified
	if len(done.Diff) > diffKept {
		done.Diff = done.Diff[:strings.LastIndexByte(done.Diff[:diffKept], '\n')+1] + "… the rest of the diff is not kept"
	}
	if c.edited {
		done.Output += "\nthe user changed your text before saving it, so the file does not hold exactly what you wrote: read it before you change it again."
	}
	result.evidence = &done
	return a.finishCall(result)
}

// changeAction carries out what the user chose for an offered change.
func (a *App) changeAction(action string) tea.Cmd {
	c := a.offered()
	if c == nil {
		a.popup = nil
		return nil
	}
	switch action {
	case "apply":
		a.popup = nil
		return a.applyChange(*a.call.result)
	case "edit":
		a.popup = nil
		return a.edit("change", "", c.Content, -1)
	case "view":
		a.showText("change-preview", "full diff · "+a.pathShown(c.target), c.unified)
		a.popup.Hints = "esc returns to the change"
	case "cancel":
		a.declineChange()
	}
	return nil
}

// changeEdited takes back the text of an offered change from the user's editor. a text they changed is theirs to
// apply, so it is written at once; one they left as it was brings the question back.
func (a *App) changeEdited(text string) tea.Cmd {
	c := a.offered()
	switch {
	case c == nil:
		a.notice = "the change is no longer waiting"
		return nil
	case text == c.Content:
		a.notice = "nothing changed in the editor · the change still waits for you"
		return nil
	case c.existed && text == string(c.before):
		return a.refuseChange(*a.call.result, "the user set the text back to what the file already held: nothing was changed")
	}
	c.Content, c.edited = text, true
	c.unified, c.added, c.removed = diff.Unified(string(c.before), text, 3)
	return a.applyChange(*a.call.result)
}

// declineChange leaves the file as it is, ends the turn that asked for the change and tells the model.
func (a *App) declineChange() {
	what := "the change"
	if c := a.offered(); c != nil {
		what = "the change to " + a.pathShown(c.target)
	}
	a.popup = nil
	a.stopAgent("decline")
	a.unanswered("the user declined "+what+"; the file was not changed.", "change declined")
}

// undoChanges gives every file the last turn changed back what it held before that turn, and tells the model.
// a file that no longer holds what the turn wrote was changed since by someone else, and is left alone.
func (a *App) undoChanges() tea.Cmd {
	if a.busy {
		return a.afterTurn("undo", "the undo", a.undoChanges)
	}
	if len(a.changed) == 0 {
		a.notice = "the assistant changed no file in its last turn"
		return nil
	}
	var back, left []string
	for _, k := range a.changed {
		now, err := os.ReadFile(k.path)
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
			left = append(left, a.pathShown(k.path))
			continue
		}
		back = append(back, a.pathShown(k.path))
	}
	a.changed = nil
	if len(back) == 0 {
		a.notice = "nothing undone · changed since the assistant wrote them: " + strings.Join(left, ", ")
		return nil
	}
	said := "the user undid the file changes of the last turn: " + strings.Join(back, ", ") + " hold again what they held before it."
	status := fmt.Sprintf("%d files hold what they held before the last turn", len(back))
	if len(back) == 1 {
		status = back[0] + " holds what it held before the last turn"
	}
	if len(left) > 0 {
		said += " not undone, because they were changed again since: " + strings.Join(left, ", ") + "."
		status += " · left alone, changed since: " + strings.Join(left, ", ")
	}
	a.unanswered(said, status)
	return nil
}
