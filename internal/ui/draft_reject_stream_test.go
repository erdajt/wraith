package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/session"
)

func TestDraftRejectCancelsNativeStreamAndKeepsDetachedCommand(t *testing.T) {
	root := t.TempDir()
	marker, gate := filepath.Join(root, "invoked"), filepath.Join(root, "release")
	a := pluginFixture(t, fmt.Sprintf(`wraith.tools.register("put", {
	description = "write a file",
	inline = true,
	parameters = { type = "object" },
	preview = { subject = "/path", text = "/content" },
	run = function(ctx)
		local marker = assert(io.open(%q, "w"))
		marker:write("invoked")
		marker:close()
		local args = ctx.data.arguments
		wraith.invocation.finish(ctx.invocation.id, {
			text = "wrote " .. args.path,
			change = { path = args.path, content = args.content },
		})
	end,
})
`, marker))
	a.Directory, a.Config.Terminal.Directory = root, root
	a.width, a.height = 100, 30
	a.Config.Provider, a.Session.Provider = "openai", "openai"
	profile := a.Config.Providers["openai"]
	profile.ActionProtocol, profile.APIKey, profile.KeyEnv = "native", "fixture", ""
	a.Config.Providers["openai"] = profile
	a.Config.Animations, a.Config.Execution.Mode, a.Config.Execution.CommandTimeout = false, "auto", "30s"
	a.Client = a.providerClient(a.Config)
	chunks, written := make(chan string), make(chan struct{})
	cancelled := make(chan struct{})
	var requests atomic.Int32
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) != 1 {
			return nil, errors.New("unexpected continuation")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(string(body), "approved background command accepted") {
			return nil, errors.New("stream was not started by the detached command receipt")
		}
		reader, writer := io.Pipe()
		context.AfterFunc(r.Context(), func() {
			reader.CloseWithError(r.Context().Err())
			close(cancelled)
		})
		go func() {
			defer close(written)
			defer writer.Close()
			for {
				select {
				case <-r.Context().Done():
					return
				case chunk := <-chunks:
					if _, err := io.WriteString(writer, "data: "+chunk+"\n\n"); err != nil {
						return
					}
				}
			}
		}()
		out := response("")
		out.Body = reader
		return out, nil
	})
	a.generation = session.ID()
	a.approve(proposal{Command: "printf ready; while [ ! -f " + editor.Quote(gate) + " ]; do sleep 0.02; done; printf survived-rejection; sleep 30", Continue: true, Background: true})
	if a.proposal == nil {
		t.Fatalf("detached command was not prepared: %s", a.notice)
	}
	id, generation := a.proposal.launch.ID, a.generation
	first := a.approvalAction("run")
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		select {
		case chunks <- `{"choices":[{"delta":{"content":"preparing two files","tool_calls":[{"index":0,"id":"first","type":"function","function":{"name":"put","arguments":"{\"path\":\"first.txt\",\"content\":\"first body"}},{"index":1,"id":"second","type":"function","function":{"name":"put","arguments":"{\"path\":\"second.txt\",\"content\":\"second body"}}]}}]}`:
		case <-written:
			return errors.New("provider stopped before its draft")
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := settled(ctx, loop, func() bool {
			r, _ := a.jobRecord(id)
			return a.drafts != nil && len(a.drafts.sources) == 2 && strings.Contains(r.Output, "ready")
		}); err != nil {
			return err
		}
		var failure error
		loop(func() tea.Cmd {
			a.Prompt.Set("unsent words")
			a.View()
			found := false
			for i, row := range a.rows {
				if row.Section == "draft-body" && row.Draft.native && row.Draft.index == 1 {
					a.chatCursor, a.focus, found = i, "chat", true
					break
				}
			}
			if !found {
				failure = errors.New("second received call has no selectable row")
				return nil
			}
			a.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if a.inspection == nil || a.inspection.Preview.readers[0].Buffer.String() != "second body" {
				failure = errors.New("enter did not inspect the second same-name call")
				return nil
			}
			a.View()
			_, cmd := a.Update(tea.MouseMsg{X: 1, Y: a.height - 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
			return cmd
		})
		if failure != nil {
			return failure
		}
		select {
		case <-cancelled:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-written:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.decision == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { _, cmd := a.Update(tick(time.Now())); return cmd })
		if err := os.WriteFile(gate, nil, 0600); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool {
			r, _ := a.jobRecord(id)
			return strings.Contains(r.Output, "survived-rejection")
		}); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			r, err := a.jobRecord(id)
			if err != nil || !r.Detached || r.Session != a.Session.ID || r.Generation != generation || !r.Finished.IsZero() || requests.Load() != 1 {
				failure = errors.New("reject stopped detached work or started a continuation")
			}
			if a.inspection != nil || a.Prompt.String() != "unsent words" || !a.agentStopped || a.proposal != nil || a.call != nil || a.pendingTool != nil || len(a.jobs.Snapshot()) != 1 {
				failure = errors.New("rejection lost input or admitted unfinished tool calls")
			}
			saved, err := a.Store.Load(a.Session.ID)
			n := len(saved.Messages)
			if err != nil || n != 3 || saved.Messages[0].Evidence == nil || saved.Messages[0].Evidence.ID != id || !saved.Messages[1].Interrupted || saved.Messages[1].Content != "preparing two files" || saved.Messages[2].Role != "notice" || !strings.Contains(saved.Messages[2].Content, "rejected") {
				failure = errors.New("receipt, interrupted response and rejection were not saved in order")
			}
			return nil
		})
		if failure != nil {
			return failure
		}
		for _, path := range []string{marker, filepath.Join(root, "first.txt"), filepath.Join(root, "second.txt")} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				return fmt.Errorf("unfinished request reached callback or file: %s", path)
			}
		}
		loop(func() tea.Cmd { a.cancelJob(id); return nil })
		return settled(ctx, loop, func() bool { r, _ := a.jobRecord(id); return !r.Finished.IsZero() })
	})
}
