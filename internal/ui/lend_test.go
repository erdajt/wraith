package ui

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// asking starts a background conversation whose assistant requests a command, and waits until the request is held.
func asking(t *testing.T, a *App, label string) *conversation {
	t.Helper()
	held := a.Prompt.String()
	a.Prompt.Set("typing")
	c := begin(t, a, conversationSpec{Prompt: "check who we are", Label: label})
	pump(t, a, "the request", func() bool { return c.held != nil })
	a.Prompt.Set(held)
	return c
}

// choose moves a lent or open approval onto one of its choices.
func choose(t *testing.T, popup *menu, value string) {
	t.Helper()
	popup.Index = slices.IndexFunc(popup.Items, func(i item) bool { return i.Value == value })
	if popup.Index < 0 {
		t.Fatalf("the dialog has no choice %q", value)
	}
}

// TestBackgroundApprovalIsLentToTheScreen draws the dialog of a conversation beside the one on screen over it,
// routes its keys to that conversation and leaves the visible transcript, draft and state alone.
func TestBackgroundApprovalIsLentToTheScreen(t *testing.T) {
	a := fixture(t)
	var asked atomic.Bool
	replies(a, func(string) string {
		if asked.Swap(true) {
			return "we are someone"
		}
		return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```"
	})
	a.Session.Messages = []session.Message{{Role: "user", Content: "question on screen"}}
	a.generation, a.agentStopped = session.ID(), false
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	c := asking(t, a, "scout")
	if !strings.Contains(a.View(), "scout · command approval waiting") {
		t.Fatal("a question beside the screen is not announced")
	}

	quiet(a)
	a.Update(tick(time.Now()))
	if a.lent != c || c.popup == nil || c.popup.Kind != "approval" || a.popup != nil || c.held != nil {
		t.Fatalf("the dialog was not lent once input was free: lent=%t", a.lent != nil)
	}
	if c.popup.Items[c.popup.Index].Value != "view" {
		t.Fatal("a dialog lent by the tick starts on a choice that runs something")
	}
	a.within(c, func() tea.Cmd {
		if view := a.View(); !strings.Contains(view, "APPROVAL REQUIRED · scout") || a.conversation != c {
			t.Fatal("the lent dialog lost its owner during shown-frame rendering")
		}
		return nil
	})
	if !a.inputLive() || a.actionAllowed("prompt.send") {
		t.Fatal("a lent dialog does not hold back other input")
	}
	parent := c.popup
	choose(t, parent, "view")
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, ch := range ":q" {
		a.Update(key(string(ch)))
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if c.popup != parent || a.popup != nil || a.lent != c {
		t.Fatal("return from preview lost the lent approval owner")
	}

	choose(t, c.popup, "run")
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.lent != nil || c.popup != nil || a.popup != nil || a.busy {
		t.Fatalf("answering did not give the screen back: %q", c.notice)
	}
	if report := ended(t, a, c); report.Reply != "we are someone" || report.Reason != "replied" {
		t.Fatalf("the conversation did not go on after its command: %+v", report)
	}
	if len(a.Session.Messages) != 1 || a.Prompt.String() != "" || len(a.Session.DeliveredRuns) != 0 {
		t.Fatal("the lent dialog's command reached the conversation on screen")
	}
	if n := len(c.Session.Messages); n != 4 || !c.Session.Messages[2].Notice() {
		t.Fatalf("the command did not run in the conversation that asked: %d messages", n)
	}
}

// TestLentDialogDeclineAndCancelEndOnlyThatTurn keeps the conversation on screen running through both.
func TestLentDialogDeclineAndCancelEndOnlyThatTurn(t *testing.T) {
	for _, how := range []string{"reject", "cancel key"} {
		t.Run(how, func(t *testing.T) {
			a := fixture(t)
			replies(a, func(string) string { return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```" })
			a.generation, a.agentStopped = session.ID(), false
			generation := a.generation
			stopped := false
			a.busy, a.streamSerial, a.cancel = true, 9, func() { stopped = true }
			c := asking(t, a, "scout")
			a.runCommand("pending")
			if a.lent != c || c.popup == nil || c.popup.Index != 0 {
				t.Fatalf("/pending did not lend the dialog at once: %q", a.notice)
			}

			if how == "reject" {
				choose(t, c.popup, "cancel")
				a.Update(tea.KeyMsg{Type: tea.KeyEnter})
			} else {
				choose(t, c.popup, "view")
				a.Update(tea.KeyMsg{Type: tea.KeyEnter})
				a.Update(key(":"))
				a.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			}
			report := ended(t, a, c)
			if report.Reason != "ended" || c.proposal != nil || a.lent != nil {
				t.Fatalf("the request was not ended: %+v", report)
			}
			if stopped || !a.busy || a.generation != generation || a.agentStopped {
				t.Fatal("ending a lent request touched the conversation on screen")
			}
		})
	}
}

// TestOneDialogIsLentAtATimeAndStoppingReturnsTheScreen orders several askers and frees the screen when one ends.
func TestOneDialogIsLentAtATimeAndStoppingReturnsTheScreen(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```" })
	first := asking(t, a, "first")
	second := asking(t, a, "second")
	a.held = &question{label: "compaction", open: func() tea.Cmd { return nil }}

	a.held = nil
	quiet(a)
	a.Update(tick(time.Now()))
	if a.lent != first || second.popup != nil || second.held == nil {
		t.Fatal("the longest waiting conversation did not get the screen alone")
	}
	own := false
	a.held = &question{label: "compaction", open: func() tea.Cmd { own = true; return nil }}
	a.Update(tick(time.Now()))
	if own || a.lent != first {
		t.Fatal("a question on screen opened over a lent dialog")
	}
	a.held = nil

	second.Session.Created = first.Session.Created.Add(-time.Hour)
	if a.lend(true); a.lent != first {
		t.Fatal("a second dialog took the screen from the first")
	}

	a.stopConversation(first, "done")
	if a.lent != nil {
		t.Fatal("stopping the asker kept its dialog on screen")
	}
	quiet(a)
	a.Update(tick(time.Now()))
	if a.lent != second || second.popup == nil {
		t.Fatal("the next asker did not get the screen")
	}
}

// TestLentModificationGoesToTheConversationThatAsked keeps the user's draft out of another conversation's request.
func TestLentModificationGoesToTheConversationThatAsked(t *testing.T) {
	a := fixture(t)
	var asked atomic.Bool
	sent := replies(a, func(string) string {
		if asked.Swap(true) {
			return "understood"
		}
		return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```"
	})
	a.Prompt.Set("my own draft")
	c := asking(t, a, "scout")
	a.runCommand("pending")
	if a.lent != c {
		t.Fatalf("/pending did not lend the dialog: %q", a.notice)
	}
	choose(t, c.popup, "modify")
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if c.popup == nil || c.popup.Kind != "modify-command" || a.lent != c {
		t.Fatal("the change request did not stay with the lent dialog")
	}
	for _, r := range "use whoami" {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if report := ended(t, a, c); report.Reply != "understood" {
		t.Fatalf("the change request was not answered: %+v", report)
	}
	if a.Prompt.String() != "my own draft" || a.lent != nil {
		t.Fatalf("the change request reached the draft on screen: %q", a.Prompt.String())
	}
	if last := (*sent)[len(*sent)-1]; !strings.Contains(last, "use whoami") {
		t.Fatal("the change request did not reach the conversation that asked")
	}
	framed := false
	for i, m := range c.Session.Messages {
		framed = framed || m.Notice() && strings.Contains(m.Content, "asks for a change to it in the next message") && i+1 < len(c.Session.Messages) && c.Session.Messages[i+1].Content == "use whoami"
	}
	if !framed {
		t.Fatalf("the change request is not a notice followed by the user's words: %+v", c.Session.Messages)
	}
}

// TestLentEditChangesTheRequestOfTheConversationThatAsked applies an editor result to the dialog's owner.
func TestLentEditChangesTheRequestOfTheConversationThatAsked(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```" })
	c := asking(t, a, "scout")
	a.runCommand("pending")
	choose(t, c.popup, "edit")

	a.busy = true
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.editing || !strings.Contains(a.notice, "scout · the editor · opens when this response is finished") {
		t.Fatalf("the editor opened over a reply that is still arriving, or was refused: %q", a.notice)
	}
	if a.lent != c || c.popup == nil || c.popup.Kind != "approval" {
		t.Fatal("a request whose editor waits lost its dialog")
	}
	a.busy = false
	a.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	if !a.editing || a.editorFile == nil {
		t.Fatalf("the editor did not open for the lent request: %q", c.notice)
	}

	file := a.editorFile
	if err := os.WriteFile(file.Path, []byte("whoami"), 0600); err != nil {
		t.Fatal(err)
	}
	a.Update(editedMsg{owner: c, Kind: "run", Language: "sh", File: file})
	if a.editing || a.proposal != nil || len(a.Session.Messages) != 0 {
		t.Fatal("the edit landed in the conversation on screen")
	}
	jobs := a.jobs.Snapshot()
	if len(jobs) != 1 || jobs[0].Record.Command != "whoami" || jobs[0].Record.Session != c.Session.ID {
		t.Fatalf("the edited command did not run for the conversation that asked: %+v", jobs)
	}
	a.stopConversation(c, "done")
}

// TestStoppedConversationReportsAfterItsCommandHasEnded cancels the command and waits for it.
func TestStoppedConversationReportsAfterItsCommandHasEnded(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"sleep 30\",\"reason\":\"wait\"}\n```" })
	c := asking(t, a, "scout")
	a.runCommand("pending")
	choose(t, c.popup, "run")
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	running := func() int {
		n := 0
		for _, job := range a.jobs.Snapshot() {
			if job.Record.Session == c.Session.ID && job.Record.Finished.IsZero() {
				n++
			}
		}
		return n
	}
	pump(t, a, "the command", func() bool { return running() == 1 })

	a.stopConversation(c, "")
	if a.Update(tick(time.Now())); running() == 1 && reports[c] != nil {
		t.Fatal("the stop was reported while the command was still running")
	}
	if report := ended(t, a, c); report.Reason != "stopped" || running() != 0 {
		t.Fatalf("the conversation reported before its command ended: %+v", report)
	}
}

// TestConversationWaitsForACommandThatEndedAfterTheLastDrain delivers its output before the conversation reports.
func TestConversationWaitsForACommandThatEndedAfterTheLastDrain(t *testing.T) {
	for _, reason := range []string{"replied", "stopped"} {
		t.Run(reason, func(t *testing.T) {
			a := fixture(t)
			var asked atomic.Bool
			replies(a, func(string) string {
				if asked.Swap(true) {
					return "the output was read"
				}
				return "```wraith-run\n{\"command\":\"printf evidence\",\"reason\":\"look\"}\n```"
			})

			c := asking(t, a, "scout")
			a.runCommand("pending")
			choose(t, c.popup, "run")
			a.Update(tea.KeyMsg{Type: tea.KeyEnter})
			jobs := a.jobs.Snapshot()
			if len(jobs) != 1 {
				t.Fatalf("the approved command did not start: %d jobs", len(jobs))
			}
			id := jobs[0].Record.ID

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := finished(ctx, a, id); err != nil {
				t.Fatal(err)
			}
			a.jobs.Close()
			<-a.jobs.Updates

			if reason == "stopped" {
				a.stopConversation(c, "")
			}
			a.Update(tick(time.Now()))
			if reports[c] != nil {
				t.Fatalf("the conversation reported before its command was collected: %+v", reports[c])
			}

			a.jobs.Updates <- struct{}{}
			report := ended(t, a, c)
			if report.Reason != reason || !slices.Contains(c.Session.DeliveredRuns, id) || reason == "replied" && report.Reply != "the output was read" {
				t.Fatalf("the command's output was not read: %+v, delivered %v", report, c.Session.DeliveredRuns)
			}
		})
	}
}

// TestARequestTheUserIsLookingAtIsNotTakenByANewTask keeps an approval on the screen when the assistant gives the
// agent that asked a new task: the task waits first in line and is read once the user has answered. a request that
// has no dialog yet is withdrawn, and the user is told why it stopped waiting.
func TestARequestTheUserIsLookingAtIsNotTakenByANewTask(t *testing.T) {
	a := fixture(t)
	var asked atomic.Bool
	var heard atomic.Value
	replies(a, func(prompt string) string {
		if asked.Swap(true) {
			heard.Store(prompt)
			return "done differently"
		}
		return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```"
	})
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	c := asking(t, a, "scout")
	quiet(a)
	a.Update(tick(time.Now()))
	if a.lent != c || c.popup == nil {
		t.Fatal("the dialog was not lent")
	}
	if _, err := a.sendConversation(c, "do it another way", true); err != nil {
		t.Fatal(err)
	}
	if a.lent != c || c.popup == nil || c.proposal == nil || !strings.Contains(a.View(), "APPROVAL REQUIRED") {
		t.Fatalf("a new task took the approval from the user: lent=%t %q", a.lent != nil, a.notice)
	}
	if len(c.queued) != 1 || c.queued[0] != "do it another way" {
		t.Fatalf("the new task is not first in line: %q", c.queued)
	}
	choose(t, c.popup, "cancel")
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if report := ended(t, a, c); report.Reply != "done differently" {
		t.Fatalf("the agent did not go on with the new task: %+v", report)
	}
	if prompt, _ := heard.Load().(string); !strings.Contains(prompt, "do it another way") {
		t.Fatalf("the agent never read the new task: %q", prompt)
	}

	asked.Store(false)
	held := asking(t, a, "second")
	if _, err := a.sendConversation(held, "do it another way", true); err != nil {
		t.Fatal(err)
	}
	if held.held != nil || held.proposal != nil || !strings.Contains(a.notice, "second was given a new task") {
		t.Fatalf("a request with no dialog yet stopped waiting without a word: %q", a.notice)
	}
	var kept []string
	for _, m := range held.Session.Messages {
		if m.Role == "notice" {
			kept = append(kept, m.Content)
		}
	}
	if !slices.Equal(kept, []string{withdrawn}) {
		t.Fatalf("the agent's conversation does not say once that the request was withdrawn: %q", kept)
	}
}
