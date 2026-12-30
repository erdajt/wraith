package ui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/variables"
)

func TestExtensionArgumentsPreserveJSONStructureAcrossPrivateExpansion(t *testing.T) {
	schema, err := modeltool.Compile([]byte(`{"type":"object"}`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "quote\"\nline"}}, nil)
	data, err := resolveToolArguments([]byte(`{"items":["wraith::TARGET",null,{},[]],"number":9007199254740991}`), snapshot, schema, plugin.ToolDefinition{})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Items  []json.RawMessage `json:"items"`
		Number json.Number       `json:"number"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	var value string
	if err = json.Unmarshal(result.Items[0], &value); err != nil || value != "quote\"\nline" || string(result.Items[1]) != "null" || string(result.Items[2]) != "{}" || string(result.Items[3]) != "[]" || result.Number.String() != "9007199254740991" {
		t.Fatalf("argument structure changed: %s, %v", data, err)
	}
	for _, invalid := range []string{`{"wraith::TARGET":"value"}`, `{"value":"wraith::UNKNOWN"}`, `{"value":1,"value":2}`} {
		if _, err = resolveToolArguments([]byte(invalid), snapshot, schema, plugin.ToolDefinition{}); err == nil {
			t.Fatalf("invalid argument accepted: %s", invalid)
		}
	}
	// a tool that takes free text keeps a reference nobody set as it is written, and still resolves the ones set.
	data, err = resolveToolArguments([]byte(`{"value":"wraith::UNKNOWN at wraith::TARGET"}`), snapshot, schema, plugin.ToolDefinition{FreeText: true})
	if err != nil || string(data) != `{"value":"wraith::UNKNOWN at quote\"\nline"}` {
		t.Fatalf("free text: %s, %v", data, err)
	}
}

func TestExtensionApprovalKeepsItsPrivateSnapshotAndRejectsStaleTurns(t *testing.T) {
	a := pluginFixture(t, echoExtension)
	a.Config.Execution.Mode = "manual"
	a.environmentCommand("set TARGET=first.example", false)
	a.popup = nil
	requestsTool(a, "inspect", `{"message":"wraith::TARGET"}`)
	if a.proposal == nil {
		t.Fatal(a.notice)
	}
	p := *a.proposal
	a.environmentCommand("set TARGET=second.example", false)
	if !strings.Contains(string(p.Extension.Arguments), "first.example") || strings.Contains(string(p.Extension.Arguments), "second.example") {
		t.Fatal("approval arguments followed a later private variable change")
	}
	a.approvalAction("run")
	a.openHeld(true)
	if len(a.jobs.Snapshot()) != 0 || a.proposal == nil || !strings.Contains(string(a.proposal.Extension.Arguments), "second.example") {
		t.Fatalf("a call ran with values that changed after it was asked about, or did not ask again: %q", a.notice)
	}

	a.dropCalls()
	a.generation, p.call, p.settle = "later-turn", nil, nil
	a.runExtension(p)
	if len(a.jobs.Snapshot()) != 0 || a.proposal != nil {
		t.Fatal("old approval executed in another turn")
	}
}

func TestExtensionRemovedDefinitionExpiresApproval(t *testing.T) {
	a := askingApp(t, gatedTools, `wraith.commands.create("remove",function() wraith.tools.unregister("work") end)
`)
	id := asksAbout(t, a, "alpha")
	applyPluginEvents(t, a, a.callPlugin(a.pluginManifest.Commands[0].Callback, "", ""))
	if a.asking() != nil {
		picks(t, a, a.conversation, "run")
	}
	pump(t, a, "the refusal", func() bool { return len(answersTo(a.Session, id)) == 1 })
	if told := answersTo(a.Session, id)[0].Content; a.taken() != nil || a.popup != nil || len(a.jobs.Snapshot()) != 0 || !strings.Contains(told, "no tool named work is available") {
		t.Fatalf("a removed tool ran or was not named: %s · %s", told, a.notice)
	}
}
