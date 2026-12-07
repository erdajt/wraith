package ui

import (
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
)

// TestUnknownCleanupDeliveryUsesOrdinaryResultOwnership exercises native routing without claiming cleanup execution.
func TestUnknownCleanupDeliveryUsesOrdinaryResultOwnership(t *testing.T) {
	a, original, notice := cleanupRoutingFixture(t)
	a.Prompt.Set("current draft")
	message, ok := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
	if !ok {
		t.Fatal("typed cleanup did not return the ordinary invocation result envelope")
	}
	result := message.Result
	if result.Result.Err != nil || result.Result.Invocation != "" || result.Invocation != "" || result.Explicit || result.Resource != nil || result.Lease != "" || result.Parent != nil {
		t.Fatalf("cleanup acquired unrelated background authority: %+v", result)
	}
	if result.Owner != a.keyOwner() || result.Draft != "current draft" || result.Target != a.pluginTarget() || result.Digest != configDigest(a.Config) || result.Keys != keymapDigest(a.Config) {
		t.Fatal("cleanup result did not capture current input ownership")
	}
	if len(result.Result.Effects) != 0 || result.Result.Manifest != nil || !a.plugins.InvocationValid(original.ID) {
		t.Fatal("unknown cleanup executed work or settled another request")
	}

	_, watcher := a.Update(message)
	runCleanupWatcherProbe(t, a, watcher)
	duplicate := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
	if duplicate.Result.Result.Err != nil || len(duplicate.Result.Result.Effects) != 0 {
		t.Fatal("repeated unknown cleanup produced an effect")
	}
}

// TestUnknownDeliveryKindCannotAbortItsSuppliedID keeps malformed routing separate from ordinary native authority.
func TestUnknownDeliveryKindCannotAbortItsSuppliedID(t *testing.T) {
	a, original, notice := cleanupRoutingFixture(t)
	notice.Start.ID = original.ID
	notice.Start.Delivery = plugin.InvocationDelivery(255)
	watcher := a.callPluginInvocation(notice)
	if !a.plugins.InvocationValid(original.ID) {
		t.Fatal("unknown delivery aborted the supplied live invocation")
	}
	runCleanupWatcherProbe(t, a, watcher)
	if !a.plugins.InvocationValid(original.ID) {
		t.Fatal("malformed delivery acquired authority while restarting the watcher")
	}
}

// TestCleanupDeliveryStopsAtRuntimeReplacement ignores both old notices and completed old result envelopes.
func TestCleanupDeliveryStopsAtRuntimeReplacement(t *testing.T) {
	for _, completed := range []bool{false, true} {
		t.Run(map[bool]string{false: "before dispatch", true: "after result"}[completed], func(t *testing.T) {
			a, original, notice := cleanupRoutingFixture(t)
			var result pluginInvocationResultMsg
			if completed {
				result = awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
			}
			replacement, _, _ := cleanupRoutingFixture(t)
			a.plugins, a.pluginManifest = replacement.plugins, replacement.pluginManifest

			if completed {
				if _, cmd := a.Update(result); cmd != nil {
					t.Fatal("retired result restarted the old watcher")
				}
			} else {
				notice.Start.ID = original.ID
				if cmd := a.callPluginInvocation(notice); cmd != nil {
					t.Fatal("retired cleanup restarted the old watcher")
				}
			}
			if !notice.Runtime.InvocationValid(original.ID) {
				t.Fatal("retired cleanup aborted a supplied native invocation")
			}
		})
	}
}

// TestCleanupResultWaitStopsOnWorkspaceClose admits the request behind publication before closing its workspace.
func TestCleanupResultWaitStopsOnWorkspaceClose(t *testing.T) {
	a, _, notice := cleanupRoutingFixture(t)
	held := awaitCleanupMessage(t, a.runAction("command.hold", "")).(pluginResultMsg).Result
	if held.Err != nil || held.Manifest == nil {
		t.Fatalf("command did not hold publication: %+v", held)
	}
	waiting := a.callPluginInvocation(notice)
	a.Close()

	message := awaitCleanupMessage(t, waiting)
	if message != nil {
		result, ok := message.(pluginInvocationResultMsg)
		if !ok || result.Result.Invocation != "" || result.Result.Explicit {
			t.Fatalf("closed waiter yielded unrelated authority: %T", message)
		}
		if _, watcher := a.Update(result); watcher != nil && awaitCleanupMessage(t, watcher) != nil {
			t.Fatal("closed result watcher delivered work")
		}
	}
	if watcher := a.callPluginInvocation(notice); watcher != nil && awaitCleanupMessage(t, watcher) != nil {
		t.Fatal("closed runtime delivered another cleanup result")
	}
}
