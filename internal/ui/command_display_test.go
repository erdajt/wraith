package ui

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestCommandRequestKeepsReasonAcrossChatApprovalAndBlocks(t *testing.T) {
	a := fixture(t)
	a.Config.Clipboard = nil
	content := `wraith-run {"command":"printf evidence","reason":"check captured output"}`
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}})

	if a.proposal == nil || a.proposal.Reason != "check captured output" {
		t.Fatal("reason was discarded")
	}

	view := ansi.Strip(a.View())
	if strings.Contains(view, "wraith-run") || !strings.Contains(view, "reason: check captured output") {
		t.Fatal("approval lost reason or leaked wrapper")
	}

	a.popup = nil
	a.follow = false
	view = ansi.Strip(a.View())
	if strings.Contains(view, "wraith-run") || !strings.Contains(view, "reason: check captured output") {
		t.Fatal("chat lost reason or leaked wrapper")
	}

	a.selected = 0
	if found := a.suggested(); len(found) == 1 {
		a.actOnBlock(found[0].(map[string]any)["id"].(string), "view")
	}

	if a.selectedBlock.Language != "sh" || strings.TrimSpace(a.selectedBlock.Text) != "printf evidence" {
		t.Fatal("block selection exposed protocol")
	}

	a.yank()

	if strings.Contains(string(a.Prompt.Register), "wraith-run") {
		t.Fatal("copy exposed protocol")
	}

	if strings.Contains(Export(a.Session), "wraith-run") {
		t.Fatal("export exposed protocol")
	}
}

func TestPlaceholderRequestNeverOpensApproval(t *testing.T) {
	a := fixture(t)
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: `wraith-run {"command":"nmap <TARGET_IP_OR_HOST>","reason":"inspect supplied host"}`}}})

	if a.proposal != nil || a.popup != nil {
		t.Fatal("placeholder opened an execution request")
	}

	if _, _, err := editor.Stage(t.TempDir(), "sh", `wraith-run {"command":"printf x"}`); err == nil {
		t.Fatal("wrapper was accepted as a shell command")
	}
}

func TestSmallApprovalKeepsCommandAndSelectedActionVisible(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 50, 18
	a.approve(proposal{Command: "printf evidence", Reason: "inspect output"})

	for i := range a.popup.Items {
		a.popup.Index = i
		frame := a.menuFrame()
		view := ansi.Strip(strings.Join(frame, "\n"))
		if len(frame) > a.height || !strings.Contains(view, "printf evidence") || !strings.Contains(view, "reason: inspect output") || !strings.Contains(view, "› "+a.popup.Items[i].Label) {
			t.Fatalf("approval hid command, reason or action %d: %s", i, view)
		}
	}

	a.proposal.Resolved = strings.Repeat("long command argument ", 20)
	a.popup.Index = len(a.popup.Items) - 1
	view := ansi.Strip(strings.Join(a.menuFrame(), "\n"))
	if !strings.Contains(view, "› reject") || !strings.Contains(view, "view full command") {
		t.Fatal("long preview hid selected action or full preview access")
	}
}

// TestOnlySuggestedCommandsAreBlocks offers shell fences the assistant wrote, and leaves example output,
// other source and anything the user pasted as code to read.
func TestOnlySuggestedCommandsAreBlocks(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "what does this do?\n```sh\nrm -rf build\n```"},
		{Role: "assistant", Content: "the file holds:\n```\nhello\nhello\n```\nas json:\n```json\n{\"a\":1}\n```\nto list it:\n```sh\nls -la\n```\nor:\n```bash\nstat hi\n```"},
	}
	text := shown(a)
	for _, want := range []string{"╭─ sh\n│ rm -rf build", "╭─\n│ hello", "╭─ json\n", "╭─ sh · block 1 · /blocks\n│ ls -la", "╭─ bash · block 2 · /blocks\n│ stat hi"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the transcript lacks %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "/blocks") != 2 {
		t.Fatalf("something that is not a suggested command is offered as a block:\n%s", text)
	}

	listed := func() (rows []string, here int) {
		for _, entry := range a.suggested() {
			block := entry.(map[string]any)
			rows = append(rows, fmt.Sprintf("%v · %v · %v", block["number"], block["language"], block["first"]))
			if block["selected"] == true {
				here++
			}
		}
		return rows, here
	}
	a.selected = 1
	rows, here := listed()
	if strings.Join(rows, "|") != "1 · sh · ls -la|2 · bash · stat hi" || here != 2 {
		t.Fatalf("the suggested commands are not exactly the ones listed: %v, %d of the selected response", rows, here)
	}
	a.actOnBlock(a.suggested()[1].(map[string]any)["id"].(string), "view")
	if strings.TrimSpace(a.selectedBlock.Text) != "stat hi" {
		t.Fatalf("a listed block opened another fence: %q", a.selectedBlock.Text)
	}

	a.popup = nil
	a.Session.Messages[1].Content = "the file holds:\n```\nhello\n```"
	if rows, _ := listed(); len(rows) != 0 {
		t.Fatalf("example output was offered to run: %v", rows)
	}
	if a.actOnBlock("1:0", "run"); a.proposal != nil || a.notice != "that command is no longer in the conversation" {
		t.Fatalf("a fence that is not a suggestion was run by its id: %q", a.notice)
	}
}

// TestCommandTitleNamesTheStepInTheDialogAndOnItsRow carries the assistant's title for a command from the request
// to the approval, the job and the row that says how it ended.
func TestCommandTitleNamesTheStepInTheDialogAndOnItsRow(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 120, 40, "chat"
	a.Session.Messages = []session.Message{{Role: "user", Content: "check the file"}}
	a.generation, a.agentStopped = session.ID(), false
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(`{"done":true,"message":{"role":"assistant","content":"it holds hello."}}`), nil
	})
	content := "checking.\n\n```wraith-run\n{\"title\":\"verify the file\",\"command\":\"printf hello\",\"reason\":\"see what it holds\"}\n```\n"
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}})
	if a.proposal == nil || a.proposal.Title != "verify the file" || !strings.Contains(ansi.Strip(strings.Join(a.menuFrame(), "\n")), "COMMAND · verify the file") {
		t.Fatalf("the approval does not say what the step is for: %+v", a.proposal)
	}
	a.runApproved()
	finishJobs(t, a)
	drain(t, a)
	if text := shown(a); !strings.Contains(text, "checking.\n  ⎿ verify the file · printf hello · exit 0 · +1 line\n\nit holds hello.") {
		t.Fatalf("the row does not name the step by its title:\n%s", text)
	}
}
