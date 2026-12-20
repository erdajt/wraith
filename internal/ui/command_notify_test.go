package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestCommandNotifiesOnlyAfterCompletion(t *testing.T) {
	for _, tc := range []struct {
		mode, share                          string
		notify, background, hide, foreground bool
		stop                                 string
	}{
		{"manual", "mode", true, false, false, false, ""},
		{"manual", "mode", true, false, false, true, ""},
		{"manual", "mode", true, true, true, false, ""},
		{"auto", "mode", true, false, false, false, ""},
		{"blocks", "mode", true, false, false, false, ""},
		{"blocks", "off", true, true, false, false, ""},
		{"blocks", "on", true, false, false, false, ""},
		{"blocks", "mode", false, true, false, false, ""},
		{"manual", "mode", true, false, false, false, "assistant"},
		{"manual", "mode", true, false, false, false, "job"},
	} {
		t.Run(fmt.Sprintf("%s/%s/notify=%t/background=%t/foreground=%t/stop=%s", tc.mode, tc.share, tc.notify, tc.background, tc.foreground, tc.stop), func(t *testing.T) {
			var a *App
			if tc.foreground {
				a = pluginFixture(t, `wraith.hooks.add("before_command", function(ctx)
	ctx.command.background = false
	return { command = ctx.command }
end)`)
			} else {
				a = fixture(t)
			}
			a.Directory = t.TempDir()
			a.Config.Terminal.Directory = a.Directory
			a.Config.Execution.Mode, a.Config.Execution.AutoShare = tc.mode, config.Share(tc.share)
			a.generation, a.agentStopped = session.ID(), false
			a.Session.Messages = []session.Message{{Role: "user", Content: "run the local check"}}
			gate := filepath.Join(a.Directory, "release")
			payload := keep(t, a, "payload", "private-output-sentinel\n")
			command := "printf ready; while [ ! -f " + editor.Quote(gate) + " ]; do sleep 0.02; done; cat " + editor.Quote(payload) + " > created.txt; cat created.txt; exit 3"
			arguments, err := json.Marshal(contextual.CommandRequest{Command: command, Reason: "local check", Notify: tc.notify, Background: tc.background})
			if err != nil {
				t.Fatal(err)
			}
			seen := modelCalls(a, func(all string) string {
				if strings.HasPrefix(all, "You review one action") {
					return `{"verdict":"safe","reason":"local check"}`
				}
				return "noted"
			})
			native := tc.mode == "blocks" && tc.share == "on"
			if native {
				a.Info.Capabilities = []string{"tools"}
				next, first := a.Client.HTTP.Transport, true
				a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
					if !first {
						return next.RoundTrip(req)
					}
					first = false
					var body ollama.Request
					if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
						return nil, err
					}
					if len(body.Tools) != 1 || body.Tools[0].Function.Name != "request_command" {
						return nil, fmt.Errorf("native command tool was not offered")
					}
					return response(`{"message":{"tool_calls":[{"function":{"name":"request_command","arguments":` + string(arguments) + `}}]}}` + "\n" + `{"done":true,"done_reason":"stop"}`), nil
				})
			}
			checks := 0
			if tc.mode == "auto" {
				checks = 1
			}
			var id string
			runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				loop(func() tea.Cmd {
					if native {
						return a.startChat()
					}
					a.busy = true
					return a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-run\n" + string(arguments) + "\n```"}}})
				})
				if tc.mode != "auto" {
					if err := settled(ctx, loop, func() bool { return a.proposal != nil && (a.held != nil || a.popup != nil) }); err != nil {
						return err
					}
					loop(func() tea.Cmd { return a.openHeld(true) })
					if err := settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "approval" }); err != nil {
						return err
					}
					loop(func() tea.Cmd {
						if tc.notify && !strings.Contains(ansi.Strip(a.View()), "notify on completion") {
							t.Error("approval omitted completion notification")
						}
						decision := "run"
						if tc.hide {
							decision = "run-hidden"
						}
						return a.approvalAction(decision)
					})
				}
				if err := settled(ctx, loop, func() bool {
					id = a.activeRun.ID
					r, err := a.jobRecord(id)
					return err == nil && r.Finished.IsZero() && strings.Contains(r.Output, "ready")
				}); err != nil {
					return err
				}
				loop(func() tea.Cmd { _, cmd := a.Update(tick(time.Now())); return cmd })
				loop(func() tea.Cmd {
					history, err := a.Store.FileHistory(a.Session.ID)
					if err != nil || len(history.Records) != 1 || history.Records[0].Action != id || history.Records[0].Path != filepath.Join(a.Directory, "created.txt") || history.Records[0].Status != "pending" {
						t.Errorf("redirection was not reserved durably before execution: %+v, %v", history, err)
					}
					if len(seen) != checks || len(a.awaited) != 0 || a.busy != tc.foreground || a.executing != tc.foreground || a.activeRun.Background == tc.foreground || receipted(a.Session.Messages, id) {
						t.Error("launch triggered a receipt or model call")
					}
					if tc.mode == "auto" && (len(seen) == 0 || !strings.Contains(<-seen, `background="true"`)) {
						t.Error("judge did not see effective background execution")
					}
					a.Prompt.Set("unfinished user draft")
					return nil
				})
				if tc.stop == "assistant" {
					loop(func() tea.Cmd {
						a.busy = true
						return a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-run\n{\"command\":\"printf next\",\"reason\":\"next step\"}\n```"}}})
					})
					loop(func() tea.Cmd {
						_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
						if !a.agentStopped || a.proposal != nil {
							t.Error("cancel did not stop the pending assistant action")
						}
						return cmd
					})
				} else if tc.stop == "job" {
					loop(func() tea.Cmd { a.cancelJob(id); return nil })
				}
				if err := os.WriteFile(gate, nil, 0600); err != nil {
					return err
				}
				if err := settled(ctx, loop, func() bool { return !a.busy && slices.Contains(a.Session.DeliveredRuns, id) }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					want := 0
					if tc.notify && tc.stop == "" {
						want = 1
					}
					if len(seen) != want || a.Prompt.String() != "unfinished user draft" {
						t.Error("wrong completion call count or changed draft")
					}
					saved, err := a.Store.Load(a.Session.ID)
					if err != nil || len(saved.DeliveredRuns) != 1 || saved.DeliveredRuns[0] != id {
						t.Errorf("completion was not saved once: %v", err)
					}
					var output string
					if len(seen) > 0 {
						output = <-seen
					}
					hidden := tc.hide || tc.mode == "blocks" && tc.share != "on"
					results, writes := 0, 0
					status, exit := "failed", 3
					if tc.stop == "job" {
						status, exit = "cancelled", -1
					}
					for _, message := range saved.Messages {
						if e := message.Evidence; e != nil {
							if e.Kind == "wrote" {
								writes++
							}
							if e.Kind == "wrote" && tc.mode == "blocks" && hidden {
								t.Error("hidden completion disclosed file changes")
							}
							if e.ID == id {
								results++
								if e.Kind != "result" || e.Status != status || e.ExitCode != exit || e.Hidden != hidden || hidden && (e.Output != "" || e.Error != "" || e.File != "") {
									t.Errorf("wrong completion evidence: %+v", e)
								}
							}
						}
					}
					if want > 0 && !hidden && !strings.Contains(output, "private-output-sentinel") {
						t.Error("completion omitted shared output")
					}
					expectedResults := 0
					if tc.notify {
						expectedResults = 1
					}
					if results != expectedResults || hidden && (strings.Contains(output, "private-output-sentinel") || strings.Contains(output, "output file:") || slices.Contains(saved.SharedRuns, id)) {
						t.Error("completion lost status or disclosed hidden output")
					}
					if tc.stop != "job" {
						content, err := os.ReadFile(filepath.Join(a.Directory, "created.txt"))
						if err != nil || string(content) != "private-output-sentinel\n" || !hidden && writes != 1 {
							t.Error("completed command lost its watched write")
						}
					}
					if tc.stop == "assistant" {
						r, err := a.jobRecord(id)
						if err != nil || !strings.Contains(r.Output, "private-output-sentinel") || r.Status != "failed" {
							t.Error("stopping the assistant cancelled its detached command")
						}
					}
					a.reconcileJobs()
					_, cmd := a.Update(tick(time.Now()))
					return cmd
				})
				loop(func() tea.Cmd {
					if a.busy || len(seen) != 0 {
						t.Error("reconciliation repeated completion")
					}
					return nil
				})
				return nil
			})
		})
	}
}
