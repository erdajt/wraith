package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/vim"
)

type clipboardRequest struct {
	owner    *conversation
	session  string
	prompt   *vim.Buffer
	text     string
	argv     []string
	notice   string
	feedback bool
	cancel   context.CancelFunc
}

type clipboardState struct {
	active, queued, latest *clipboardRequest
}

type copiedMsg struct {
	request *clipboardRequest
	err     error
}

// copyClipboard serializes external writes and retains only the newest waiting text.
func (a *App) copyClipboard(text string, feedback bool) tea.Cmd {
	a.clipboard.latest, a.clipboard.queued = nil, nil
	select {
	case <-a.done:
		return nil
	default:
	}
	if len(a.Config.Clipboard) == 0 {
		return nil
	}

	request := &clipboardRequest{
		owner: a.conversation, session: a.Session.ID, prompt: a.Prompt,
		text: text, argv: slices.Clone(a.Config.Clipboard), notice: a.notice, feedback: feedback,
	}
	a.clipboard.latest = request
	if a.clipboard.active != nil {
		a.clipboard.queued = request
		return nil
	}
	return a.startClipboard(request)
}

// startClipboard creates cancellation before the asynchronous command can be invoked.
func (a *App) startClipboard(request *clipboardRequest) tea.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	request.cancel = cancel
	a.clipboard.active = request
	return func() tea.Msg {
		defer cancel()
		cmd := exec.CommandContext(ctx, request.argv[0], request.argv[1:]...)
		cmd.Stdin = strings.NewReader(request.text)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		if err != nil && cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return copiedMsg{request: request, err: err}
	}
}

// reconcileClipboard keeps feedback invalid after navigation or a newer notice.
func (a *App) reconcileClipboard() {
	request := a.clipboard.latest
	if request != nil && (a.shown != request.owner || a.shown.Session.ID != request.session || a.Prompt != request.prompt || a.shown.notice != request.notice) {
		request.feedback = false
	}
}

// finishClipboard drains the queue even when the initiating conversation is no longer shown.
func (a *App) finishClipboard(result copiedMsg) tea.Cmd {
	request := result.request
	if request == nil || request != a.clipboard.active {
		return nil
	}
	request.cancel()
	a.clipboard.active = nil
	select {
	case <-a.done:
		a.clipboard.latest, a.clipboard.queued = nil, nil
		return nil
	default:
	}

	a.reconcileClipboard()
	if request == a.clipboard.latest {
		if request.feedback {
			if result.err != nil {
				request.owner.notice = request.notice + "; system clipboard failed"
			} else {
				request.owner.notice = fmt.Sprintf("%d characters copied", utf8.RuneCountInString(request.text))
			}
		}
		a.clipboard.latest = nil
	}
	if next := a.clipboard.queued; next != nil {
		a.clipboard.queued = nil
		return a.startClipboard(next)
	}
	return nil
}
