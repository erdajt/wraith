package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDraftRevisionCancelsNativeStreamBeforeResubmission(t *testing.T) {
	for _, when := range []string{"before final", "after final"} {
		t.Run(when, func(t *testing.T) {
			root := t.TempDir()
			marker := filepath.Join(root, "invoked")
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
			a.Config.Animations, a.Config.Execution.Mode = false, "auto"
			a.Client = a.providerClient(a.Config)
			reader, writer := io.Pipe()
			started, written, cancelled, final := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(final) })
			t.Cleanup(func() {
				release()
				reader.Close()
				writer.Close()
				a.Close()
				select {
				case <-started:
					select {
					case <-written:
					case <-time.After(5 * time.Second):
						t.Error("provider writer did not stop")
					}
				default:
				}
			})
			type message struct {
				Role, Content string
				ToolCalls     []json.RawMessage `json:"tool_calls"`
			}
			second := make(chan []message, 1)
			var requests atomic.Int32
			a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				var body struct{ Messages []message }
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					return nil, err
				}
				switch requests.Add(1) {
				case 1:
					close(started)
					go func() {
						defer close(written)
						defer writer.Close()
						chunk := `data: {"choices":[{"delta":{"content":"preparing file","tool_calls":[{"index":0,"id":"file-one","type":"function","function":{"name":"put","arguments":"{\"path\":\"preview.txt\",\"content\":\"unfinished body"}}]}}]}`
						if _, err := io.WriteString(writer, chunk+"\n\n"); err != nil {
							return
						}
						<-r.Context().Done()
						close(cancelled)
						<-final
						writer.CloseWithError(r.Context().Err())
					}()
					out := response("")
					out.Body = reader
					return out, nil
				case 2:
					second <- body.Messages
					return response("data: {\"choices\":[{\"delta\":{\"content\":\"revised answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
				default:
					return nil, errors.New("unexpected continuation")
				}
			})
			a.Prompt.Set("prepare file")
			runWorkspace(t, a, a.submit(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return a.drafts != nil && len(a.drafts.sources) == 1 }); err != nil {
					return err
				}
				var failure error
				loop(func() tea.Cmd {
					a.View()
					found := false
					for i, row := range a.rows {
						if row.Section == "draft-body" {
							a.chatCursor, a.focus, found = i, "chat", true
							break
						}
					}
					if !found {
						failure = errors.New("streamed file has no selectable preview")
						return nil
					}
					a.Update(tea.KeyMsg{Type: tea.KeyEnter})
					if a.inspection == nil || a.inspection.Preview.readers[0].Buffer.String() != "unfinished body" {
						failure = errors.New("enter did not open received file content")
						return nil
					}
					a.View()
					action := a.inspection.Preview.actions[1]
					_, cmd := a.Update(tea.MouseMsg{X: action.start, Y: a.height - 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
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
				if when == "after final" {
					release()
					if err := settled(ctx, loop, func() bool { return !a.busy && a.decision == nil }); err != nil {
						return err
					}
				}
				loop(func() tea.Cmd {
					if requests.Load() != 1 || a.busy != (when == "before final") || when == "before final" && (a.decision == nil || !a.decision.revising) {
						failure = errors.New("submission did not reach the intended cancellation ordering")
						return nil
					}
					if when == "after final" {
						saved, err := a.Store.Load(a.Session.ID)
						if err != nil || len(saved.Messages) != 3 || saved.Messages[2].Role != "notice" {
							failure = errors.New("revision was not saved before later submission")
							return nil
						}
					}
					a.Prompt.Set("use a smaller change")
					cmd := a.submit()
					if when == "before final" && (len(a.queued) != 1 || a.queued[0] != "use a smaller change" || !a.busy) {
						failure = errors.New("revision did not queue behind the held final")
					}
					a.Prompt.Set("newer unsent draft")
					return cmd
				})
				release()
				if failure != nil {
					return failure
				}
				select {
				case <-written:
				case <-ctx.Done():
					return ctx.Err()
				}
				if err := settled(ctx, loop, func() bool { return requests.Load() == 2 && !a.busy && a.decision == nil }); err != nil {
					return err
				}
				loop(func() tea.Cmd { _, cmd := a.Update(tick(time.Now())); return cmd })
				loop(func() tea.Cmd {
					saved, err := a.Store.Load(a.Session.ID)
					var roles []string
					for _, m := range saved.Messages {
						roles = append(roles, m.Role)
					}
					if err != nil || strings.Join(roles, " ") != "user assistant notice user assistant" || saved.Messages[0].Content != "prepare file" || !saved.Messages[1].Interrupted || saved.Messages[1].Content != "preparing file" || saved.Messages[3].Content != "use a smaller change" || saved.Messages[4].Content != "revised answer" {
						failure = errors.New("revision history was not saved in order")
					}
					if a.busy || len(a.queued) != 0 || requests.Load() != 2 || a.Prompt.String() != "newer unsent draft" || a.proposal != nil || a.pendingTool != nil || a.call != nil {
						failure = errors.New("revision consumed newer draft or admitted unfinished tool")
					}
					return nil
				})
				return failure
			})
			var messages []message
			select {
			case messages = <-second:
			case <-time.After(5 * time.Second):
				t.Fatal("revised request was not captured")
			}
			var content strings.Builder
			for _, m := range messages {
				if len(m.ToolCalls) != 0 || m.Role == "tool" {
					t.Fatal("unfinished tool call replayed in revised request")
				}
				content.WriteString(m.Content + "\n")
			}
			text := content.String()
			if requests.Load() != 2 || strings.Count(text, "the user asked for a different response") != 1 || strings.Count(text, "use a smaller change") != 1 || strings.Index(text, "the user asked") > strings.Index(text, "use a smaller change") || strings.Contains(text, "unfinished body") || strings.Contains(text, "newer unsent draft") {
				t.Fatalf("wrong revised request context: %s", text)
			}
			for _, path := range []string{marker, filepath.Join(root, "preview.txt")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("unfinished file request executed: %s", path)
				}
			}
		})
	}
}
