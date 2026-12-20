package ui

import (
	"context"
	"errors"
	"os"

	"github.com/erdajt/wraith/internal/session"
)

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

// readHistoryRoot inspects references without initializing history or changing saved sessions.
func readHistoryRoot(ctx context.Context, request *historyOperation) (session.FileHistory, promptHistoryMsg) {
	result := promptHistoryMsg{read: request}
	storage := request.storage
	required := request.required
	if !required || !request.live {
		info, err := storage.SessionInfo(request.root)
		if err != nil && !(errors.Is(err, os.ErrNotExist) && request.live && !required) {
			result.err = err
			return session.FileHistory{}, result
		}
		if err == nil {
			root, err := storage.LoadContext(ctx, request.root)
			if err != nil {
				result.err = err
				return session.FileHistory{}, result
			}
			current, err := storage.SessionInfo(request.root)
			if err != nil || !sameSessionFile(info, current) || root.Parent != "" {
				result.err = errors.New("saved file history root changed during preparation")
				return session.FileHistory{}, result
			}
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
