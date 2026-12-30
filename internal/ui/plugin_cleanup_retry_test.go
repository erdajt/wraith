package ui

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

// TestCleanupAdmissionRetryCapturesCurrentInput retries admission with the current workspace after queue pressure
// clears.
func TestCleanupAdmissionRetryCapturesCurrentInput(t *testing.T) {
	a, original, notice := cleanupRoutingFixture(t)
	release := fillAdmissionQueue(t, a)
	a.Prompt.Set("before retry")
	_, pending := a.Update(notice)
	retry, ok := awaitCleanupMessage(t, pending).(pluginInvocationMsg)
	if !ok || !reflect.DeepEqual(retry, notice) {
		t.Fatal("queue pressure changed the typed notice or discarded it")
	}

	a.Prompt.Set("after retry")
	a.Config.Theme = "nord"
	release()
	_, pending = a.Update(retry)
	result := awaitCleanupMessage(t, pending).(pluginInvocationResultMsg)
	if result.Result.Result.Err != nil || result.Result.Draft != "after retry" || result.Result.Digest != configDigest(a.Config) || result.Result.Target != a.pluginTarget() {
		t.Fatalf("retried admission retained the old workspace: %+v", result.Result)
	}
	if result.Result.Invocation != "" || result.Result.Explicit || !a.plugins.InvocationValid(original.ID) {
		t.Fatal("retry gained background authority or aborted the original request")
	}
	_, watcher := a.Update(result)
	runCleanupWatcherProbe(t, a, watcher)
}

// TestCleanupEncodingFailureRetriesOnlyDisposal never turns a failed snapshot back into an executable request.
func TestCleanupEncodingFailureRetriesOnlyDisposal(t *testing.T) {
	a, original, notice := cleanupRoutingFixture(t)
	release := fillAdmissionQueue(t, a)
	temperature := a.Config.Temperature
	a.Config.Temperature = math.NaN()
	_, pending := a.Update(notice)
	retry, ok := awaitCleanupMessage(t, pending).(pluginInvocationDiscardMsg)
	if !ok || !reflect.DeepEqual(pluginInvocationMsg(retry), notice) || !strings.Contains(a.notice, "NaN") {
		t.Fatalf("encoding failure did not become scalar disposal: %T, %s", retry, a.notice)
	}

	a.Config.Temperature = temperature
	a.Prompt.Set("new input after failed snapshot")
	_, pending = a.Update(retry)
	again, ok := awaitCleanupMessage(t, pending).(pluginInvocationDiscardMsg)
	if !ok || !reflect.DeepEqual(again, retry) {
		t.Fatal("disposal retry reverted to execution when the configuration became valid")
	}
	release()
	_, watcher := a.Update(again)
	runCleanupWatcherProbe(t, a, watcher)
	if !a.plugins.InvocationValid(original.ID) || a.Prompt.String() != "new input after failed snapshot" {
		t.Fatal("disposal affected unrelated invocation authority or input")
	}
}

// TestCleanupRetriesStopAtReplacement drops both admission and disposal retries after their runtime is replaced.
func TestCleanupRetriesStopAtReplacement(t *testing.T) {
	for _, discard := range []bool{false, true} {
		t.Run(map[bool]string{false: "admission", true: "disposal"}[discard], func(t *testing.T) {
			a, original, notice := cleanupRoutingFixture(t)
			release := fillAdmissionQueue(t, a)
			if discard {
				a.Config.Temperature = math.NaN()
			}
			pending := awaitCleanupMessage(t, a.callPluginInvocation(notice))
			release()
			replacement, _, _ := cleanupRoutingFixture(t)
			a.plugins, a.pluginManifest = replacement.plugins, replacement.pluginManifest

			if _, command := a.Update(pending); command != nil {
				t.Fatal("old retry restarted work or a watcher on a replaced runtime")
			}
			if !notice.Runtime.InvocationValid(original.ID) {
				t.Fatal("old retry aborted an unrelated native invocation")
			}
		})
	}
}

// TestMalformedCleanupCannotAbortLiveInvocation rejects an ordinary ID without falling back to ordinary cancellation.
func TestMalformedCleanupCannotAbortLiveInvocation(t *testing.T) {
	a, original, notice := cleanupRoutingFixture(t)
	notice.Start.ID = original.ID
	watcher := a.callPluginInvocation(notice)
	if a.notice == "" || !a.plugins.InvocationValid(original.ID) {
		t.Fatal("malformed cleanup did not report its error or aborted the supplied request")
	}
	runCleanupWatcherProbe(t, a, watcher)
	if !a.plugins.InvocationValid(original.ID) {
		t.Fatal("malformed cleanup disposal affected the supplied native request")
	}
}
