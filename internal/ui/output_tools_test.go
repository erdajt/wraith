package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func TestOutputToolsRespectPrivacyAndSessionOwnership(t *testing.T) {
	for _, policy := range []string{"shared", "hidden", "other session"} {
		t.Run(policy, func(t *testing.T) {
			a := fixture(t)
			a.agentStopped = false
			a.environmentCommand("set TARGET=private.example", false)
			a.popup = nil
			r := runner.Record{ID: session.ID(), Session: a.Session.ID, ShareOutput: true, Output: "private.example failed\n", Status: "completed", Finished: time.Now()}
			if policy == "hidden" {
				r.OutputHidden = true
			}

			if policy == "other session" {
				r.Session = session.ID()
			}

			if err := a.history().Save(r); err != nil {
				t.Fatal(err)
			}

			a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
				var body ollama.Request
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				text := body.Messages[len(body.Messages)-1].Content
				if strings.Contains(text, "private.example") {
					t.Error("private literal reached provider")
				}

				if policy == "shared" && (!strings.Contains(text, "\n1: wraith::TARGET failed")) {
					t.Errorf("missing searched evidence: %s", text)
				}

				if policy != "shared" && (!strings.Contains(text, "denied") || strings.Contains(text, "failed")) {
					t.Errorf("unauthorized evidence: %s", text)
				}

				return response(`{"done":true,"message":{"role":"assistant","content":"checked"}}`), nil
			})
			a.pendingTool = &contextual.ToolRequest{Tool: "task_search", ID: r.ID, Query: runner.Query{Pattern: "wraith::TARGET"}}
			a.runPendingTool()
			drain(t, a)
		})
	}
}

// TestReadBudgetEndsTheTurnWithoutStoppingIt tells the model why nothing was read and leaves later wakes possible.
func TestReadBudgetEndsTheTurnWithoutStoppingIt(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.agentReads = a.Config.Execution.MaxReads
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: session.ID()}

	if cmd := a.runPendingTool(); cmd != nil || a.agentStopped || a.pendingTool != nil || a.busy {
		t.Fatal("read budget did not end the turn, or stopped it for good")
	}
	if !strings.Contains(a.notice, "task tool limit") || len(a.Session.Messages) != 1 || !a.Session.Messages[0].Notice() || !strings.Contains(a.Session.Messages[0].Content, "task tool limit reached") {
		t.Fatal("the limit was not explained to the user and the model")
	}

	id := session.ID()
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "make"}.Message())
	a.pendingRuns[id] = runner.Record{ID: id, Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "make", Status: "completed", Finished: time.Now()}
	a.deliverRuns()
	drain(t, a)
	if len(*seen) != 1 || a.agentReads != 0 {
		t.Fatalf("a later completion did not wake the model with a fresh budget: %d calls, %d reads", len(*seen), a.agentReads)
	}
}

func TestTaskOutputFollowsTheNextCursor(t *testing.T) {
	a := fixture(t)
	a.agentStopped = false
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, ShareOutput: true, Finished: time.Now(), Status: "completed"}
	for i := 1; i <= 25; i++ {
		r.Output += fmt.Sprintf("line-%02d\n", i)
	}
	if err := a.history().Save(r); err != nil {
		t.Fatal(err)
	}

	var seen []string
	a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		seen = append(seen, body.Messages[len(body.Messages)-1].Content)
		return response(`{"done":true,"message":{"role":"assistant","content":"received"}}`), nil
	})

	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: r.ID, Query: runner.Query{Limit: 20}}
	a.runPendingTool()
	drain(t, a)
	first := a.Session.Messages[0].Evidence.Page
	if first.Next != 21 || len(first.Lines) != 20 {
		t.Fatalf("first window: next %d, %d lines", first.Next, len(first.Lines))
	}

	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: r.ID, Offset: first.Next}
	a.runPendingTool()
	drain(t, a)
	if len(seen) != 2 || !strings.Contains(seen[0], "line-01") || strings.Contains(seen[0], "line-21") || !strings.Contains(seen[1], "line-21") || !strings.Contains(seen[1], "line-25") || strings.Contains(seen[1], "line-20") {
		t.Fatalf("the next cursor did not continue the output: %v", seen)
	}
	if strings.Contains(seen[0], "next_poll_ms") || a.agentReads != 2 {
		t.Fatalf("reply still asks for polling, or reads were not counted: %d", a.agentReads)
	}
}

func TestFailedReadSaveLeavesTheConversationUnchanged(t *testing.T) {
	a := fixture(t)
	a.agentStopped = false
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, ShareOutput: true, Output: "line\n", Finished: time.Now()}
	if err := a.history().Save(r); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}

	a.Store.Root = path
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: r.ID}

	a.runPendingTool()
	drain(t, a)
	if len(a.Session.Messages) != 0 || a.agentReads != 0 {
		t.Fatal("failed save consumed output")
	}
}

func TestTaskOutputMarksAnOversizedLineAndContinues(t *testing.T) {
	a := fixture(t)
	a.Config.Execution.OutputContext = 512
	a.agentStopped = false
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, ShareOutput: true, Output: strings.Repeat("x", 1024) + "\nnext\n", Finished: time.Now()}
	if err := a.history().Save(r); err != nil {
		t.Fatal(err)
	}

	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(`{"done":true,"message":{"role":"assistant","content":"observed"}}`), nil
	})
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: r.ID}
	a.runPendingTool()
	drain(t, a)
	page := a.Session.Messages[0].Evidence.Page
	if len(page.Lines) != 2 || page.Truncated || !strings.Contains(page.Lines[0].Text, "too long") || page.Lines[1].Text != "next" {
		t.Fatalf("read stalled on an oversized line: %+v", page)
	}
}

func TestOutputToolsWaitForDurableFinalResult(t *testing.T) {
	a := fixture(t)
	a.agentStopped = false
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Command: "sleep 30", Shell: "/bin/sh", ShareOutput: true}

	if err := a.jobs.Start(context.Background(), r, time.Minute); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(a.history().Root, r.ID+".json.gz")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}

	a.jobs.Close()

	if jobs := a.jobs.Snapshot(); len(jobs) != 1 || jobs[0].Err == nil {
		t.Fatalf("missing persistence failure: %+v", jobs)
	}

	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: r.ID}

	if cmd := a.runPendingTool(); cmd != nil || !a.agentStopped || a.pendingTool != nil || len(a.Session.Messages) != 0 {
		t.Fatal("unsaved final output reached conversation")
	}

	if _, err := a.jobRecord(r.ID); err != nil {
		t.Fatalf("local inspection lost: %v", err)
	}
}

func TestOutputReadDefersBeforeConsumingFullContext(t *testing.T) {
	a := fixture(t)
	a.agentStopped = false
	a.Session.Messages = []session.Message{{Role: "user", Content: strings.Repeat("long context ", 3000)}}
	id := session.ID()
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: id}
	a.runPendingTool()

	if a.popup == nil || a.popup.Kind != "overflow" || a.pendingTool == nil || a.agentReads != 0 || len(a.Session.Messages) != 1 {
		t.Fatal("read consumed context before compaction")
	}

	a.menuKey(key("n"))

	if a.pendingTool != nil || a.agentReads != 0 || len(a.Session.Messages) != 1 {
		t.Fatal("declined compaction consumed output")
	}
}

func TestFailedToolCompactionDoesNotRetryEveryTick(t *testing.T) {
	a := fixture(t)
	a.agentStopped = false
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: session.ID()}
	a.finishCompact(compactMsg{Err: context.Canceled})

	if a.pendingTool != nil || !a.agentStopped || a.agentReads != 0 {
		t.Fatal("failed compaction retained automatic read")
	}
}

func TestLargeContextDoesNotOverflowOutputBudget(t *testing.T) {
	a := fixture(t)
	a.Config = a.Config.WithModelContext(a.Session.Model, int(^uint(0)>>1)/2)
	a.agentStopped = false
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, ShareOutput: true, Output: "evidence\n", Finished: time.Now()}
	if err := a.history().Save(r); err != nil {
		t.Fatal(err)
	}

	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(`{"done":true,"message":{"role":"assistant","content":"observed"}}`), nil
	})
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: r.ID}
	a.runPendingTool()
	drain(t, a)

	if a.pendingTool != nil || len(a.Session.Messages) == 0 || a.Session.Messages[0].Evidence == nil {
		t.Fatal("valid large context incorrectly deferred output read")
	}
	if page := a.Session.Messages[0].Evidence.Page; len(page.Lines) != 1 || page.Lines[0].Text != "evidence" {
		t.Fatalf("lost output evidence: %+v", page)
	}
}

// TestTaskOutputReadsTheLastLines answers a negative offset with the end of the output, numbered as it is.
func TestTaskOutputReadsTheLastLines(t *testing.T) {
	a := fixture(t)
	a.agentStopped = false
	var text strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&text, "line %d\n", i)
	}
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, ShareOutput: true, Output: text.String(), Status: "completed", Finished: time.Now()}
	if err := a.history().Save(r); err != nil {
		t.Fatal(err)
	}
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(`{"done":true,"message":{"role":"assistant","content":"observed"}}`), nil
	})
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: r.ID, Offset: -3}
	a.runPendingTool()
	drain(t, a)
	if reply := a.Session.Messages[0].Content; !strings.Contains(reply, "lines 98-100 of 100:\nline 98\nline 99\nline 100") || strings.Contains(reply, "more follows") {
		t.Fatalf("the end of the output was not returned: %s", reply)
	}
}

// TestTaskToolCompletesAShortenedID reads the one job a partial id names, and says so when it names none or several.
func TestTaskToolCompletesAShortenedID(t *testing.T) {
	for name, tc := range map[string]struct {
		ids   []string
		given string
		want  string
	}{
		"one":     {[]string{"aaaaaa111111111111111111", "bbbbbb111111111111111111"}, "aaaaaa11", "lines 1-1 of 1:\nfrom aaaaaa111111111111111111"},
		"none":    {[]string{"aaaaaa111111111111111111"}, "cccccc", "no job of this conversation has an id starting with cccccc"},
		"several": {[]string{"aaaaaa111111111111111111", "aaaaaa222222222222222222"}, "aaaaaa", "several jobs of this conversation have an id starting with aaaaaa; give more of the id"},
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.generation, a.agentStopped = session.ID(), false
			for _, id := range tc.ids {
				r := runner.Record{ID: id, Session: a.Session.ID, ShareOutput: true, Output: "from " + id + "\n", Status: "completed", Finished: time.Now()}
				if err := a.history().Save(r); err != nil {
					t.Fatal(err)
				}
				a.Session.DeliveredRuns = append(a.Session.DeliveredRuns, id)
			}
			seen := requests(a)
			a.busy = true
			a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-tool\n{\"tool\":\"task_output\",\"id\":\"" + tc.given + "\"}\n```"}}})
			drain(t, a)
			if len(*seen) != 1 || !strings.Contains((*seen)[0], tc.want) {
				t.Fatalf("the model was not answered for id %s: %v", tc.given, *seen)
			}
		})
	}
}
