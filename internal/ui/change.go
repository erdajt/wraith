package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
// tool made it from, when it says so.
type fileChange struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Expect  string `json:"expect"`

	target         string
	before         session.FileImage
	unified        string
	added, removed int

	edited, committing, settled, uncertain bool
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
	return nil
}

// shortDiff keeps the lines of a diff that are saved and shown to gates, and reports whether any were left out.
func shortDiff(unified string) (string, bool) {
	if len(unified) <= diffKept {
		return unified, false
	}
	return unified[:strings.LastIndexByte(unified[:diffKept], '\n')+1], true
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
