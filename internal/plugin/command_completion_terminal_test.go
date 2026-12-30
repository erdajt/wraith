package plugin

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// receiveCompletionTerminal requires one bounded final event without partial suggestions or streams.
func receiveCompletionTerminal(t *testing.T, call *Invocation) InvocationEvent {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	event, err := call.Next(ctx)
	if err != nil || !event.Final || event.Sequence != 1 {
		t.Fatalf("completion did not produce one final event: %+v, %v", event, err)
	}
	if _, err := call.Next(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("completion retained more than one reply: %v", err)
	}
	return event
}

// TestNativeCompletionFinishCanonicalizesAndDetaches retains exact validated bytes independently of caller and reader
// buffers.
func TestNativeCompletionFinishCanonicalizesAndDetaches(t *testing.T) {
	for _, test := range []struct{ name, raw, canonical string }{
		{"empty", " [ ] ", "[]"},
		{"replacement", `[{"to":12,"label":"café","text":"<&>","from":7}]`, `[{"text":"\u003c\u0026\u003e","from":7,"to":12,"label":"café"}]`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			raw := []byte(test.raw)
			if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: raw}); err != nil {
				t.Fatal(err)
			}
			raw[0] = '!'
			event := receiveCompletionTerminal(t, call)
			if event.Error != "" || string(event.Data) != test.canonical || r.InvocationValid(call.ID) {
				t.Fatalf("invalid retained completion: %+v", event)
			}
			if !errors.Is(r.invocations.context(call.ID).Err(), context.Canceled) {
				t.Fatal("completion did not cancel its native context")
			}

			event.Data[0] = '!'
			if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "fail", Error: "late"}); err == nil {
				t.Fatal("duplicate terminal effect was accepted")
			}
			r.invocations.mu.Lock()
			record := r.invocations.records[call.ID]
			unchanged := string(record.terminal.Data) == test.canonical && record.terminal.Error == "" && record.sequence == 1 && record.completion.Query == request.Completion.Query
			r.invocations.mu.Unlock()
			if !unchanged {
				t.Fatal("reader mutation or duplicate effect changed retained native data")
			}
		})
	}
}

// TestNativeCompletionProtocolErrorsSettleOnce rejects direct host bypasses before retaining any candidates.
func TestNativeCompletionProtocolErrorsSettleOnce(t *testing.T) {
	largeItem := `{"text":"` + strings.Repeat("<", 1000) + `","from":7,"to":7}`
	oversized := "[" + strings.Repeat(largeItem+",", 10) + largeItem + "]"
	for _, test := range []struct {
		name, kind, data, message string
	}{
		{"absent", "finish", "", ""},
		{"null", "finish", "null", ""},
		{"object", "finish", "{}", ""},
		{"duplicate field", "finish", `[{"text":"x","\u0074ext":"y","from":7,"to":7}]`, ""},
		{"outside argument", "finish", `[{"text":"x","from":0,"to":7}]`, ""},
		{"invalid utf8", "finish", "[\"\xff\"]", ""},
		{"unpaired surrogate", "finish", `[{"text":"\ud800","from":7,"to":7}]`, ""},
		{"canonical overflow", "finish", oversized, ""},
		{"emit", "emit", "[]", ""},
		{"unknown kind", "other", "[]", ""},
		{"empty failure", "fail", "", ""},
		{"long failure", "fail", "", strings.Repeat("x", 4097)},
		{"malformed failure data", "fail", `"\u`, "explicit failure"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			err = r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: test.kind, Data: []byte(test.data), Error: test.message})
			if err == nil || r.InvocationValid(call.ID) {
				t.Fatal("protocol rejection did not settle the completion")
			}
			event := receiveCompletionTerminal(t, call)
			if event.Error != err.Error() || len(event.Data) != 0 {
				t.Fatalf("protocol failure retained suggestions or lost its cause: %+v, %v", event, err)
			}
			if live, reason := r.invocations.settlement(call.ID); live || reason != "failed" {
				t.Fatalf("protocol failure classified as %t/%q", live, reason)
			}
		})
	}
}

// TestNativeCompletionExplicitFailureAcceptsCompatibleData keeps bounded diagnostic semantics distinct from protocol
// rejection.
func TestNativeCompletionExplicitFailureAcceptsCompatibleData(t *testing.T) {
	for _, data := range []string{"", "null", `{"unused":true}`} {
		t.Run(data, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			message := strings.Repeat("é", 2048)
			if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "fail", Data: []byte(data), Error: message}); err != nil {
				t.Fatalf("valid explicit failure was rejected: %v", err)
			}
			event := receiveCompletionTerminal(t, call)
			if event.Error != message || len(event.Data) != 0 {
				t.Fatal("explicit failure retained ignored data or changed its bounded message")
			}
		})
	}
}
