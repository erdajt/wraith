package ui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/variables"
)

const echoExtension = `wraith.tools.register("inspect",{
 description="inspect supplied text",parameters={type="object",additionalProperties=false,required={"message"},properties={message={type="string"}}},
 run=function(ctx)
  local id=ctx.invocation.id
  assert(ctx.data.job_id and ctx.data.directory)
  wraith.invocation.emit(id,{progress="working"})
  wraith.schedule(function() wraith.invocation.finish(id,{message=ctx.data.arguments.message}) end)
 end
})`

func TestInvalidatedRequestEditorRestoresItsExactApproval(t *testing.T) {
	for _, kind := range []string{"run", "extension-tool"} {
		t.Run(kind, func(t *testing.T) {
			a := pluginFixture(t, echoExtension)
			a.Config.Execution.Mode = "manual"
			text := "printf edited"
			if kind == "run" {
				a.approve(proposal{Command: "printf original", Source: "block"})
			} else {
				requestsTool(a, "inspect", `{"message":"original"}`)
				text = `{"message":"edited"}`
			}
			parent, proposal := a.popup, a.proposal
			if parent == nil || proposal == nil {
				t.Fatal("request did not ask for approval")
			}
			choose(t, parent, "edit")
			a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
			file := a.editorFile
			if file == nil || a.popup != nil {
				t.Fatal("approval did not hand control to its editor")
			}
			if err := os.WriteFile(file.Path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			a.Config.Execution.Mode = "auto"
			a.Update(editedMsg{owner: a.conversation, Kind: kind, File: file})
			if a.popup != parent || a.proposal != proposal || len(a.jobs.Snapshot()) != 0 || a.editing {
				t.Fatal("invalid editor orphaned or executed its original request")
			}
			if data, err := os.ReadFile(file.Path); err != nil || string(data) != text {
				t.Fatal("invalid request edit lost its recovery text")
			}
		})
	}
}

func TestExtensionApprovalRunsOnceInBackgroundWithPrivateOutputControl(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(map[bool]string{false: "shared", true: "hidden"}[hidden], func(t *testing.T) {
			a := pluginFixture(t, echoExtension)
			a.Config.Execution.Mode = "manual"
			a.Prompt.Set("draft stays available")
			requestsTool(a, "inspect", `{"message":"original"}`)
			a.openHeld(true)
			if a.proposal == nil || a.popup == nil || len(a.jobs.Snapshot()) != 0 {
				t.Fatal("tool skipped approval")
			}
			a.proposal.HideOutput = hidden
			if a.approvalAction("edit") == nil || a.editorFile == nil {
				t.Fatal("tool editor did not open")
			}
			file := a.editorFile
			if err := os.WriteFile(file.Path, []byte(`{"message":"edited"}`), 0600); err != nil {
				t.Fatal(err)
			}
			a.finishEdit(editedMsg{Kind: "extension-tool", File: file})
			if a.proposal != nil || a.busy || a.Prompt.String() != "draft stays available" {
				t.Fatal("tool blocked input or requested a second approval")
			}
			id := a.jobs.Snapshot()[0].Record.ID
			err := runTransport(t, a, func() error {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				for {
					for _, job := range a.jobs.Snapshot() {
						if !job.Record.Finished.IsZero() {
							return job.Err
						}
					}
					select {
					case <-a.jobs.Updates:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			record, err := a.history().Load(id)
			if err != nil || record.Status != "completed" || !strings.Contains(record.Output, `"message":"edited"`) || record.OutputHidden != hidden || record.ShareOutput == hidden {
				t.Fatalf("tool record: %+v, %v", record, err)
			}
			_, err = runner.ReadOutput(record, runner.Query{}, variables.Snapshot{})
			if (err != nil) != hidden {
				t.Fatalf("tool output permission: %v", err)
			}
			evidence := a.commandEvidence(record)
			if evidence.Hidden != hidden || hidden && evidence.Output != "" || evidence.Tool != "inspect" {
				t.Fatalf("tool evidence leaked: %+v", evidence)
			}
		})
	}
}

func TestExtensionDenialAndInvalidEditsCannotExecute(t *testing.T) {
	a := pluginFixture(t, echoExtension)
	a.Config.Execution.Mode = "manual"
	requestsTool(a, "inspect", `{"message":"original"}`)
	a.approvalAction("edit")
	file := a.editorFile
	if err := os.WriteFile(file.Path, []byte(`{"message":12}`), 0600); err != nil {
		t.Fatal(err)
	}
	a.finishEdit(editedMsg{Kind: "extension-tool", File: file})
	if len(a.jobs.Snapshot()) != 0 || a.proposal == nil {
		t.Fatal("invalid arguments executed or lost their approval")
	}
	a.approvalAction("cancel")
	if !a.agentStopped || a.proposal != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatal("denial did not stop the tool turn")
	}
}

func TestExtensionDefinitionReplacementRequiresAnotherApproval(t *testing.T) {
	a := askingApp(t, gatedTools, `
wraith.commands.create("replace",function()
 wraith.tools.register("work",{replace=true,description="changed",parameters={type="object"},run=function() error("must not execute") end})
end)
`)
	asksAbout(t, a, "alpha")
	first := a.taken().gating.invocation
	applyPluginEvents(t, a, a.callPlugin(a.pluginManifest.Commands[0].Callback, "", ""))
	if a.asking() != nil {
		picks(t, a, a.conversation, "run")
	}
	pump(t, a, "another question", func() bool { return a.asking() != nil && a.taken().gating.invocation != first })
	if len(a.jobs.Snapshot()) != 0 {
		t.Fatal("the replacement ran with what was allowed for the tool before it")
	}
}

// TestToolThatAsksNoApprovalStartsAtOnce runs a tool registered with approval "none" without a dialog,
// while the same tool registered without it still asks. blocks mode runs such a tool as manual mode does.
func TestToolThatAsksNoApprovalStartsAtOnce(t *testing.T) {
	for _, mode := range []string{"manual", "blocks"} {
		for policy, asks := range map[string]bool{`approval="none",`: false, ``: true} {
			a := pluginFixture(t, strings.Replace(echoExtension, `description=`, policy+`description=`, 1))
			a.Config.Execution.Mode = mode
			a.Prompt.Set("draft stays available")
			requestsTool(a, "inspect", `{"message":"original"}`)
			a.openHeld(true)
			if started := len(a.jobs.Snapshot()) == 1; started == asks || (a.proposal != nil) != asks || (a.popup != nil) != asks || unasked(a, "inspect") == asks {
				t.Fatalf("%s mode, approval %q: started=%t proposal=%t popup=%t", mode, policy, started, a.proposal != nil, a.popup != nil)
			}
			if a.Prompt.String() != "draft stays available" {
				t.Fatal("starting a tool took the draft")
			}
		}
	}
}
