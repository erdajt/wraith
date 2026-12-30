package ui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/session"
)

// namesKey finds a key or a command the screen tells the user to use.
var namesKey = regexp.MustCompile(`(ctrl|alt|shift)\+\w|\besc\b|\benter\b|j/k|/help|/jobs|/retry|/pending|/blocks|/history|: commands`)

// TestTipsOffNameNoKeyAnywhere draws the screens a user passes through with the tips setting off and finds no key
// or command named on any of them; with it on they are there.
func TestTipsOffNameNoKeyAnywhere(t *testing.T) {
	for _, tips := range []bool{false, true} {
		a := askingApp(t)
		a.Config.Tips = tips
		a.notice = opening(a.Config)
		a.width, a.height = 110, 34
		screens := map[string]string{}
		look := func(name string) { screens[name] = ansi.Strip(a.View()) }
		look("a new conversation")

		a.Session.Messages = []session.Message{
			{Role: "user", Content: "list it"},
			{Role: "assistant", Thinking: "the user wants a listing", Thought: 2000, Content: "run this:\n\n```sh\nls -la\n```"},
		}
		a.notice = "the provider refused the request · /retry"
		look("a reply with a block and a failed request")

		a.busy, a.phase, a.notice = true, "responding", "command running · 0123 · /jobs shows live output"
		look("a reply being written")
		a.busy = false

		a.runCommand("/settings")
		look("the settings")
		a.popup = nil
		a.runCommand("/history")
		look("the history")
		a.popup = nil

		quiet(a)
		asksAbout(t, a, "alpha")
		look("a question")
		picks(t, a, a.conversation, "reject")
		plays(t, a, nil, "the answer", func() bool { return a.taken() == nil })
		a.runOwn("sleep 30", "block")
		drain(t, a)
		a.runCommand("/history " + a.activeRun.ID)
		look("a command's output")
		a.cancelJob(a.activeRun.ID)
		finishJobs(t, a)
		a.popup = nil

		if block := screens["a reply with a block and a failed request"]; !strings.Contains(block, "ls -la") || !strings.Contains(block, "thought for 2s") || strings.Contains(block, "/blocks") != tips {
			t.Errorf("tips %v: the reply is not drawn with its block and its thinking row, or names /blocks:\n%s", tips, block)
		}
		if output := screens["a command's output"]; !strings.Contains(output, "command output") {
			t.Errorf("tips %v: the command's output is not on screen:\n%s", tips, output)
		}
		for name, screen := range screens {
			if found := namesKey.FindString(screen); (found != "") != tips {
				t.Errorf("tips %v, %s: key or command named %q:\n%s", tips, name, found, screen)
			}
		}
	}
}

// TestNoticesKeepWhatHappenedWithoutTheKeys drops only the parts of a notice that say what to press.
func TestNoticesKeepWhatHappenedWithoutTheKeys(t *testing.T) {
	for notice, kept := range map[string]string{
		"cli attempted native tools; use wraith command requests instead · /retry": "cli attempted native tools; use wraith command requests instead",
		"command running · 0123 · /jobs shows live output":                         "command running · 0123",
		"shell active · ctrl+g returns focus · shift+pgup scrolls":                 "shell active",
		"prompt queued · sent with the next model call · press ctrl+c to edit it":  "prompt queued · sent with the next model call",
		"compacted · original context archived · pins and prior facts retained":    "compacted · original context archived · pins and prior facts retained",
		"press ctrl+c again to quit":                                               "press ctrl+c again to quit",
		"12.5 tokens/s · 300 output tokens":                                        "12.5 tokens/s · 300 output tokens",
	} {
		if got := untipped(notice); got != kept {
			t.Errorf("%q became %q, not %q", notice, got, kept)
		}
	}
}
