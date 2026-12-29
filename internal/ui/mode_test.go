package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// TestDangerousModeRunsARequestWithoutAsking runs what the assistant asks for at once, even under live keys,
// and returns the result to the model; manual mode keeps the dialog.
func TestDangerousModeRunsARequestWithoutAsking(t *testing.T) {
	for _, mode := range []string{"manual", "dangerous"} {
		t.Run(mode, func(t *testing.T) {
			a := fixture(t)
			seen := requests(a)
			a.generation, a.agentStopped = session.ID(), false
			a.runCommand("/mode " + mode)
			a.Prompt.Set("half a thought")
			asks(a, "printf ran")
			if mode == "manual" {
				if a.held == nil || a.proposal == nil || len(a.jobs.Snapshot()) != 0 {
					t.Fatal("manual mode ran a request, or did not hold its dialog under live keys")
				}
				return
			}
			if a.popup != nil || a.held != nil || a.proposal != nil || len(a.jobs.Snapshot()) != 1 {
				t.Fatalf("dangerous mode asked, or did not start the command: popup=%v held=%v jobs=%d notice=%q", a.popup, a.held, len(a.jobs.Snapshot()), a.notice)
			}
			finishJobs(t, a)
			drain(t, a)
			if len(*seen) != 1 || !strings.Contains((*seen)[0], "output (1 line):\nran") || a.Prompt.String() != "half a thought" {
				t.Fatalf("the result did not reach the model, or the draft was disturbed: %v", *seen)
			}
			if said := a.chatRequest(a.Session, nil).Messages[0].Content; !strings.Contains(said, "150 commands and other tool calls made without asking the user") {
				t.Fatalf("the model is not told the limit in force:\n%s", said)
			}
		})
	}
}

// TestDangerousModeStillObeysACommandPolicy leaves the one check that is not the user's dialog in force.
func TestDangerousModeStillObeysACommandPolicy(t *testing.T) {
	a := pluginFixture(t, `wraith.hooks.add("before_command", function() return {decision="deny",reason="outside scope"} end)`)
	a.generation, a.agentStopped = session.ID(), false
	a.runCommand("/mode dangerous")
	a.busy = true
	check := a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-run\n{\"command\":\"printf blocked\",\"reason\":\"test\"}\n```"}}})
	if check == nil || a.policyCancel == nil {
		t.Fatalf("the policy was not consulted: %q", a.notice)
	}
	a.Update(check())
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if len(a.jobs.Snapshot()) != 0 || !strings.Contains(last.Content, "a command policy refused it (denied: outside scope)") {
		t.Fatalf("a refused command ran, or the model was not told: jobs=%d last=%q", len(a.jobs.Snapshot()), last.Content)
	}
}

// TestDangerousModeCallsAToolWithoutAsking treats a tool that normally asks like one that does not.
func TestDangerousModeCallsAToolWithoutAsking(t *testing.T) {
	a := pluginFixture(t, echoExtension)
	a.Config.Execution.Mode = "manual"
	a.runCommand("/mode dangerous")
	a.proposeExtension("inspect", []byte(`{"message":"original"}`))
	if a.popup != nil || a.proposal != nil || len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("the tool call asked, or did not start: popup=%v jobs=%d notice=%q", a.popup, len(a.jobs.Snapshot()), a.notice)
	}
}

// TestModeCommandSwitchesAndTheHeaderSaysWhichModeIsOn keeps one mode, visible in the header: blocks and manual
// are saved, dangerous is not and always drives the steps.
func TestModeCommandSwitchesAndTheHeaderSaysWhichModeIsOn(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 120, 30
	header := func() string { return ansi.Strip(strings.Split(a.View(), "\n")[0]) }
	saved := func() string {
		c, err := config.LoadDirectory(a.Paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		return c.Execution.Mode
	}
	if a.mode() != "manual" || a.protocol() != "agent" || !strings.Contains(header(), "MANUAL") {
		t.Fatalf("a workspace does not start in manual mode: %q", header())
	}
	a.runCommand("/mode blocks")
	if a.mode() != "blocks" || a.protocol() != "blocks" || saved() != "blocks" || !strings.Contains(header(), "BLOCKS") || !strings.Contains(a.notice, "mode: blocks") {
		t.Fatalf("blocks mode is not on, not shown or not saved: %q %q", header(), a.notice)
	}
	a.runCommand("/mode dangerous")
	if a.mode() != "dangerous" || a.protocol() != "agent" || saved() != "blocks" || !strings.Contains(header(), "DANGEROUS") || !strings.Contains(a.notice, "without asking") {
		t.Fatalf("dangerous mode is not on, not shown, or reached the configuration: %q %q", header(), a.notice)
	}
	a.runCommand("/mode")
	if !strings.Contains(a.notice, "mode: dangerous") {
		t.Fatalf("the mode is not reported: %q", a.notice)
	}
	a.runCommand("/mode auto")
	if a.mode() != "auto" || a.dangerous || a.protocol() != "agent" || saved() != "auto" || !strings.Contains(header(), "AUTO") || !strings.Contains(a.notice, "mode: auto") {
		t.Fatalf("auto mode is not on, not shown or not saved: %q %q", header(), a.notice)
	}
	a.runCommand("/mode dangerous")
	a.runCommand("/mode sometimes")
	if a.mode() != "dangerous" || !strings.Contains(a.notice, "usage: /mode") {
		t.Fatalf("an unknown mode changed the mode: %q", a.notice)
	}
	a.runCommand("/mode manual")
	if a.mode() != "manual" || saved() != "manual" || !strings.Contains(header(), "MANUAL") {
		t.Fatalf("manual mode did not come back or was not saved: %q", header())
	}
}
