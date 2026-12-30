package ui

import (
	"context"
	"errors"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

type promptHistoryMsg struct {
	read      *historyOperation
	boundary  uint64
	required  bool
	root      *session.Session
	source    os.FileInfo
	available historyAvailability
	err       error
}

// beginFiles reads the file history of the root conversation before prompts are saved, so that the files can be put
// back to where they stood at each of them. it is asked only while no other file history is held.
func (a *App) beginFiles(admitted context.Context, settle func(beginning, error) tea.Cmd) tea.Cmd {
	ctx, cancel := context.WithCancel(admitted)
	phase := &historyPhase{cancel: cancel, result: make(chan historyResult, 1)}
	request := a.newHistoryOperation()
	request.intent, request.settle, request.phase = a.admission, settle, phase
	request.again = func() tea.Cmd { return a.beginFiles(admitted, settle) }
	a.prepareHistoryReadiness(request)
	a.historyWork = request
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		phase.result <- historyResult{prompt: readPromptRoot(ctx, request)}
		a.post(historyReadyMsg{operation: request, phase: phase})
	}()
	return a.next()
}

// finishPromptHistory answers for the prompts the history was read for, if they still wait. what is known about it
// counts from here on: results of commands that waited for it are told with the prompts. when another conversation of the
// same root changed it meanwhile it is read again.
func (a *App) finishPromptHistory(m promptHistoryMsg) tea.Cmd {
	if !a.retireHistory(m.read) {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	owner, intent := m.read.owner, m.read.intent
	var cmd tea.Cmd
	if owner.admission == intent {
		cmd = a.within(owner, func() tea.Cmd {
			switch {
			case a.readinessCurrent(m.read.readiness):
				a.readiness.known, a.readiness.failed = true, m.err != nil
				a.readiness.available = m.available
			case m.read.storage == a.Store:
				return m.read.again()
			default:
				m.err = errors.New("conversation history references changed during prompt preparation")
			}
			return m.read.settle(a.checkpoints(m, intent.newTurn), m.err)
		})
	}
	return tea.Batch(cmd, a.advanceHistory())
}

// checkpoints marks every new prompt with where the files stand. a prompt that joins a running turn leaves the files
// of that turn in the group they are in.
func (a *App) checkpoints(m promptHistoryMsg, newTurn bool) beginning {
	return func(candidate *session.Session) (func(), error) {
		unavailable := ""
		if m.available.restore || m.available.unresolved {
			unavailable = "file-recovery-required"
		} else if a.fileWritersActive() {
			unavailable = "file-writers-active"
		}
		for i := len(a.Session.Messages); i < len(candidate.Messages); i++ {
			message := &candidate.Messages[i]
			if message.Role == "user" && !message.Notice() {
				message.Checkpoint = &session.FileCheckpoint{ID: session.ID(), Root: m.read.root, Boundary: m.boundary, Unavailable: unavailable}
			}
		}
		if err := a.referencePromptRoot(m); err != nil {
			return nil, fmt.Errorf("file history preparation failed: %w", err)
		}
		candidate.FileHistory = m.read.root
		return func() {
			if a.readiness == m.read.readiness {
				a.readiness.reference, a.readiness.required = m.read.root, true
			}
			if a.notice == "" {
				a.notice = a.historyReadinessNotice()
			}
			if a.notice == "" && m.available.restore {
				a.notice = "a file restoration is unfinished · settle it with /file-recovery"
			}
			if newTurn {
				a.captureRoot, a.captureGeneration, a.captureBoundary = m.read.root, a.generation, m.boundary
			}
		}, nil
	}
}

// readPromptRoot releases the decoded history before returning a prompt's fixed boundary.
func readPromptRoot(ctx context.Context, request *historyOperation) promptHistoryMsg {
	history, result := loadHistoryRoot(ctx, request)
	result.boundary = history.Next
	if result.err == nil {
		result.available, result.err = inspectHistoryAvailability(history)
	}
	return result
}

// loadHistoryRoot distinguishes fresh absence from missing referenced rollback data.
func loadHistoryRoot(ctx context.Context, request *historyOperation) (session.FileHistory, promptHistoryMsg) {
	history, result := readHistoryRoot(ctx, request)
	if result.err == nil && !result.required {
		if result.err = ctx.Err(); result.err == nil {
			result.err = request.storage.SaveFileHistory(history)
		}
	}
	return history, result
}

// rootReads bounds how often a root is read until nobody saved it meanwhile.
const rootReads = 8

// readRoot reads a root with the file it was read from, whole and unchanged. there is no file when it was never saved.
func readRoot(ctx context.Context, storage store.Store, id string) (session.Session, os.FileInfo, error) {
	for range rootReads {
		before, err := storage.SessionInfo(id)
		if err != nil {
			return session.Session{}, nil, err
		}
		root, err := storage.LoadContext(ctx, id)
		if err != nil {
			return session.Session{}, before, err
		}
		if root.Parent != "" {
			return session.Session{}, before, errors.New("the file history belongs to a conversation that is not a root")
		}
		if after, err := storage.SessionInfo(id); err == nil && sameSessionFile(before, after) {
			return root, before, nil
		}
	}
	return session.Session{}, nil, errors.New("saved file history root changed during preparation")
}

// readHistoryRoot inspects references without initializing history or changing saved sessions.
func readHistoryRoot(ctx context.Context, request *historyOperation) (session.FileHistory, promptHistoryMsg) {
	result := promptHistoryMsg{read: request}
	storage := request.storage
	required := request.required
	if !required || !request.live {
		root, info, err := readRoot(ctx, storage, request.root)
		if err != nil && !(info == nil && errors.Is(err, os.ErrNotExist) && request.live && !required) {
			result.err = err
			return session.FileHistory{}, result
		}
		if err == nil {
			required = required || root.FileHistory != ""
			if !request.live {
				result.root, result.source = &root, info
			}
		}
	}

	history, err := storage.FileHistoryContext(ctx, request.root)
	if errors.Is(err, os.ErrNotExist) && !required {
		history = session.FileHistory{Version: 1, Root: request.root, Low: 1, Next: 1}
		err = nil
	}
	result.err, result.required = err, required
	return history, result
}

// referencePromptRoot saves a child's root before publishing the child's accepted words.
func (a *App) referencePromptRoot(result promptHistoryMsg) error {
	if a.Session.ID == result.read.root {
		return nil
	}
	owner := a.conversationOf(result.read.root)
	var candidate session.Session
	if owner != nil {
		candidate = owner.Session.Clone()
		if owner == a.root() {
			if claim := a.claimedPrompt(); claim == nil || claim.owner == owner {
				candidate.Draft = a.Prompt.String()
			}
		}
	} else {
		if result.root == nil {
			return errors.New("file history root left the workspace; retry preparation")
		}
		current, err := a.Store.SessionInfo(result.read.root)
		if err != nil || !sameSessionFile(result.source, current) {
			return errors.New("saved file history root changed; retry preparation")
		}
		candidate = *result.root
	}
	if candidate.Parent != "" || candidate.FileHistory != "" && candidate.FileHistory != result.read.root {
		return errors.New("file history root no longer matches this conversation")
	}
	if candidate.FileHistory == result.read.root {
		return nil
	}

	candidate.FileHistory = result.read.root
	if err := a.Store.Save(candidate); err != nil {
		return err
	}
	if owner != nil {
		owner.Session = candidate
	}
	return nil
}

// referenceCaptureRoot saves both private references before authorizing a file effect.
func (a *App) referenceCaptureRoot(result promptHistoryMsg) error {
	if err := a.referencePromptRoot(result); err != nil {
		return err
	}
	candidate := a.Session.Clone()
	candidate.FileHistory = result.read.root
	if err := result.read.storage.Save(candidate); err != nil {
		return err
	}
	a.Session = candidate
	return nil
}

// sameSessionFile detects intervening atomic session saves before dormant-root publication.
func sameSessionFile(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime() == after.ModTime()
}
