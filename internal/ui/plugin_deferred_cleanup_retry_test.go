package ui

import (
	"context"
	"math"
	"testing"
)

// TestPublicCleanupRetriesBeforeExecuting preserves real cleanup authority while host admission is full.
func TestPublicCleanupRetriesBeforeExecuting(t *testing.T) {
	a, call := publicCleanupFixture(t, `assert(wraith.prompt.get() == "after retry")
wraith.prompt.set("cleanup applied")`)
	a.plugins.AbortInvocation(call.ID, context.Canceled)
	notice := publicCleanupNotice(t, a)
	release := fillAdmissionQueue(t, a)
	_, pending := a.Update(notice)
	retry, ok := awaitCleanupMessage(t, pending).(pluginInvocationMsg)
	if !ok || retry.Start.ID != notice.Start.ID {
		t.Fatal("real cleanup did not retain its notice during queue pressure")
	}
	a.Prompt.Set("after retry")
	release()
	_, pending = a.Update(retry)
	result := awaitCleanupMessage(t, pending).(pluginInvocationResultMsg)
	if result.Result.Result.Err != nil {
		t.Fatalf("retried cleanup failed: %+v", result.Result.Result)
	}
	_, watcher := a.Update(result)
	if a.Prompt.String() != "cleanup applied" {
		t.Fatalf("retried cleanup did not apply once: %s", a.notice)
	}
	runCleanupWatcherProbe(t, a, watcher)
	a.notice = ""
	a.Update(awaitCleanupMessage(t, a.runCommand("verify 1")))
	if a.notice != "complete" {
		t.Fatalf("queue retry repeated cleanup: %s", a.notice)
	}
}

// TestPublicCleanupEncodingFailureDisposesWithoutExecution retries only native disposal after permanent admission
// failure.
func TestPublicCleanupEncodingFailureDisposesWithoutExecution(t *testing.T) {
	a, call := publicCleanupFixture(t, `error("discarded cleanup executed")`)
	a.plugins.AbortInvocation(call.ID, context.Canceled)
	notice := publicCleanupNotice(t, a)
	release := fillAdmissionQueue(t, a)
	temperature := a.Config.Temperature
	a.Config.Temperature = math.NaN()
	_, pending := a.Update(notice)
	retry, ok := awaitCleanupMessage(t, pending).(pluginInvocationDiscardMsg)
	if !ok || retry.Start.ID != notice.Start.ID {
		t.Fatal("real cleanup encoding failure did not enter disposal retry")
	}
	a.Config.Temperature = temperature
	release()
	_, watcher := a.Update(retry)
	runCleanupWatcherProbe(t, a, watcher)
	duplicate := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
	if duplicate.Result.Result.Err != nil || len(duplicate.Result.Result.Effects) != 0 {
		t.Fatal("disposed cleanup remained executable")
	}
	a.notice = ""
	a.Update(awaitCleanupMessage(t, a.runCommand("verify 0")))
	if a.notice != "complete" {
		t.Fatalf("discarded cleanup entered Lua: %s", a.notice)
	}
}

// TestPublicCleanupFollowsAbandonedResume settles an accepted continuation when UI admission cannot dispatch it.
func TestPublicCleanupFollowsAbandonedResume(t *testing.T) {
	a, call := publicCleanupFixture(t, `wraith.notify("complete")`)
	result := awaitCleanupMessage(t, a.runCommand("continueheld")).(pluginResultMsg)
	next := a.applyPluginResult(result)
	if result.Result.Err != nil || next == nil {
		t.Fatalf("resume was not accepted: %+v; %s", result.Result, a.notice)
	}
	scheduled := awaitCleanupMessage(t, next).(pluginScheduledMsg)
	a.pluginDepth = 8
	refused := a.runPluginSchedule(scheduled)
	a.pluginDepth = 0
	if tail := awaitCleanupMessage(t, refused).(pluginScheduledMsg); len(tail.IDs) != 0 {
		t.Fatal("refused continuation remained in the schedule chain")
	}

	notice := publicCleanupNotice(t, a)
	if a.plugins.InvocationValid(call.ID) {
		t.Fatal("abandoned accepted resume retained original authority")
	}
	runScheduledProgram(t, a, a.callPluginInvocation(notice))
	a.notice = ""
	a.Update(awaitCleanupMessage(t, a.runCommand("verify 1")))
	if a.notice != "complete" {
		t.Fatalf("abandoned resume did not clean up once: %s", a.notice)
	}
}
