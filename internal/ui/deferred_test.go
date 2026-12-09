package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// answering puts a conversation in the middle of a reply and reports whether that reply was told to stop.
func answering(t *testing.T) (*App, *bool) {
	t.Helper()
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{{Role: "user", Content: "look around"}}
	stopped := false
	a.generation, a.agentStopped = session.ID(), false
	a.busy, a.cancel = true, func() { stopped = true }
	a.partial = session.Message{Role: "assistant", Content: "looking"}
	return a, &stopped
}

// finish delivers the end of the reply a conversation was in the middle of.
func finish(a *App, content string, err error) {
	a.Update(streamMsg{Serial: a.streamSerial, Final: true, Err: err, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}})
}

// TestCommandsAreTakenWhileTheAssistantAnswers runs what only concerns the user at once, and takes a change to
// what the model is or reads to apply it when the reply is finished.
func TestCommandsAreTakenWhileTheAssistantAnswers(t *testing.T) {
	a, stopped := answering(t)
	shows := a.showThinking
	a.runCommand("theme nord")
	a.runCommand(fmt.Sprintf("set appearance.thinking %t", !shows))
	if a.Config.Theme != "nord" || a.showThinking == shows || len(a.deferred) != 0 {
		t.Fatalf("a command that only concerns the user waited: %q", a.notice)
	}

	temperature, predict := a.Config.Temperature, a.Config.Predict
	a.runCommand("set temperature 0.3")
	a.runCommand("set predict 512")
	a.runCommand("set temperature 0.4")
	if a.Config.Temperature != temperature || a.Config.Predict != predict || len(a.deferred) != 2 || !strings.Contains(a.notice, "applies when this response is finished") {
		t.Fatalf("a model setting changed under the reply being written, or was refused: %q", a.notice)
	}
	if text := shown(a); !strings.Contains(text, "◇ after this response · temperature = 0.4") || !strings.Contains(text, "◇ after this response · predict = 512") || strings.Contains(text, "0.3") {
		t.Fatalf("what waits for the reply is not listed:\n%s", text)
	}
	a.runCommand("compact")
	if len(a.deferred) != 3 || a.compacting || *stopped {
		t.Fatalf("a compaction did not wait for the reply: %q", a.notice)
	}

	a.deferred = a.deferred[:2]
	finish(a, "nothing here.", nil)
	if a.Config.Temperature != 0.4 || a.Config.Predict != 512 || len(a.deferred) != 0 {
		t.Fatalf("the settings were not applied when the reply finished: %v %d, %d waiting", a.Config.Temperature, a.Config.Predict, len(a.deferred))
	}
	if last := a.Session.Messages[len(a.Session.Messages)-1]; last.Content != "nothing here." || last.Interrupted || *stopped {
		t.Fatalf("the reply did not finish undisturbed: %+v", last)
	}
}

// TestModelChangedDuringAReplyIsUsedForTheRestOfTheTurn switches the model once the reply is finished, and lets a
// turn that goes on wait for the new model instead of ending.
func TestModelChangedDuringAReplyIsUsedForTheRestOfTheTurn(t *testing.T) {
	a, _ := answering(t)
	seen := modelCalls(a, func(string) string { return "done" })
	before := a.Session.Model
	a.runCommand("model another-model")
	if a.Session.Model != before || a.Config.Model == "another-model" || a.loading {
		t.Fatalf("the model changed under the reply being written: %q", a.notice)
	}
	finish(a, "first part.", nil)
	if a.Session.Model != "another-model" || a.Config.Model != "another-model" || !a.loading {
		t.Fatalf("the model was not changed when the reply finished: %s, loading %v: %q", a.Session.Model, a.loading, a.notice)
	}

	// the turn goes on while the new model loads: it waits, and continues by itself.
	if cmd := a.startChat(); cmd != nil || a.busy || a.modelWait == "" {
		t.Fatalf("a turn did not wait for the model: %q", a.notice)
	}
	a.Update(infoMsg{Serial: a.loadSerial, Model: "another-model"})
	if !a.busy || a.modelWait != "" || a.loading {
		t.Fatalf("the turn did not go on once the model was loaded: %q", a.notice)
	}
	select {
	case <-seen:
	case <-t.Context().Done():
		t.Fatal("no request was made to the new model")
	}
}

// TestCommandThatReplacesTheConversationStopsTheReplyFirst stops the answer under way, the way /cancel does, and
// runs the command as soon as the stop has taken effect.
func TestCommandThatReplacesTheConversationStopsTheReplyFirst(t *testing.T) {
	a, stopped := answering(t)
	before := a.Session.ID
	a.runCommand("clear")
	if !*stopped || a.Session.ID != before || len(a.deferred) != 1 || !strings.Contains(a.notice, "stopping the response") {
		t.Fatalf("the reply was not stopped first: stopped %v: %q", *stopped, a.notice)
	}
	finish(a, "", context.Canceled)
	if a.Session.ID == before || len(a.Session.Messages) != 0 || len(a.deferred) != 0 || a.busy {
		t.Fatalf("the new chat did not open once the reply had stopped: %q", a.notice)
	}
	saved, err := a.Store.Load(before)
	if err != nil || len(saved.Messages) != 2 || !saved.Messages[1].Interrupted {
		t.Fatalf("what the stopped reply had written was not kept: %+v %v", saved.Messages, err)
	}
}

// TestPrivateValueSetDuringAReplyAppliesAfterIt keeps the values a reply was asked for with until it is finished.
func TestPrivateValueSetDuringAReplyAppliesAfterIt(t *testing.T) {
	a, _ := answering(t)
	a.Prompt.Set("TARGET=first.example")
	a.submit()
	if a.Variables.Redact("first.example") != "first.example" || len(a.deferred) != 1 || strings.Contains(a.notice, "first.example") || strings.Contains(shown(a), "first.example") {
		t.Fatalf("a private value changed under the reply, or was shown: %q", a.notice)
	}
	finish(a, "done.", nil)
	if a.Variables.Redact("first.example") != "wraith::TARGET" || len(a.deferred) != 0 {
		t.Fatalf("the private value was not set when the reply finished: %q", a.notice)
	}
}

// TestModeThatChangesTheRequestFormatWaitsAndApprovalModesDoNot changes who approves at once, and waits with a
// mode under which the assistant asks differently.
func TestModeThatChangesTheRequestFormatWaitsAndApprovalModesDoNot(t *testing.T) {
	a, _ := answering(t)
	a.Config.Execution.Mode = "manual"
	a.runCommand("mode dangerous")
	if a.mode() != "dangerous" || len(a.deferred) != 0 {
		t.Fatalf("a change of who approves waited: %q", a.notice)
	}
	a.runCommand("mode blocks")
	if a.mode() != "dangerous" || len(a.deferred) != 1 {
		t.Fatalf("the request format changed under the reply being written: %q", a.notice)
	}
	finish(a, "done.", nil)
	if a.mode() != "blocks" || len(a.deferred) != 0 {
		t.Fatalf("the mode was not changed when the reply finished: %s: %q", a.mode(), a.notice)
	}
}

// TestModelPickedFromTheListDuringAReplyIsTakenForTheNextRequest opens the picker over a reply being written
// and takes the choice for when the reply is finished.
func TestModelPickedFromTheListDuringAReplyIsTakenForTheNextRequest(t *testing.T) {
	a, stopped := answering(t)
	before := a.Session.Model
	a.popup = &menu{Kind: "models-loading"}
	a.Update(modelsMsg{Serial: a.catalogSerial, Models: []ollama.Model{{Name: "another-model"}}})
	if a.popup == nil || a.popup.Kind != "models" {
		t.Fatalf("the model list did not open over a reply: %q", a.notice)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.Session.Model != before || len(a.deferred) != 1 || *stopped {
		t.Fatalf("the choice was not taken for later: %s: %q", a.Session.Model, a.notice)
	}
	finish(a, "done.", nil)
	if a.Session.Model != "another-model" {
		t.Fatalf("the chosen model was not used once the reply finished: %q", a.notice)
	}
}

// TestCompactionAskedForDuringAReplyStartsAfterIt keeps a compaction from running ahead of the reply it waits
// for, and starts it once the reply is stored.
func TestCompactionAskedForDuringAReplyStartsAfterIt(t *testing.T) {
	a, stopped := answering(t)
	modelCalls(a, func(string) string { return "summary" })
	a.runCommand("compact")
	if a.compacting || *stopped || len(a.deferred) != 1 {
		t.Fatalf("the compaction did not wait: %q", a.notice)
	}
	finish(a, "nothing here.", nil)
	if !a.compacting || len(a.deferred) != 0 {
		t.Fatalf("the compaction did not start once the reply was finished: %q", a.notice)
	}
	if last := a.Session.Messages[len(a.Session.Messages)-1]; last.Content != "nothing here." {
		t.Fatalf("the reply was not stored before the compaction: %+v", last)
	}
}

// TestTheUsersOwnBlockAndTheEditorWaitForTheReply takes a block the user runs and the editor they ask for while a
// reply is written, and starts both once the reply is finished.
func TestTheUsersOwnBlockAndTheEditorWaitForTheReply(t *testing.T) {
	a, stopped := answering(t)
	a.selectedBlock = editor.Block{Language: "sh", Text: "printf ready"}
	a.blockAction("run")
	a.edit("prompt", "", "", -1)
	if a.proposal != nil || a.editing || len(a.deferred) != 2 || len(a.jobs.Snapshot()) != 0 || *stopped {
		t.Fatalf("the block or the editor did not wait for the reply: %q", a.notice)
	}
	if text := shown(a); !strings.Contains(text, "◇ after this response · your block") || !strings.Contains(text, "◇ after this response · the editor") {
		t.Fatalf("what waits for the reply is not listed:\n%s", text)
	}

	finish(a, "nothing to run.", nil)
	jobs := a.jobs.Snapshot()
	if len(jobs) != 1 || !strings.Contains(jobs[0].Record.Command, "printf ready") || !a.editing || len(a.deferred) != 0 {
		t.Fatalf("the block and the editor did not follow the reply: %d jobs, editing %v, %d waiting: %q", len(jobs), a.editing, len(a.deferred), a.notice)
	}
}
