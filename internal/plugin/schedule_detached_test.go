package plugin

import (
	"context"
	"fmt"
	"testing"
)

// TestDetachedSchedulePreservesFreshContext separates scheduling ownership from request inheritance.
func TestDetachedSchedulePreservesFreshContext(t *testing.T) {
	for _, options := range []string{"nil", "{}", "{ detached = false }", "{ detached = true }"} {
		t.Run(options, func(t *testing.T) {
			detached := options == "{ detached = true }"
			r := openTestRuntime(t, fmt.Sprintf(`wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		assert(ctx.data.secret == "birth")
		local parent = ctx.invocation.id
		wraith.schedule(function(current)
			assert(current.prompt == "fresh" and current.data == "ordinary data")
			assert(current.session.id == "current" and current.input.mode == "chat.normal")
			if %t then
				assert(current.invocation == nil)
			else
				assert(current.invocation.id == parent)
			end
			wraith.schedule(function(next)
				assert((next.invocation == nil) == %t)
				wraith.notify("child")
			end)
		end, %s)
	end,
})`, detached, detached, options))
			parent, start := beginTestInvocation(t, r, `{"secret":"birth"}`)
			pending, err := r.SubmitInvocation(start, nil, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			birth := receiveResult(t, pending)
			if birth.Err != nil || birth.Invocation != parent.ID || len(birth.Effects) != 1 {
				t.Fatalf("producer lost its request: %+v", birth)
			}
			other, _ := beginTestInvocation(t, r, `null`)
			snapshot := map[string]any{
				"prompt": "fresh", "data": "ordinary data", "invocation": map[string]any{"id": "spoofed"},
				"session": map[string]any{"id": "current"}, "input": map[string]any{"mode": "chat.normal"},
			}
			pending, err = r.SubmitWithinInvocation(other.ID, birth.Effects[0].Argument, "", snapshot, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			want := parent.ID
			if detached {
				want = ""
			}
			if result.Err != nil || result.Invocation != want || len(result.Effects) != 1 || result.Effects[0].Invocation != want {
				t.Fatalf("scheduled request ownership: %+v", result)
			}
			pending, err = r.Submit(result.Effects[0].Argument, "", map[string]any{}, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			child := receiveResult(t, pending)
			if child.Err != nil || child.Invocation != want || len(child.Effects) != 1 || child.Effects[0].Argument != "child" {
				t.Fatalf("nested schedule inherited an unrelated request: %+v", child)
			}
		})
	}
}

// TestDetachedScheduleSurvivesParentSettlement keeps accepted work independent and one-shot.
func TestDetachedScheduleSurvivesParentSettlement(t *testing.T) {
	for _, settlement := range []string{"cancel", "finish", "callback error"} {
		t.Run(settlement, func(t *testing.T) {
			r := openTestRuntime(t, `wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function()
		wraith.schedule(function()
			error("inherited callback ran")
		end)
		wraith.schedule(function(ctx)
			assert(ctx.invocation == nil)
			if ctx.prompt == "fail" then
				error("detached failure")
			end
			wraith.notify("survived")
		end, { detached = true })
	end,
})`)
			parent, start := beginTestInvocation(t, r, `null`)
			pending, err := r.SubmitInvocation(start, nil, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			birth := receiveResult(t, pending)
			if birth.Err != nil || len(birth.Effects) != 2 {
				t.Fatalf("schedule producer: %+v", birth)
			}
			if settlement == "finish" {
				if err := r.CommitInvocation(InvocationEffect{ID: parent.ID, Kind: "finish", Data: []byte(`null`)}); err != nil {
					t.Fatal(err)
				}
			} else {
				r.AbortInvocation(parent.ID, context.Canceled)
			}
			if _, err := r.SubmitWithinInvocation(parent.ID, birth.Effects[1].Argument, "", nil, r.Manifest().Config); err == nil {
				t.Fatal("detached flag bypassed canceled submission admission")
			}
			for i, effect := range birth.Effects {
				prompt := "fresh"
				if settlement == "callback error" {
					prompt = "fail"
				}
				pending, err = r.Submit(effect.Argument, "", map[string]any{"prompt": prompt}, r.Manifest().Config)
				if err != nil {
					t.Fatal(err)
				}
				result := receiveResult(t, pending)
				if i == 0 {
					if result.Err != nil || len(result.Effects) != 0 {
						t.Fatalf("canceled inherited callback escaped: %+v", result)
					}
				} else if settlement == "callback error" {
					if result.Err == nil || result.Invocation != "" {
						t.Fatalf("detached failure retained parent: %+v", result)
					}
				} else if result.Err != nil || result.Invocation != "" || len(result.Effects) != 1 || result.Effects[0].Argument != "survived" {
					t.Fatalf("accepted detached callback was canceled: %+v", result)
				}
			}
			pending, err = r.Submit(birth.Effects[1].Argument, "", nil, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			if again := receiveResult(t, pending); again.Err != nil || len(again.Effects) != 0 {
				t.Fatalf("consumed callback ran twice: %+v", again)
			}
		})
	}
}
