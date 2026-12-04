package plugin

import (
	"reflect"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestCleanupIdentityRejectsAnotherRuntimeAtTheSameSerial cannot select a function from a foreign native delivery.
func TestCleanupIdentityRejectsAnotherRuntimeAtTheSameSerial(t *testing.T) {
	first, a, _, firstStart := cleanupFixture(t, `return function()
	wraith.notify("first")
end`)
	second, b, _, secondStart := cleanupFixture(t, `return function()
	wraith.notify("second")
end`)
	firstSuffix := firstStart.ID[strings.LastIndexByte(firstStart.ID, '.')+1:]
	secondSuffix := secondStart.ID[strings.LastIndexByte(secondStart.ID, '.')+1:]
	if firstStart.ID == secondStart.ID || firstSuffix != secondSuffix {
		t.Fatal("fixture did not produce distinct runtime tokens at the same serial")
	}
	beforeA, beforeB := first.cloneScheduler(), second.cloneScheduler()
	if reply, err := a.SubmitInvocation(secondStart, nil, first.manifest.Config); err == nil || reply != nil {
		t.Fatal("foreign runtime cleanup was admitted")
	}
	if err := a.DiscardInvocationCleanup(secondStart); err == nil {
		t.Fatal("foreign runtime cleanup discard was admitted")
	}
	if len(a.queue) != 0 || len(a.waiting) != 0 || !reflect.DeepEqual(first.cloneScheduler(), beforeA) || !reflect.DeepEqual(second.cloneScheduler(), beforeB) {
		t.Fatal("foreign notice changed either native obligation")
	}

	for _, runtime := range []struct {
		engine *engine
		host   *Runtime
		start  InvocationStart
		want   string
	}{
		{first, a, firstStart, "first"},
		{second, b, secondStart, "second"},
	} {
		result := invokeCleanupNotice(t, runtime.engine, runtime.host, runtime.start, nil, nil)
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != runtime.want {
			t.Fatalf("native obligation stopped working after foreign refusal: %+v", result)
		}
	}
}

// TestDiscardAfterCompletionPreservesTheFirstTerminalCause does not relabel successful native work as cancellation.
func TestDiscardAfterCompletionPreservesTheFirstTerminalCause(t *testing.T) {
	e, original, _ := deferredFixture(t)
	r := deferredActor(t, e)
	callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
	id, err := e.stageDeferred(original.ID, callback, callback)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.resumeDeferred(id); err != nil {
		t.Fatal(err)
	}
	if err := e.invocations.finish(original.ID, nil, nil); err != nil {
		t.Fatal(err)
	}

	r.DiscardScheduled([]string{id})
	r.discardScheduled(e)
	e.maintainDeferred()
	start := receiveInvocationNotice(t, e.invocations)
	if e.scheduled[start.ID].deferred.reason != "completed" {
		t.Fatal("late host discard overwrote the native terminal cause")
	}
}
