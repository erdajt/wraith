package plugin

import (
	"fmt"
	"testing"
)

// TestDetachedSchedulePublicationKeepsOnlyAcceptedWork exercises rollback and explicit host discard.
func TestDetachedSchedulePublicationKeepsOnlyAcceptedWork(t *testing.T) {
	for _, outcome := range []string{"accept", "reject", "discard", "error", "unload rejected", "unload accepted"} {
		t.Run(outcome, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`package.preload.worker = function()
	return {
		setup = function()
			wraith.commands.create("queue", function()
				wraith.schedule(function()
					wraith.notify("ran")
				end, { detached = true })
				wraith.commands.create("marker", function() end)
				if %t then
					error("producer failure")
				end
			end)
		end,
	}
end
wraith.plugins.load("worker")
wraith.commands.create("remove", function()
	wraith.plugins.unload("worker")
end)`, outcome == "error"))
			result := submitManagerCommand(t, r, "queue", "")
			if outcome == "error" {
				if result.Err == nil || len(result.Effects) != 0 || result.Manifest != nil {
					t.Fatalf("failed producer leaked work: %+v", result)
				}
				return
			}
			if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
				t.Fatalf("staged work: %+v", result)
			}
			id := result.Effects[0].Argument
			if err := r.Acknowledge(result.Revision, outcome != "reject"); err != nil {
				t.Fatal(err)
			}
			if outcome == "discard" {
				r.DiscardScheduled([]string{id})
			}
			if outcome == "unload rejected" || outcome == "unload accepted" {
				unload := submitManagerCommand(t, r, "remove", "")
				if unload.Err != nil || unload.Manifest == nil {
					t.Fatalf("unload publication: %+v", unload)
				}
				if err := r.Acknowledge(unload.Revision, outcome == "unload accepted"); err != nil {
					t.Fatal(err)
				}
			}
			pending, err := r.Submit(id, "", nil, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			got := receiveResult(t, pending)
			wantRun := outcome == "accept" || outcome == "unload rejected"
			if got.Err != nil || got.Invocation != "" || (len(got.Effects) == 1 && got.Effects[0].Argument == "ran") != wantRun {
				t.Fatalf("publication %s: %+v", outcome, got)
			}
			if !wantRun && len(got.Effects) != 0 {
				t.Fatalf("discarded callback emitted effects: %+v", got)
			}
		})
	}
}
