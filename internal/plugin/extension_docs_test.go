package plugin

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestDocumentedExtensionSetupLoadsAsOneConfiguration loads every example and completes the documented deferred tool lifecycle.
func TestDocumentedExtensionSetupLoadsAsOneConfiguration(t *testing.T) {
	data, err := os.ReadFile("../../docs/lua/extensions.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)```lua\\n(.*?)\\n```").FindAllSubmatch(data, -1)
	if len(blocks) != 16 {
		t.Fatalf("expected sixteen runnable extension examples, found %d", len(blocks))
	}
	var source strings.Builder
	for _, block := range blocks {
		source.Write(block[1])
		source.WriteByte('\n')
	}
	source.WriteString(`wraith.tools.register("documented_deferred", {
	parameters = { type = "object" },
	run = hold_request,
})`)
	runtime := openTestRuntime(t, source.String())
	manifest := runtime.Manifest()
	if len(manifest.Providers) != 1 || len(manifest.Tools) != 6 || len(manifest.Hooks) != 1 || len(manifest.Gates) != 0 || len(manifest.Requests) != 1 || len(manifest.Instructions) != 1 {
		t.Fatalf("documentation omitted extension registrations: %+v", manifest)
	}
	if manifest.Config.Provider != "local_example" || manifest.Config.Model != "example-model" || manifest.Config.Providers["local_example"].Kind != "plugin" {
		t.Fatal("documented provider profile did not become active")
	}

	var binding InvocationBinding
	originalTool := false
	for _, tool := range manifest.Tools {
		originalTool = originalTool || tool.Name == "describe_workspace"
		if tool.Name == "documented_deferred" {
			binding = InvocationBinding{"tool", tool.Name, "run", tool.Owner, tool.Lease, tool.Callback, tool.Revision}
		}
	}
	if !originalTool || binding.Name != "documented_deferred" {
		t.Fatal("documentation lost its original tool or the deferred example adapter")
	}
	call, err := runtime.BeginInvocation(t.Context(), InvocationRequest{
		Binding: binding,
		Data:    json.RawMessage(`{"arguments":{},"job_id":"docs-job","directory":"/original"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(call.Close)
	var start InvocationStart
	select {
	case start = <-runtime.InvocationStarts():
	case <-time.After(3 * time.Second):
		t.Fatal("documented tool did not request dispatch")
	}
	birth := submitPublicInvocation(t, runtime, start, nil)
	decidePublicDeferred(t, runtime, birth, true)
	if birth.Invocation != call.ID || len(birth.Effects) != 1 || birth.Effects[0].Name != "schedule.callback" {
		t.Fatalf("documented tool did not retain and schedule its request: %+v", birth)
	}

	pending, err := runtime.Submit(birth.Effects[0].Argument, "", nil, runtime.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	shared := receiveResult(t, pending)
	if shared.Err != nil || shared.Invocation != "" || len(shared.Effects) != 1 || shared.Effects[0].Name != "resource.activate" || shared.Effects[0].Invocation != "" {
		t.Fatalf("documented shared timer retained original authority: %+v", shared)
	}
	if err := runtime.Activate([]string{shared.Effects[0].Argument}); err != nil {
		t.Fatal(err)
	}
	event := receiveResource(t, runtime)
	if event.ID != shared.Effects[0].Argument || !event.Final {
		t.Fatalf("documented timer did not deliver its completion: %+v", event)
	}
	pending, err = runtime.SubmitResource(event, nil, runtime.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	resume := receiveResult(t, pending)
	decidePublicDeferred(t, runtime, resume, true)
	if resume.Invocation != "" || len(resume.Effects) != 1 || resume.Effects[0].Name != "schedule.callback" {
		t.Fatalf("documented timer did not resume its held request: %+v", resume)
	}

	snapshot := map[string]any{"session": map[string]any{"directory": "/current"}}
	pending, err = runtime.Submit(resume.Effects[0].Argument, "", snapshot, runtime.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Invocation != call.ID || len(result.Effects) != 1 || result.Effects[0].Name != "invocation.reply" {
		t.Fatalf("documented continuation did not finish its original request: %+v", result)
	}
	if err := runtime.CommitInvocation(result.Effects[0].Data.(InvocationEffect)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	final, err := call.Next(ctx)
	if err != nil || !final.Final || final.Error != "" || string(final.Data) != `{"directory":"/current"}` || runtime.InvocationValid(call.ID) {
		t.Fatalf("documented deferred tool completion: %+v, %v", final, err)
	}
}

// TestToolAnsweredInPlaceIsRegisteredWithoutApprovalOrBackground accepts inline alone and refuses it beside
// the options it excludes.
func TestToolAnsweredInPlaceIsRegisteredWithoutApprovalOrBackground(t *testing.T) {
	runtime := openTestRuntime(t, `assert(wraith.capabilities.tool_inline and wraith.capabilities.job_stop)
wraith.tools.register("lookup",{inline=true,parameters={type="object"},run=function() end})
for _, extra in ipairs({{background=true},{approval="read_only"},{approval="required"},{approval="none"}}) do
 local options={inline=true,parameters={type="object"},run=function() end}
 for key,value in pairs(extra) do options[key]=value end
 assert(not pcall(wraith.tools.register,"refused",options))
end
for _, extra in ipairs({"references","long"}) do
 assert(not pcall(wraith.tools.register,"refused",{[extra]=true,parameters={type="object"},run=function() end}))
end
assert(not pcall(wraith.jobs.stop,{id="abc"},function() end))
assert(not pcall(wraith.jobs.get,{id="abcdef"},function() end))`)
	tools := runtime.Manifest().Tools
	if len(tools) != 1 || !tools[0].Inline || tools[0].Approval != "none" || tools[0].Background {
		t.Fatalf("inline tool registered as %+v", tools)
	}
	short := WorkspaceQuery{Kind: "jobs.stop", Options: WorkspaceOptions{ID: "abcdef", Session: "0123456789abcdef01234567"}}
	if err := short.Validate(); err != nil {
		t.Fatalf("the start of an id was refused for a named conversation: %v", err)
	}
}
