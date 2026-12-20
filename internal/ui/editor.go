package ui

import (
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/terminal"
	"github.com/erdajt/wraith/internal/vim"
)

type stagedEdit struct {
	PTY                  *terminal.PTY
	Shell, Path, Pending string
}

type editedMsg struct {
	owner          *conversation
	Call           *toolCall
	Change         *fileChange
	Parent         *menu
	Staged         *stagedEdit
	Kind, Language string
	SessionID      string
	Input          *vim.Buffer
	Draft          string
	File           *editor.File
	Index          int
	Err            error
}

// edit prepares an editing file and hands terminal control to the configured editor.
// the editor takes the terminal, so it waits for a reply being written, which could not be read behind it.
func (a *App) edit(kind, language, text string, index int) tea.Cmd {
	if a.shown.inspection != nil {
		a.notice = "close the preview before opening the editor"
		return nil
	}

	sessionID := a.Session.ID
	draft := editedMsg{owner: a.conversation, SessionID: sessionID}
	if kind == "draft" {
		draft.Input, draft.Draft = a.Prompt, a.Prompt.String()
		if !a.draftEditCurrent(draft) {
			return nil
		}
	}

	var call *toolCall
	var change *fileChange
	parent := a.popup
	if kind == "change" {
		a.reconcileCall()
		call, change = a.call, a.offered()
		if change == nil || change.settled {
			a.notice = "the change is no longer waiting"
			return nil
		}
	}
	if a.shown.busy || a.shown.admission != nil || (a.busy || a.admission != nil) && a.conversation == a.root() {
		return a.afterTurn("editor", "the editor", func() tea.Cmd {
			if kind == "draft" && !a.draftEditCurrent(draft) {
				return nil
			}
			if kind == "file" && a.Session.ID != sessionID {
				a.notice = "the file editor was set aside when the conversation changed"
				return nil
			}
			if kind == "change" {
				a.reconcileCall()
				if a.call != call || a.offered() != change || change.settled {
					a.notice = "the change is no longer waiting"
					return nil
				}
				if a.popup != parent {
					a.notice = "the editor was set aside when you left its permission menu"
					return nil
				}
			}
			return a.edit(kind, language, text, index)
		})
	}
	if a.busy {
		a.notice = "the editor takes over the terminal · it opens once the response is finished or cancelled"
		return nil
	}
	if a.demo {
		a.notice = "external editing is disabled in demo mode"
		return nil
	}

	var staged *stagedEdit
	if kind == "staged" {
		p := a.shells[a.lastShell]
		if p == nil {
			a.notice = "staged shell no longer exists"
			return nil
		}
		if p.Pending == "" || p.PasteID != "" {
			a.notice = "wait for insertion acknowledgement before editing the staged command"
			return nil
		}
		staged = &stagedEdit{PTY: p.PTY, Shell: a.lastShell, Path: p.Path, Pending: p.Pending}
	}

	ext := ".md"
	switch kind {
	case "file":
		target := text
		if !filepath.IsAbs(target) || resolved(target) != target {
			a.notice = "the original file location changed · open it directly in your editor"
			return nil
		}
		before, err := fileImage(target)
		if err != nil {
			a.notice = err.Error()
			return nil
		}
		if !before.State.Exists {
			a.notice = "the original file no longer exists"
			return nil
		}
		change = &fileChange{Path: target, target: target, before: before}
		text = string(before.Data)
		ext = filepath.Ext(target)
	case "change":
		if c := a.offered(); c != nil && filepath.Ext(c.target) != "" {
			ext = filepath.Ext(c.target)
		}
	case "environment":
		ext = ".env"
	case "output":
		ext = ".log"
	case "prompt", "draft":
		text = a.Prompt.String()
	case "instructions":
		text = a.Instructions
	case "config":
		candidate := a.Config
		if a.plugins != nil {
			var err error
			candidate, err = config.LoadDirectory(a.Paths.Config)
			if err != nil {
				a.notice = err.Error()
				return nil
			}
		}
		a.configEditBase = &candidate
		b, _ := config.Encode(candidate, "config.yaml")
		text = string(b) + "\n"
		ext = ".yaml"
	case "pin":
		if index < 0 || index >= len(a.Session.Pins) {
			a.notice = "pin no longer exists"
			return nil
		}
		text = a.Session.Pins[index]
	case "response":
		if index < 0 || index >= len(a.Session.Messages) {
			a.notice = "no response selected"
			return nil
		}
		text = a.messageAt(index)
	case "block", "run", "staged", "extension-tool":
		ext = editor.Extension(language)
		if kind == "block" || kind == "staged" {
			if err := a.refreshVariables(); err != nil {
				a.notice = err.Error()
				return nil
			}
			if _, err := a.Variables.Validate(text, true); err != nil {
				a.notice = err.Error()
				return nil
			}
			if ext == ".sh" {
				var err error
				text, err = a.Variables.Shell(text)
				if err != nil {
					a.notice = err.Error()
					return nil
				}
			} else {
				text, _ = a.Variables.Expand(text)
			}
		}
	}

	f, err := editor.Prepare(filepath.Join(a.Paths.Cache, "edits"), ext, text)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	cmd, err := f.Command(a.Config.Editor)
	if err != nil {
		f.Remove()
		a.notice = err.Error()
		return nil
	}
	a.editorFile = f
	a.editing = true
	owner := a.conversation
	if kind == "change" {
		a.popup = nil
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return editedMsg{owner: owner, Kind: kind, Language: language, File: f, Index: index, Err: err, Staged: staged, Call: call, Change: change, Parent: parent, SessionID: sessionID, Input: draft.Input, Draft: draft.Draft}
	})
}

// draftEditCurrent keeps a historical prompt edit attached to its original input.
func (a *App) draftEditCurrent(m editedMsg) bool {
	if !a.onScreen() || a.conversation != m.owner || a.Session.ID != m.SessionID || a.Prompt != m.Input || a.Prompt.String() != m.Draft {
		a.notice = "the conversation or draft changed while the editor was waiting"
		return false
	}
	return true
}

// editResponse edits an assistant response or requests a fork before editing a user message.
func (a *App) editResponse() tea.Cmd {
	i := a.selected
	if i < 0 || i >= len(a.Session.Messages) {
		i = len(a.Session.Messages) - 1
		for i >= 0 && a.Session.Messages[i].Role != "assistant" {
			i--
		}
	}

	if i >= 0 && a.Session.Messages[i].Notice() {
		a.notice = "notices are written by wraith and cannot be edited"
		return nil
	}
	if i >= 0 && a.Session.Messages[i].Role == "user" {
		return a.confirmFork(i)
	}
	return a.edit("response", "", "", i)
}

// receiveEdit accepts only the active editor and its still-current callers.
func (a *App) receiveEdit(m editedMsg) tea.Cmd {
	if !a.editing || a.editorFile != m.File {
		return nil
	}

	a.editorFile = nil
	a.picturesSent = nil
	pending := a.editorDeferred
	a.editorDeferred = nil
	for _, message := range pending {
		if effect, ok := message.(pluginResultMsg); ok {
			if !a.pluginOwns(effect) {
				var resumes []tea.Cmd
				for _, queued := range pending {
					if callback, ok := queued.(pluginResultMsg); ok {
						discardPluginSchedules(callback)
						discardPluginResources(callback)
						discardPluginSurfaces(callback)
						if next := remainingPluginSchedules(callback); len(next.IDs) > 0 {
							resumes = append(resumes, func() tea.Msg { return next })
						}
					}
				}
				a.editing = false
				a.notice = "editor result discarded after workspace changed · edit retained at " + m.File.Path
				return tea.Batch(resumes...)
			}
		}
	}

	cmd := a.within(m.owner, func() tea.Cmd { return a.finishEdit(m) })
	a.unlend()
	return a.resumeEdit(m, pending, cmd)
}

// resumeEdit releases the existing caller effects after applying an editor result.
func (a *App) resumeEdit(m editedMsg, pending []tea.Msg, cmd tea.Cmd) tea.Cmd {
	if m.Kind == "prompt" && a.editorSucceeded && len(pending) == 0 {
		cmd = a.submit()
	}

	cmds := []tea.Cmd{cmd}
	for _, message := range pending {
		if effect, ok := message.(pluginResultMsg); ok {
			if !a.editorSucceeded {
				discardPluginSchedules(effect)
				discardPluginResources(effect)
				discardPluginSurfaces(effect)
				if next := remainingPluginSchedules(effect); len(next.IDs) > 0 {
					cmds = append(cmds, func() tea.Msg { return next })
				}
				continue
			}
			effect.Owner, effect.Draft, effect.Digest, effect.Target = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget()
			message = effect
		}
		cmds = append(cmds, func() tea.Msg { return message })
	}
	return tea.Sequence(cmds...)
}

// finishEdit validates and applies saved edits, retaining the temporary file when application fails.
// a request whose edit came to nothing gets its dialog back.
func (a *App) finishEdit(m editedMsg) tea.Cmd {
	if m.Kind == "change" {
		a.reconcileCall()
	}
	cmd := a.applyEdit(m)
	if m.Kind == "change" && m.Change != nil && a.call == m.Call && a.offered() == m.Change && !m.Change.settled && a.popup == nil {
		a.popup = m.Parent
	}
	if m.Kind == "run" || m.Kind == "extension-tool" {
		if again := a.reoffer(); again != nil {
			return again
		}
	}
	return cmd
}

// applyEdit applies one finished edit to what it was opened for.
// output is opened only to be read: nothing of it is taken back, saved or not.
func (a *App) applyEdit(m editedMsg) tea.Cmd {
	a.editing = false
	text, saved, err := m.File.Result(m.Err)
	applied := false
	a.editorSucceeded = false
	defer func() {
		a.editorSucceeded = applied
		if applied || (!saved && err == nil) {
			m.File.Remove()
		} else {
			a.notice += " · edit retained at " + m.File.Path
		}
	}()

	if err != nil {
		a.notice = "editor: " + err.Error()
		return nil
	}
	if m.Kind == "output" {
		applied = true
		a.notice = "back from the output"
		return nil
	}
	if m.Kind == "change" {
		if m.Change == nil || a.call != m.Call || a.offered() != m.Change || m.Change.settled {
			a.notice = "the change is no longer waiting"
			return nil
		}
		var cmd tea.Cmd
		cmd, applied = a.changeEdited(text)
		return cmd
	}
	if m.Kind == "file" {
		if a.Session.ID != m.SessionID || m.Change == nil {
			a.notice = "the conversation changed while the editor was open"
			return nil
		}
		if text == string(m.Change.before.Data) {
			applied = true
			a.notice = "file unchanged"
			return nil
		}
		m.Change.Content = text
		outcome := writeChange(m.Change)
		if outcome.written {
			a.changed = slices.DeleteFunc(a.changed, func(k kept) bool { return k.path == m.Change.target })
		}
		if outcome.err != nil {
			a.notice = outcome.err.Error()
			return nil
		}
		applied = true
		a.unanswered("the user edited a previously changed file in their editor; read the files you intend to change before changing them again.", "you edited a previously changed file", "saved "+a.pathShown(m.Change.target))
		return nil
	}
	if !saved {
		a.notice = "editor closed without saving"
		return nil
	}

	switch m.Kind {
	case "environment":
		_, err = a.envEdit.Store.Save(a.Directory, a.envEdit.Scope, a.envEdit.Revision, text)
		if err != nil {
			a.notice = err.Error()
			return nil
		}
		if err = a.refreshVariables(); err != nil {
			a.notice = err.Error()
			return nil
		}
		applied = true
		return a.environmentCommand(string(a.envEdit.Scope), true)
	case "prompt", "draft":
		if m.Kind == "draft" {
			if !a.draftEditCurrent(m) {
				return nil
			}

			candidate := a.Session.Clone()
			candidate.Draft = text
			if err := a.Store.Save(candidate); err != nil {
				a.notice = err.Error()
				return nil
			}
			a.Session = candidate
		}

		a.Prompt.Set(text)
		a.focus = "prompt"
		applied = true
		a.notice = "prompt updated"
		if strings.TrimSpace(text) != "" {
			a.notice += " · " + a.Config.Keys["send"] + " sends"
		}
	case "instructions":
		if len(text) > 64<<10 {
			a.notice = "persistent instructions exceed 64 kib"
			return nil
		}
		if err = fsutil.Bytes(filepath.Join(a.Paths.Config, "instructions.md"), []byte(text)); err != nil {
			a.notice = err.Error()
			return nil
		}
		a.Instructions = text
		applied = true
		a.notice = "persistent instructions saved"
	case "config":
		c, e := config.Load(m.File.Path)
		if e != nil {
			a.notice = "config unchanged: " + e.Error()
			return nil
		}
		effective := c
		if a.plugins != nil {
			effective, e = a.mergeYamlEdit(c)
			if e != nil {
				a.notice = "config unchanged: " + e.Error()
				return nil
			}
		}
		registry, e := a.buildKeymaps(effective)
		if e != nil {
			a.notice = "config unchanged: " + e.Error()
			return nil
		}
		if err = config.Save(config.File(a.Paths.Config), c); err != nil {
			a.notice = err.Error()
			return nil
		}
		applied = true
		c = effective
		a.configEditBase = nil
		a.Config, a.keymaps, a.keyPending = c, registry, nil
		a.Client = a.providerClient(c)
		a.Session.Model = c.Model
		a.Session.Provider = c.Provider
		a.persist("settings saved · shell changes apply to new shells")
		return a.probe()
	case "pin":
		if m.Index < 0 || m.Index >= len(a.Session.Pins) || len(text) > 64<<10 {
			a.notice = "pin is missing or exceeds 64 kib"
			return nil
		}

		candidate := a.Session.Clone()
		candidate.Pins[m.Index] = strings.TrimSpace(text)
		if candidate.Pins[m.Index] == "" {
			a.notice = "empty pin rejected; use unpin to remove it"
			return nil
		}

		if err := a.Store.Save(candidate); err != nil {
			a.notice = err.Error()
			return nil
		}
		a.Session = candidate
		applied = true
		return a.memoryCommand("pins", "")
	case "response":
		candidate := a.Session.Clone()
		archive, e := a.Store.Archive(candidate)
		if e != nil {
			a.notice = e.Error()
			return nil
		}

		candidate.Messages[m.Index].Content = text
		candidate.Messages[m.Index].Edited = true
		candidate.Archives = append(candidate.Archives, archive)
		candidate.Usage.InputEstimate = 0
		if err = a.Store.Save(candidate); err != nil {
			a.notice = err.Error()
			return nil
		}
		applied = true
		a.Session = candidate
		a.notice = "response edited · original archived"
	case "extension-tool":
		if a.proposal == nil || a.proposal.Extension == nil {
			a.notice = "tool approval expired"
			return nil
		}
		arguments, err := resolveToolArguments([]byte(text), a.proposal.Variables, a.proposal.Extension.Schema, a.proposal.Extension.Definition.FreeText)
		if err != nil {
			a.notice = "edited tool arguments: " + err.Error()
			return nil
		}
		a.proposal.Extension.Arguments = arguments
		applied = true
		return a.runExtension(*a.proposal)
	case "run":
		if a.proposal == nil {
			a.notice = "command approval expired"
			return nil
		}
		if strings.TrimSpace(text) == "" || strings.ContainsAny(text, "\x00\x1b\r") {
			a.notice = "edited command is empty or contains terminal controls"
			return nil
		}
		command, e := a.proposal.Variables.Shell(text)
		if e != nil {
			a.notice = e.Error()
			return nil
		}
		a.proposal.Command, a.proposal.Resolved, a.proposal.Text = text, command, text
		a.proposal.Source += "-edited"
		a.proposal.policyEdited = true
		applied = true
		return a.runApproved()
	case "block", "staged":
		if m.Kind == "staged" {
			if m.Staged == nil {
				a.notice = "staged edit has no shell target"
				return nil
			}
			p := a.shells[m.Staged.Shell]
			if p == nil || p.PTY != m.Staged.PTY || p.Path != m.Staged.Path || p.Pending != m.Staged.Pending || p.PasteID != "" {
				a.notice = "staged command changed while the editor was open"
				return nil
			}
		}
		if m.Kind == "staged" && strings.TrimSpace(text) == "" {
			a.notice = "empty staged command rejected"
			return nil
		}
		if strings.Contains(text, "wraith::") {
			if editor.Extension(m.Language) != ".sh" {
				a.notice = "resolve private references in the source before saving"
				return nil
			}
			if err := a.refreshVariables(); err != nil {
				a.notice = err.Error()
				return nil
			}
			text, err = a.Variables.Shell(text)
			if err != nil {
				a.notice = err.Error()
				return nil
			}
		}

		path, command, e := editor.Stage(filepath.Join(a.Paths.Data, "snippets"), m.Language, text)
		if e != nil {
			a.notice = e.Error()
			return nil
		}

		applied = true
		snippet := pane{Path: path, Language: m.Language, Pending: command}
		if m.Kind == "staged" {
			return a.stage(m.Staged.Shell, snippet, true)
		}
		return a.stageSnippet(snippet)
	}
	return nil
}

// stageSnippet hands an edited snippet to the shell the user works in, and asks an extension for one when none is shown.
func (a *App) stageSnippet(snippet pane) tea.Cmd {
	id, shell := a.shell()
	if shell == nil {
		if id = a.lastShell; a.shells[id] == nil {
			id = ""
		}
	}
	if id != "" && a.shellShown(id) {
		return a.stage(id, snippet, false)
	}
	if len(a.pluginManifest.Listeners["terminal_wanted"]) == 0 {
		a.notice = "saved snippet at " + snippet.Path + " · no extension offers a shell to stage it in"
		return nil
	}
	wanted, err := a.queuePluginData("", "terminal_wanted", "", map[string]any{"buffer": id, "name": "", "reason": "stage"}, nil)
	if err != nil {
		a.notice = "saved snippet at " + snippet.Path + " · " + err.Error()
		return nil
	}
	a.snippet = &snippet
	a.notice = "saved snippet at " + snippet.Path + " · it is staged once a shell opens"
	return wanted
}

// takeSnippet stages the snippet that waits for a shell in this one, once it runs.
func (a *App) takeSnippet(id string) tea.Cmd {
	p, snippet := a.shells[id], a.snippet
	if snippet == nil || p == nil || p.PTY == nil || p.Err != "" {
		return nil
	}
	a.snippet = nil
	return a.stage(id, *snippet, false)
}

// wantShell asks the extension that owns the shells for one by name, for a key bound before shells were an extension.
func (a *App) wantShell(name string) tea.Cmd {
	if len(a.pluginManifest.Listeners["terminal_wanted"]) == 0 {
		a.notice = "no extension offers a shell"
		return nil
	}
	wanted, err := a.queuePluginData("", "terminal_wanted", "", map[string]any{"buffer": "", "name": name, "reason": "toggle"}, nil)
	if err != nil {
		a.notice = err.Error()
	}
	return wanted
}

// stage places a saved snippet before a shell's prompt, unless an earlier one still waits there.
func (a *App) stage(id string, snippet pane, replace bool) tea.Cmd {
	p := a.shells[id]
	if p == nil || p.PTY == nil {
		a.notice = "saved snippet at " + snippet.Path + "; shell could not start"
		return nil
	}
	if !replace && (p.Pending != "" || p.PasteID != "") {
		a.notice = "previous command is still staged · new snippet saved at " + snippet.Path
		return nil
	}
	p.Path, p.Language = snippet.Path, snippet.Language
	if snippet.Pending == "" {
		a.notice = "saved " + snippet.Path + " · no interpreter mapped for " + snippet.Language
		return nil
	}
	p.Pending = snippet.Pending
	return a.insertSaved(id)
}

// editStaged reopens a staged snippet using its saved language and contents.
func (a *App) editStaged(id string) tea.Cmd {
	p := a.shells[id]
	if p == nil || p.Path == "" {
		return nil
	}
	a.lastShell = id

	b, err := fsutil.ReadLimit(p.Path, 4<<20)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	return a.edit("staged", p.Language, string(b), -1)
}
