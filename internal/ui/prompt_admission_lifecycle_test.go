package ui

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestFinalPromptBudgetKeepsAcceptedWordsSeparateFromNewInput(t *testing.T) {
	for _, offscreen := range []bool{false, true} {
		t.Run(map[bool]string{false: "shown", true: "offscreen"}[offscreen], func(t *testing.T) {
			a := fixture(t)
			seen := modelCalls(a, func(string) string { return "done" })
			owner := a.conversation
			a.Prompt.Set("accepted replacement")
			result := a.submit()()
			if offscreen {
				child := begin(t, a, conversationSpec{Prompt: "child work", Label: "scout"})
				a.watch(child.Session.ID)
			}
			a.Prompt.Set("newer unsent draft")
			a.Config = a.Config.WithModelContext(owner.Session.Model, 128)
			a.Update(result)
			if owner.admission == nil || !owner.admission.failed || owner.admission.directAt != 0 || !slices.Equal(owner.queued, []string{"accepted replacement"}) || len(owner.Session.Messages) != 0 || a.Prompt.String() != "newer unsent draft" || owner.pendingPrompt != "" || owner.compacting || len(seen) != 0 {
				t.Fatal("final overflow merged unsent input, changed ownership or started compaction")
			}
			a.Config = a.Config.WithModelContext(owner.Session.Model, 1<<17)
			a.watch(owner.Session.ID)
			a.runCommand("retry")
			admitted(t, a, owner)
			if owner.Session.Messages[0].Content != "accepted replacement" || a.Prompt.String() != "newer unsent draft" {
				t.Fatal("retry lost accepted words or consumed newer input")
			}
		})
	}
}

func TestPromptHistorySlotRetainsCancelledOwnerUntilItsResult(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	root := a.conversation
	a.Prompt.Set("root preparation")
	result := a.submit()()
	read := a.historyWork
	child := begin(t, a, conversationSpec{Prompt: "child first", Label: "scout"})
	a.watch(child.Session.ID)
	a.Prompt.Set("child second")
	a.submit()
	if a.historyWork != read || child.admission == nil || len(child.queued) != 2 {
		t.Fatal("a second owner displaced the active reader or lost its words")
	}
	a.watch(root.Session.ID)
	a.interrupt()
	a.restoreQueued()
	if a.historyWork != read || root.admission != nil || a.Prompt.String() != "root preparation" {
		t.Fatal("cancel released the reader before its result")
	}
	if err := a.Store.SaveFileHistory(session.FileHistory{Version: 1, Root: root.Session.ID, Low: 5, Next: 5}); err != nil {
		t.Fatal(err)
	}
	a.Update(result)
	if a.historyWork == nil || a.historyWork.owner != child || a.historyWork.root != root.Session.ID {
		t.Fatal("the next owner did not acquire a fresh read of its fixed root")
	}
	childResult := a.listen()()
	a.Update(result)
	if a.historyWork == nil || a.historyWork.owner != child {
		t.Fatal("duplicate stale result displaced another owner's reader")
	}
	a.Update(childResult)
	ended(t, a, child)
	for _, m := range child.Session.Messages {
		if m.Role == "user" && !m.Notice() && (m.Checkpoint == nil || m.Checkpoint.Root != root.Session.ID || m.Checkpoint.Boundary != 5) {
			t.Fatalf("child checkpoint did not use its fresh root boundary: %+v", m)
		}
	}
	if !slices.Equal(users(child.Session), []string{"child first", "child second"}) || len(root.Session.Messages) != 0 || a.Prompt.String() != "root preparation" || len(seen) != 1 {
		t.Fatal("child admission consumed root input or duplicated a request")
	}
}

func TestCloseJoinsPromptReaderWithoutRunningReturnedCommand(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(map[bool]string{false: "eager", true: "result ready"}[ready], func(t *testing.T) {
			a := fixture(t)
			a.Prompt.Set("never admitted")
			cmd := a.submit()
			if cmd == nil || a.historyWork == nil {
				t.Fatal("submission did not eagerly start a reader")
			}
			phase := a.historyWork.phase
			var notification tea.Msg
			if ready {
				select {
				case notification = <-a.events:
				case <-time.After(3 * time.Second):
					t.Fatal("prompt result did not arrive without its UI command")
				}
				if _, ok := notification.(historyReadyMsg); !ok || len(phase.result) != 1 {
					t.Fatal("worker did not retain the result behind its notification")
				}
			}
			closed := make(chan struct{})
			go func() {
				a.Close()
				close(closed)
			}()
			select {
			case <-closed:
			case <-time.After(3 * time.Second):
				t.Fatal("close waited for an unexecuted UI reader command")
			}
			if a.historyWork != nil || len(phase.result) != 0 {
				t.Fatal("close left the joined worker result allocated")
			}
			a.Update(notification)
			a.Update(cmd())
			if len(a.Session.Messages) != 0 || a.busy {
				t.Fatal("a result published after close")
			}
		})
	}
}

func TestFailedPromptPublicationReleasesHistoryForAnotherOwner(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	first := begin(t, a, conversationSpec{Prompt: "accepted first", Label: "first"})
	result := a.listen()()
	if err := a.Store.Save(first.Session); err != nil {
		t.Fatal(err)
	}
	restore := blockDraftSave(t, a, first.Session.ID)
	defer restore()
	second := begin(t, a, conversationSpec{Prompt: "accepted second", Label: "second"})
	a.Update(result)
	if first.admission == nil || !first.admission.failed || a.historyWork == nil || a.historyWork.owner != second {
		t.Fatal("ordinary prompt failure held the global operation slot")
	}
	phase := a.historyWork.phase
	a.Update(result)
	if a.historyWork == nil || a.historyWork.phase != phase {
		t.Fatal("duplicate notification consumed another owner's phase")
	}
	ended(t, a, second)
	if len(seen) != 1 || !slices.Equal(users(second.Session), []string{"accepted second"}) || !slices.Equal(first.queued, []string{"accepted first"}) {
		t.Fatal("failed prompt lost words or blocked another owner's admission")
	}
}

func TestPromptHistoryCannotPublishIntoReplacedStore(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "unexpected" })
	a.Prompt.Set("accepted words")
	result := a.submit()()
	a.Store.Root = t.TempDir()
	a.Update(result)
	if a.historyWork != nil || a.admission == nil || !a.admission.failed || !slices.Equal(a.queued, []string{"accepted words"}) || len(a.Session.Messages) != 0 || a.Session.FileHistory != "" || len(seen) != 0 {
		t.Fatal("old history result published into the replacement store or lost accepted words")
	}
	if _, err := a.Store.Load(a.Session.ID); !os.IsNotExist(err) {
		t.Fatalf("replacement store received the accepted session: %v", err)
	}
	if _, err := a.Store.FileHistory(a.Session.ID); !os.IsNotExist(err) {
		t.Fatalf("replacement store received a history reference: %v", err)
	}
}

func TestPromptPreparationHoldsPolicyAndDangerousCommands(t *testing.T) {
	for _, policy := range []bool{false, true} {
		t.Run(map[bool]string{false: "dangerous", true: "policy"}[policy], func(t *testing.T) {
			source := ""
			if policy {
				source = `wraith.hooks.add("before_command", function(ctx) return {command=ctx.command} end)`
			}
			a := pluginFixture(t, source)
			seen := modelCalls(a, func(string) string { return "done" })
			a.generation, a.agentStopped = session.ID(), false
			var result tea.Msg
			if policy {
				a.busy = true
				checked := a.receive(streamMsg{Final: true, Chunk: said("```wraith-run\n{\"command\":\"printf forbidden\",\"reason\":\"test\"}\n```")})
				a.Update(checked())
				result = a.runApproved()()
			} else {
				a.Prompt.Set("keep the request held")
				asks(a, "printf forbidden")
				a.dangerous = true
			}
			a.Prompt.Set("replace command")
			history := a.submit()()
			before := len(a.Session.Messages)
			if policy {
				a.Update(result)
			} else {
				quiet(a)
				a.Update(tick(time.Now()))
				if a.held == nil {
					t.Fatal("automatic opening discarded the held command")
				}
				a.openHeld(true)
			}
			if a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil || a.proposal.Resolved != "printf forbidden" || a.proposal.launch.ID == "" || len(a.jobs.Snapshot()) != 0 || len(a.Session.Messages) != before || len(seen) != 0 {
				t.Fatal("old command ran, disappeared or was reported as a failed launch")
			}
			a.Update(history)
			drain(t, a)
			if a.popup != nil || a.proposal != nil || len(a.jobs.Snapshot()) != 0 || len(seen) != 1 {
				t.Fatal("replacement retained obsolete command UI or did not run once")
			}
		})
	}
}

func TestDirectPromptSupersedesQueuedPreparationWithAFreshRead(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	a.generation = session.ID()
	generation := a.generation
	a.busy = true
	queue(t, a, "queued first")
	a.busy = false
	a.syncJobs()
	result := a.listen()()
	old := a.historyWork
	a.Prompt.Set("direct second")
	asks(a, "printf forbidden")
	a.submit()
	if a.admission == old.intent || a.admission.directAt != 1 || a.historyWork != old || a.generation != generation {
		t.Fatal("direct submission reused a continuation or released its reader early")
	}
	a.Update(result)
	if len(a.Session.Messages) != 1 || a.historyWork == nil || a.historyWork == old || a.generation != generation {
		t.Fatal("superseded continuation published or prevented a fresh read")
	}
	admitted(t, a, a.conversation)
	drain(t, a)
	if !slices.Equal(users(a.Session), []string{"queued first", "direct second"}) || a.generation == generation || len(seen) != 1 {
		t.Fatal("fresh direct admission lost order or duplicated the batch")
	}
	if len(a.Session.Messages) != 5 || a.Session.Messages[1].Content != "queued first" || !a.Session.Messages[2].Notice() || !strings.Contains(a.Session.Messages[2].Content, "last request was not run") || a.Session.Messages[3].Content != "direct second" || len(a.jobs.Snapshot()) != 0 {
		t.Fatal("withdrawal did not stay between older queued words and the replacing prompt")
	}
}

func TestPromptReadinessLossReleasesSlotAndRequiresAFreshRead(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	a.Session.Messages = []session.Message{{Role: "user", Content: "earlier prompt"}}
	a.width, a.height = 100, 30
	a.Prompt.Set("accepted later")
	result := a.submit()()
	a.focus = "chat"
	a.key(key("v"))
	if a.visualMode == "" {
		t.Fatal("fixture did not enter conversation selection")
	}
	a.Update(result)
	if a.historyWork != nil || a.admission == nil || len(a.Session.Messages) != 1 || len(seen) != 0 {
		t.Fatal("selection allowed publication or retained the reader slot")
	}
	if err := a.Store.SaveFileHistory(session.FileHistory{Version: 1, Root: a.Session.ID, Low: 7, Next: 7}); err != nil {
		t.Fatal(err)
	}
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	a.syncJobs()
	admitted(t, a, a.conversation)
	drain(t, a)
	if checkpoint := a.Session.Messages[1].Checkpoint; checkpoint == nil || checkpoint.Boundary != 7 || len(seen) != 1 {
		t.Fatal("resumed admission reused its discarded read")
	}
}

func TestPromptResultCannotPublishAfterClose(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "must not run" })
	a.Prompt.Set("never sent")
	result := a.submit()()
	a.Close()
	a.Update(result)
	if a.historyWork != nil || len(a.Session.Messages) != 0 || len(seen) != 0 {
		t.Fatal("retained real result published after close")
	}
}

func TestPromptHistoryResultCannotPublishIntoResumedOwnerWithSameID(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	old := begin(t, a, conversationSpec{Prompt: "old unsent task", Label: "scout"})
	result := a.listen()()
	a.stopConversation(old, "stop before admission")
	ended(t, a, old)
	resumed := begin(t, a, conversationSpec{Resume: old.Session.ID, Prompt: "new task"})
	if resumed == old || resumed.Session.ID != old.Session.ID || a.historyWork == nil || a.historyWork.owner != old {
		t.Fatal("fixture did not resume a distinct owner while the old read remained")
	}
	a.Update(result)
	if len(resumed.Session.Messages) != 0 || a.historyWork == nil || a.historyWork.owner != resumed {
		t.Fatal("old owner's result published into the resumed conversation")
	}
	ended(t, a, resumed)
	if !slices.Equal(users(resumed.Session), []string{"new task"}) || resumed.Session.Draft != "old unsent task" || len(seen) != 1 {
		t.Fatal("resumed admission lost saved input or duplicated the old task")
	}
}
