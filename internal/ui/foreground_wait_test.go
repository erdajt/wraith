package ui

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// requests records the last message of every model request and answers each with plain text.
func requests(a *App) *[]string {
	var seen []string
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		seen = append(seen, body.Messages[len(body.Messages)-1].Content)
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	return &seen
}

// overdue makes every awaited command look as if it had outlived the foreground wait.
func overdue(a *App) {
	for id := range a.awaited {
		a.awaited[id] = time.Now().Add(-time.Hour)
	}
}

func TestWaitedCommandStartsWithoutReceiptOrModelCall(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.approve(proposal{Command: "sleep 30", Continue: true})
	id := a.proposal.launch.ID
	a.runApproved()
	a.syncJobs()
	drain(t, a)

	if len(*seen) != 0 || len(a.Session.Messages) != 0 || a.busy || a.executing || a.popup != nil {
		t.Fatalf("waited command called the model or wrote a receipt at start: %v", *seen)
	}
	if _, waiting := a.awaited[id]; !waiting {
		t.Fatal("turn is not waiting on its command")
	}
	if r, err := a.jobRecord(id); err != nil || r.Detached || !r.Background {
		t.Fatalf("waited command was not tracked as a waited job: %+v %v", r, err)
	}
}

// TestATurnWaitsForAToolThatRunsAsAJob does not go on without its result while the tool is still at work.
func TestATurnWaitsForAToolThatRunsAsAJob(t *testing.T) {
	a := pluginFixture(t, `local open
wraith.tools.register("work",{description="work for long",approval="none",parameters={type="object"},run=function(ctx)
 local id=ctx.invocation.id
 open=wraith.invocation.defer(id,function() wraith.invocation.finish(id,"worked") end)
end})
wraith.commands.create("answer",function() wraith.invocation.resume(open) end)`)
	a.gates, a.generation, a.agentStopped = nil, session.ID(), false
	seen := modelCalls(a, func(string) string { return "noted" })
	cmd, id := makes(a, "work", `{}`)
	ticks := 0
	plays(t, a, cmd, "the job", func() bool {
		if len(a.awaited) == 1 {
			ticks++
		}
		return ticks == 20
	})
	if answered := answersTo(a.Session, id); len(answered) != 0 || len(seen) != 0 {
		t.Fatalf("the turn went on without the result: %+v", answered)
	}
	plays(t, a, a.runCommand("answer"), "the result", func() bool { return len(answersTo(a.Session, id)) == 1 && !a.busy })
	if told := answersTo(a.Session, id)[0]; !strings.Contains(told.Content, "worked") || strings.Contains(told.Content, "background") {
		t.Fatalf("the result came as something else: %s", told.Content)
	}
}

func TestCommandOutlivingTheWaitMovesToTheBackgroundOnce(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.approve(proposal{Command: "sleep 30", Continue: true})
	id := a.proposal.launch.ID
	a.runApproved()
	overdue(a)
	a.syncJobs()
	drain(t, a)
	a.syncJobs()
	drain(t, a)

	if len(*seen) != 1 || !strings.Contains((*seen)[0], "moved to the background") || !strings.Contains((*seen)[0], "id: "+id[:8]+"\n") || !strings.Contains((*seen)[0], "status: running") {
		t.Fatalf("overdue command did not hand the turn one running receipt: %v", *seen)
	}
	if len(a.awaited) != 0 {
		t.Fatal("turn still waits on a command it was told about")
	}
	if r, err := a.jobRecord(id); err != nil || !r.Finished.IsZero() {
		t.Fatalf("moving to the background stopped the command: %+v %v", r, err)
	}

	finished := runner.Record{ID: id, Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "sleep 30", Status: "completed", Output: strings.Repeat("early line\n", 15) + "last line\n", Finished: time.Now()}
	a.pendingRuns[id] = finished
	a.deliver()
	drain(t, a)

	if len(*seen) != 2 || !strings.Contains((*seen)[1], "background command finished") || !strings.Contains((*seen)[1], "status: completed") ||
		!strings.Contains((*seen)[1], "output (lines 7-16 of 16; lines 1-6 are not shown):\nearly line\n") || !strings.Contains((*seen)[1], "last line\noutput file: ") || strings.Count((*seen)[1], "early line") != 9 {
		t.Fatalf("background completion was not one notification with the end of the output: %v", *seen)
	}
}

func TestStoppedTurnGetsNoReceiptForItsOverdueCommand(t *testing.T) {
	for _, reason := range []string{"stopped", "newer turn", "other session"} {
		t.Run(reason, func(t *testing.T) {
			a := fixture(t)
			seen := requests(a)
			a.approve(proposal{Command: "sleep 30", Continue: true})
			a.runApproved()
			switch reason {
			case "stopped":
				a.agentStopped = true
			case "newer turn":
				a.generation = session.ID()
			case "other session":
				a.Session = session.New("other")
			}
			overdue(a)
			a.syncJobs()
			drain(t, a)

			if len(*seen) != 0 || len(a.Session.Messages) != 0 || len(a.awaited) != 0 {
				t.Fatalf("a turn that no longer waits received a receipt: %v", *seen)
			}
		})
	}
}

func TestNewPromptReleasesWaitedCommandsWithReceiptsFirst(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		n := len(body.Messages)
		if n < 3 || !strings.Contains(body.Messages[n-2].Content, "moved to the background") || body.Messages[n-1].Content != "do something else" {
			t.Errorf("request did not carry the receipt before the prompt: %+v", body.Messages)
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	a.approve(proposal{Command: "sleep 30", Continue: true})
	id := a.proposal.launch.ID
	a.runApproved()
	a.Prompt.Set("do something else")
	a.submit()
	drain(t, a)

	if len(a.awaited) != 0 || len(a.Session.Messages) != 3 || !a.Session.Messages[0].Notice() || a.Session.Messages[0].Evidence.ID != id || a.Session.Messages[1].Content != "do something else" {
		t.Fatalf("prompt did not release the waited command: %+v", a.Session.Messages)
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || len(saved.Messages) != 3 || saved.Messages[0].Evidence == nil {
		t.Fatalf("receipt was not saved with the prompt: %v", err)
	}
}

func TestBackgroundCompletionWakesTheModelAcrossTurnsUnlessStopped(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		a := fixture(t)
		seen := requests(a)
		id := session.ID()
		a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "make"}.Message())
		a.generation, a.agentStopped = session.ID(), stopped
		a.pendingRuns[id] = runner.Record{ID: id, Session: a.Session.ID, Generation: session.ID(), Agent: true, ShareOutput: true, Command: "make", Status: "failed", ExitCode: 2, Finished: time.Now()}
		a.deliver()
		drain(t, a)

		last := a.Session.Messages[len(a.Session.Messages)-1]
		if stopped {
			last = a.Session.Messages[1]
		}
		if len(a.Session.DeliveredRuns) != 1 || !strings.Contains(a.Session.Messages[1].Content, "exit 2") {
			t.Fatalf("completion was not stored: %+v", a.Session.Messages)
		}
		if want := map[bool]int{false: 1, true: 0}[stopped]; len(*seen) != want || stopped != last.Notice() {
			t.Fatalf("stopped=%t: model was called %d times", stopped, len(*seen))
		}
	}
}

func TestWaitedResultFromAnOlderTurnDoesNotRestartIt(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	id := session.ID()
	a.pendingRuns[id] = runner.Record{ID: id, Session: a.Session.ID, Generation: session.ID(), Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.deliver()
	drain(t, a)

	if len(*seen) != 0 || len(a.Session.Messages) != 1 || !strings.Contains(a.Session.Messages[0].Content, "uid=1000") {
		t.Fatalf("older waited result restarted its turn or lost output: %v", *seen)
	}
}

func TestOverdueCommandWaitsForAFreeWorkspaceBeforeItsReceipt(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.approve(proposal{Command: "sleep 30", Continue: true})
	a.runApproved()
	overdue(a)
	a.busy = true
	a.syncJobs()

	if len(a.Session.Messages) != 0 || len(a.awaited) != 1 {
		t.Fatal("a receipt was saved in the middle of another operation")
	}

	a.busy = false
	a.syncJobs()
	drain(t, a)
	if len(*seen) != 1 || len(a.awaited) != 0 || !strings.Contains((*seen)[0], "moved to the background") {
		t.Fatalf("receipt did not follow once the workspace was free: %v", *seen)
	}
}

// TestOwedModelCallSurvivesARequestThatCannotStart keeps the call owed without retrying on every tick.
// it is retried when the configuration changes or after a pause, and the failed attempt closes nothing on screen.
func TestOwedModelCallSurvivesARequestThatCannotStart(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.Config.Thinking = "unsupported level"
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.showRun(r, r.Output)
	viewer := a.popup
	a.deliver()
	drain(t, a)

	if len(*seen) != 0 || len(a.Session.Messages) != 1 || a.receiptSession != a.Session.ID || a.popup != viewer || !strings.Contains(a.notice, "/think") {
		t.Fatalf("a request that could not start dropped its owed call or closed the viewer: %d calls, owed %q", len(*seen), a.receiptSession)
	}

	a.notice = ""
	a.deliver()
	drain(t, a)
	if a.notice != "" || len(*seen) != 0 || a.receiptSession != a.Session.ID {
		t.Fatal("the failed request was retried at once")
	}

	a.owedAfter = time.Time{}
	a.deliver()
	drain(t, a)
	if !strings.Contains(a.notice, "/think") || len(*seen) != 0 {
		t.Fatal("the owed call was not retried after its pause")
	}

	a.Config.Thinking = "auto"
	a.deliver()
	drain(t, a)
	a.deliver()
	drain(t, a)
	if len(*seen) != 1 || a.receiptSession != "" || !strings.Contains((*seen)[0], "uid=1000") {
		t.Fatalf("owed call did not start once when the configuration changed: %d calls", len(*seen))
	}
}

func TestWakeTellsTheModelAboutCommandsStillWaitedOn(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		n := len(body.Messages)
		if n < 3 || !strings.Contains(body.Messages[n-2].Content, "uid=1000") || !strings.Contains(body.Messages[n-1].Content, "moved to the background") {
			t.Errorf("wake did not carry the result and then the receipt: %+v", body.Messages)
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	a.approve(proposal{Command: "sleep 30", Continue: true})
	waited := a.proposal.launch.ID
	a.runApproved()
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.deliver()
	drain(t, a)

	if len(a.awaited) != 0 || len(a.Session.Messages) != 3 || a.Session.Messages[1].Evidence == nil || a.Session.Messages[1].Evidence.ID != waited {
		t.Fatalf("waited command was not released before the wake: %+v", a.Session.Messages)
	}
}

// TestRetryAndCompactionCallsCarryPendingNotices proves no model call starts with a finished command left unsaid.
func TestRetryAndCompactionCallsCarryPendingNotices(t *testing.T) {
	for _, path := range []string{"retry", "compaction"} {
		a := fixture(t)
		seen := requests(a)
		a.generation, a.agentStopped = session.ID(), false
		a.Session.Messages = []session.Message{{Role: "user", Content: "go on"}}
		r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
		a.pendingRuns[r.ID] = r
		if path == "retry" {
			a.sessionCommand("retry", "")
		} else {
			a.pendingAgent = true
			a.finishCompact(compactMsg{Session: a.Session.Clone()})
		}
		drain(t, a)
		if len(*seen) != 1 || !strings.Contains((*seen)[0], "uid=1000") || len(a.pendingRuns) != 0 {
			t.Fatalf("%s started a call without the pending notice: %d calls", path, len(*seen))
		}
	}
}

// TestCallThatCannotStartAddsNoTerminalSnapshot keeps a paced retry from growing the conversation.
func TestCallThatCannotStartAddsNoTerminalSnapshot(t *testing.T) {
	a := fixture(t)
	a.Config.Execution.AutoShare = "on"
	a.Config.Thinking = "unsupported level"
	a.Session.Messages = []session.Message{{Role: "user", Content: "go on"}}
	a.startChat()
	if len(a.Session.Messages) != 1 || !strings.Contains(a.notice, "/think") {
		t.Fatalf("a call that could not start changed the conversation: %d messages, %q", len(a.Session.Messages), a.notice)
	}
}

// TestWaitedCommandGoesToTheBackgroundWhenAsked hands the assistant its receipt as soon as the user asks,
// by the key or the command, and leaves the key alone while nothing is waited on.
func TestWaitedCommandGoesToTheBackgroundWhenAsked(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 100, 40, "chat"
	seen := requests(a)
	if a.waitedHere() {
		t.Fatal("nothing runs, yet the turn is said to wait")
	}
	a.backgroundWaited()
	if a.notice != "the assistant is not waiting on a command" {
		t.Fatalf("notice %q", a.notice)
	}
	a.approve(proposal{Command: "sleep 30", Continue: true})
	id := a.proposal.launch.ID
	a.runApproved()
	a.syncJobs()
	drain(t, a)
	if !a.waitedHere() || len(*seen) != 0 {
		t.Fatalf("the turn does not wait on its command: %v", *seen)
	}
	a.key(tea.KeyMsg{Type: tea.KeyCtrlB})
	drain(t, a)
	if len(*seen) != 1 || !strings.Contains((*seen)[0], "moved to the background") || !strings.Contains((*seen)[0], "id: "+id[:8]+"\n") {
		t.Fatalf("the key did not hand the turn its receipt: %v", *seen)
	}
	if a.waitedHere() || len(a.awaited) != 0 {
		t.Fatal("the turn still waits on a command it was told about")
	}
	if r, err := a.jobRecord(id); err != nil || !r.Finished.IsZero() {
		t.Fatalf("moving to the background stopped the command: %+v %v", r, err)
	}
}

// TestApprovalSaysWhetherTheAssistantWaits tells a request the turn waits on from one it asked to run in the background.
func TestApprovalSaysWhetherTheAssistantWaits(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 100, 40
	a.approve(proposal{Command: "sleep 30", Continue: true})
	if text := ansi.Strip(strings.Join(a.menuFrame(), "\n")); !strings.Contains(text, "not executed · the assistant waits for the result") || strings.Contains(a.popup.Title, "background") {
		t.Fatalf("a waited request reads as a background one: %s\n%s", a.popup.Title, text)
	}
	a.approve(proposal{Command: "sleep 30", Continue: true, Background: true})
	if text := ansi.Strip(strings.Join(a.menuFrame(), "\n")); !strings.Contains(text, "not executed · background") || !strings.Contains(a.popup.Title, "approve background command") {
		t.Fatalf("a background request does not say so: %s\n%s", a.popup.Title, text)
	}
}

// failedReceipt starts a command whose receipt could not be saved, and returns what lets the command end.
func failedReceipt(t *testing.T, a *App, path string) (string, func()) {
	t.Helper()
	gate := filepath.Join(t.TempDir(), "gate")
	a.generation, a.agentStopped = session.ID(), false
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	restore := blockDraftSave(t, a, a.Session.ID)
	a.approve(proposal{Command: "until [ -e '" + gate + "' ]; do sleep 0.02; done; printf evidence", Continue: true, Background: path == "background start"})
	id := a.proposal.launch.ID
	a.runApproved()
	switch path {
	case "overdue":
		overdue(a)
		a.syncJobs()
	case "by key":
		a.key(tea.KeyMsg{Type: tea.KeyCtrlB})
	}
	restore()

	if _, due := a.awaited[id]; !due || !a.paused() || !strings.Contains(a.notice, "could not be saved") {
		t.Fatalf("the failed receipt is not due again: %q", a.notice)
	}
	return id, func() {
		if err := os.WriteFile(gate, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestFailedReceiptKeepsTheTurn saves a receipt late: a cancel still ends the turn, a command given to the background
// keeps running, and the assistant is told once and goes on as if the first save had worked.
func TestFailedReceiptKeepsTheTurn(t *testing.T) {
	for _, tc := range []struct {
		path, action, status string
		calls                int
	}{
		{"overdue", "cancel", "cancelled", 0},
		{"overdue", "background", "completed", 2},
		{"by key", "cancel", "completed", 0},
		{"by key", "background", "completed", 2},
		{"background start", "cancel and prompt", "completed", 2},
		{"background start", "wait", "completed", 2},
	} {
		t.Run(tc.path+"/"+tc.action, func(t *testing.T) {
			a := fixture(t)
			a.focus = "chat"
			seen := requests(a)
			id, release := failedReceipt(t, a, tc.path)
			a.syncJobs()
			if len(*seen) != 0 || receipted(a.Session.Messages, id) {
				t.Fatal("the receipt did not wait for the pause to end")
			}

			if strings.HasPrefix(tc.action, "cancel") {
				a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
				if !a.agentStopped || a.notice != "cancelled" {
					t.Fatalf("cancel was ignored: %q", a.notice)
				}
				a.notice = ""
				a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
				if tc.status == "completed" && a.notice != "" {
					t.Fatalf("a second cancel said %q", a.notice)
				}
			}
			switch {
			case strings.HasSuffix(tc.action, "prompt"):
				a.Prompt.Set("go on")
				a.submit()
				drain(t, a)
				if a.paused() {
					t.Fatal("the pause outlived a saved prompt")
				}
			case tc.action == "background":
				a.runCommand("/background")
				if !strings.Contains(a.notice, "moved to the background") {
					t.Fatalf("notice %q", a.notice)
				}
			default:
				a.owedAfter = time.Time{}
			}
			a.syncJobs()
			drain(t, a)
			if tc.calls > 0 && len(*seen) != 1 {
				t.Fatalf("the assistant went on %d times while the command ran", len(*seen))
			}

			if tc.status != "cancelled" {
				release()
			}
			pump(t, a, "the stored result", func() bool { return len(a.Session.DeliveredRuns) == 1 })
			a.syncJobs()
			drain(t, a)

			var receipts []string
			for _, message := range a.Session.Messages {
				if message.Evidence != nil && message.Evidence.ID == id && message.Evidence.Kind == "started" {
					receipts = append(receipts, message.Evidence.Status)
				}
			}
			want := []string{"running"}
			switch {
			case tc.status == "cancelled":
				want = nil
			case tc.path == "background start":
				want = []string{""}
			}
			record, err := a.history().Load(id)
			if err != nil || record.Status != tc.status || !slices.Equal(receipts, want) || len(a.Session.DeliveredRuns) != 1 || len(*seen) != tc.calls {
				t.Fatalf("status %q, receipts %q, %d results, %d calls, %v", record.Status, receipts, len(a.Session.DeliveredRuns), len(*seen), err)
			}
		})
	}
}

// TestFailedReceiptWaitsForItsConversation keeps a receipt due while another conversation is open.
func TestFailedReceiptWaitsForItsConversation(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	seen := requests(a)
	id, _ := failedReceipt(t, a, "by key")
	own := a.Session
	a.Session, a.owedAfter = session.New("other"), time.Time{}
	a.syncJobs()
	if len(a.Session.Messages) != 0 {
		t.Fatal("the receipt crossed into another conversation")
	}
	a.Session = own
	a.syncJobs()
	drain(t, a)
	if !receipted(a.Session.Messages, id) || len(*seen) != 1 {
		t.Fatal("the receipt was lost while another conversation was open")
	}
}
