package ui

import (
	"context"
	"testing"
)

// TestPublicCleanupUsesFreshWorkspaceWithoutParentAuthority delivers native cleanup after its parent has ended.
func TestPublicCleanupUsesFreshWorkspaceWithoutParentAuthority(t *testing.T) {
	for _, release := range []bool{false, true} {
		t.Run(map[bool]string{false: "canceled", true: "released"}[release], func(t *testing.T) {
			a, call := publicCleanupFixture(t, `assert(wraith.prompt.get() == "fresh input")
wraith.prompt.set("cleanup result")`)
			if release {
				call.Close()
			} else {
				a.plugins.AbortInvocation(call.ID, context.Canceled)
			}
			notice := publicCleanupNotice(t, a)
			a.Prompt.Set("fresh input")
			message := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
			result := message.Result
			if result.Result.Err != nil || result.Result.Invocation != "" || result.Invocation != "" || result.Explicit || result.Resource != nil || result.Lease != "" || result.Parent != nil {
				t.Fatalf("cleanup retained ended parent authority: %+v", result)
			}
			if result.Draft != "fresh input" || result.Target != a.pluginTarget() || len(result.Result.Effects) != 1 {
				t.Fatal("cleanup did not capture the fresh workspace")
			}
			_, watcher := a.Update(message)
			if a.Prompt.String() != "cleanup result" {
				t.Fatalf("current cleanup input effect was lost: %s", a.notice)
			}
			runCleanupWatcherProbe(t, a, watcher)
			duplicate := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
			if duplicate.Result.Result.Err != nil || len(duplicate.Result.Result.Effects) != 0 {
				t.Fatal("duplicate cleanup executed again")
			}
			a.notice = ""
			a.Update(awaitCleanupMessage(t, a.runCommand("verify 1")))
			if a.notice != "complete" {
				t.Fatalf("cleanup did not execute exactly once: %s", a.notice)
			}
		})
	}
}

// TestPublicCleanupKeepsOrdinaryInputPolicy rejects stale prompt edits even alongside an allowed dialog.
func TestPublicCleanupKeepsOrdinaryInputPolicy(t *testing.T) {
	for _, dialog := range []bool{false, true} {
		t.Run(map[bool]string{false: "prompt", true: "mixed dialog"}[dialog], func(t *testing.T) {
			body := `wraith.prompt.set("old replacement")`
			if dialog {
				body += `
wraith.ui.select({ "one" }, {}, function() end)`
			}
			a, call := publicCleanupFixture(t, body)
			a.plugins.AbortInvocation(call.ID, context.Canceled)
			notice := publicCleanupNotice(t, a)
			message := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
			if message.Result.Result.Err != nil || message.Result.Explicit || message.Result.Invocation != "" {
				t.Fatalf("cleanup acquired special delivery privileges: %+v", message.Result)
			}
			a.Prompt.Set("newer input")
			a.Update(message)
			if a.Prompt.String() != "newer input" || (a.pluginDialog != nil) != dialog {
				t.Fatalf("ordinary cleanup effect policy changed: %q; %s", a.Prompt.String(), a.notice)
			}
		})
	}
}

// TestPublicCleanupRejectsChangedWorkspace checks ordinary ownership beyond edits to the draft.
func TestPublicCleanupRejectsChangedWorkspace(t *testing.T) {
	for _, change := range []struct {
		name   string
		mutate func(*App)
	}{
		{"session", func(a *App) { a.Session.ID = "different-session" }},
		{"focus", func(a *App) { a.focus = "chat" }},
		{"configuration", func(a *App) { a.Config.Theme = "nord" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			a, call := publicCleanupFixture(t, `wraith.prompt.set("stale cleanup")`)
			a.Prompt.Set("preserved input")
			a.plugins.AbortInvocation(call.ID, context.Canceled)
			notice := publicCleanupNotice(t, a)
			result := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
			if result.Result.Result.Err != nil || len(result.Result.Result.Effects) != 1 {
				t.Fatalf("cleanup did not produce its input effect: %+v", result.Result.Result)
			}
			change.mutate(a)
			a.Update(result)
			if a.Prompt.String() != "preserved input" {
				t.Fatal("cleanup bypassed changed workspace ownership")
			}
		})
	}
}
