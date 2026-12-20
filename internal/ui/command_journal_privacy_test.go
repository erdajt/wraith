package ui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
	"golang.org/x/sys/unix"
)

func TestCommandJournalPrivacyAfterUnset(t *testing.T) {
	for _, route := range []string{"live", "restart", "share", "broken journal"} {
		t.Run(route, func(t *testing.T) {
			a := fixture(t)
			a.loading = true
			a.Config.Execution.AutoShare = "on"
			a.Config.Execution.OutputContext = 256
			secret := "original-private-" + strings.Repeat("secret-middle-", 60) + "/escaped end"
			a.environmentCommand("conversation set TOKEN="+secret, false)
			a.popup = nil
			if _, err := a.Variables.Validate("wraith::TOKEN", true); err != nil {
				t.Fatal(err)
			}

			gatePath := filepath.Join(t.TempDir(), "gate")
			if err := unix.Mkfifo(gatePath, 0600); err != nil {
				t.Fatal(err)
			}
			gate, err := os.OpenFile(gatePath, os.O_RDWR, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			command := "read ready < " + editor.Quote(gatePath) + "; printf '%s\n' wraith::TOKEN " + editor.Quote(url.QueryEscape(secret))
			a.approve(proposal{Command: command, Title: secret, Continue: true, Background: true, Notify: true})
			if a.proposal == nil {
				t.Fatalf("approval missing: %s", a.notice)
			}
			id := a.proposal.launch.ID
			a.approvalAction("run")
			if jobs := a.jobs.Snapshot(); len(jobs) != 1 || !jobs[0].Record.Finished.IsZero() {
				t.Fatal("gated command did not start")
			}

			state, err := a.variableStore().Edit(a.Directory, variables.Conversation)
			if err != nil {
				t.Fatal(err)
			}
			state, err = a.variableStore().Save(a.Directory, variables.Conversation, state.Revision, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := state.Snapshot.Validate("wraith::TOKEN", true); err == nil {
				t.Fatal("original binding is still active")
			}
			if _, err := io.WriteString(gate, "continue\n"); err != nil {
				t.Fatal(err)
			}
			finishJobs(t, a)
			record, err := a.history().Load(id)
			if err != nil || record.Output != secret+"\n"+url.QueryEscape(secret)+"\n" || !strings.Contains(record.Command, secret) {
				t.Fatalf("raw command/output changed: %v", err)
			}
			local, err := runner.ReadLocalOutput(record, runner.Query{})
			if err != nil || len(local.Lines) != 2 || local.Lines[0].Text != secret || local.Stats.ObservedBytes != int64(len(record.Output)) {
				t.Fatalf("raw local view or accounting changed: %v", err)
			}

			if route != "live" {
				if err := a.Store.Save(a.Session); err != nil {
					t.Fatal(err)
				}
				saved, err := a.Store.Load(a.Session.ID)
				if err != nil {
					t.Fatal(err)
				}
				if route != "restart" {
					saved = session.New(a.Session.Model)
					saved.Named = true
				}
				a.Close()
				t.Chdir(t.TempDir())
				a, err = New(a.Config, a.Paths, saved, false)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(a.Close)
			}
			a.loading, a.agentStopped = false, false
			a.popup = nil
			seen := make(chan []byte, 4)
			a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				seen <- body
				return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), err
			})
			if route == "broken journal" {
				record.ShareOutput, record.OutputHidden = false, true
				if err := a.history().Save(record); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(a.variableStore().Root, "state.json"), []byte("broken"), 0600); err != nil {
					t.Fatal(err)
				}
				a.shareRun(record)
				pump(t, a, "broken journal share inspection", func() bool { return a.historyWork == nil })
				a.startChat()
				stored, err := a.history().Load(id)
				if err != nil || stored.ShareOutput || !stored.OutputHidden || len(a.Session.SharedRuns) != 0 || len(a.Session.Messages) != 0 || a.busy || len(seen) != 0 {
					t.Fatalf("failed journal allowed sharing or a request: %v", err)
				}
				return
			}

			if route == "share" {
				a.shareRun(record)
			} else {
				a.deliverRuns()
			}
			drain(t, a)
			if len(seen) != 1 {
				t.Fatalf("wanted one provider request, got %d: %s", len(seen), a.notice)
			}
			wire := <-seen
			var request ollama.Request
			if err := json.Unmarshal(wire, &request); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(wire), "original-private-") || strings.Contains(string(wire), "secret-middle-") || !strings.Contains(string(wire), "wraith::TOKEN") || !strings.Contains(string(wire), id[:8]) {
				t.Fatal("provider request lost redaction or trusted command identity")
			}
			for _, message := range request.Messages {
				if message.Checkpoint != nil || message.Evidence != nil {
					t.Fatal("private structured metadata reached the provider")
				}
			}
			checkResult := func(saved session.Session) {
				t.Helper()
				results := 0
				for _, message := range saved.Messages {
					if evidence := message.Evidence; evidence != nil && evidence.ID == id && (evidence.Kind == "result" || evidence.Kind == "finished") {
						results++
						if evidence.Output != "wraith::TOKEN\nwraith::TOKEN\n" || evidence.Stats == nil || evidence.Stats.ObservedBytes != local.Stats.ObservedBytes {
							t.Fatal("output was clipped before redaction or raw statistics changed")
						}
					}
				}
				if results != 1 || len(saved.DeliveredRuns) != 1 || saved.DeliveredRuns[0] != id {
					t.Fatal("command result or delivery identity is missing or duplicated")
				}
			}
			checkResult(a.Session)

			a.reconcileJobs()
			a.deliverRuns()
			if a.busy {
				t.Fatalf("reconciliation repeated delivery: pending=%d receipt=%s generation=%s", len(a.pendingRuns), a.receiptSession, a.generation)
			}
			a.shareRun(record)
			drain(t, a)
			if len(seen) != 0 {
				t.Fatal("completed result was delivered twice")
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil {
				t.Fatal(err)
			}
			checkResult(saved)
		})
	}
}
