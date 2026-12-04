package plugin

import (
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredAcceptedGenerationsSurviveConsumedIntervals retains accounting across actual actor publications.
func TestDeferredAcceptedGenerationsSurviveConsumedIntervals(t *testing.T) {
	e, call, _ := deferredFixture(t)
	installDeferredTestAdapters(e)
	if err := e.L.DoString(`wraith.commands.create("capture", function(ctx)
	if reject_next then
		local ok, err = pcall(hold_private, function() end)
		assert(not ok and tostring(err):find("generation limit", 1, true))
		wraith.invocation.emit(ctx.invocation.id, { content = "still active" })
	else
		current_handle = hold_private(function() end)
	end
end)
wraith.commands.create("continue", function()
	assert(resume_private(current_handle))
end)`); err != nil {
		t.Fatal(err)
	}
	callbacks := map[string]string{}
	for _, command := range e.manifest.Commands {
		callbacks[command.Name] = command.Callback
	}
	r := deferredActor(t, e)
	seen := map[string]bool{}
	for generation := 1; generation <= 8; generation++ {
		birth := invokeDeferredRequest(t, e, r, callbacks["capture"], call.ID, nil)
		if birth.Err != nil || birth.Manifest == nil {
			t.Fatalf("generation %d birth: %+v", generation, birth)
		}
		publishDeferredResult(t, e, r, true, nil)
		id := e.L.GetGlobal("current_handle").String()
		if seen[id] {
			t.Fatal("accepted captures reused a predecessor identity")
		}
		seen[id] = true
		resume := invokeDeferredRequest(t, e, r, callbacks["continue"], call.ID, nil)
		if resume.Err != nil || resume.Manifest == nil || len(resume.Effects) != 1 || resume.Effects[0].Argument != id {
			t.Fatalf("generation %d resume: %+v", generation, resume)
		}
		publishDeferredResult(t, e, r, true, nil)
		consumed := invokeDeferredRequest(t, e, r, id, call.ID, nil)
		if consumed.Err != nil || consumed.Manifest != nil || len(e.scheduled) != 0 || e.generations[call.ID] != uint8(generation) || !r.InvocationValid(call.ID) {
			t.Fatalf("generation %d consumed interval: %+v", generation, consumed)
		}
	}
	e.L.SetGlobal("reject_next", lua.LTrue)
	last := invokeDeferredRequest(t, e, r, callbacks["capture"], call.ID, nil)
	if last.Err != nil || last.Manifest != nil || len(last.Effects) != 1 || last.Effects[0].Name != "invocation.reply" || e.generations[call.ID] != 8 || len(e.scheduled) != 0 || !r.InvocationValid(call.ID) {
		t.Fatalf("caught ninth capture corrupted existing authority: %+v", last)
	}
}
