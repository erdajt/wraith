package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// TestInvocationPayloadBoundsAndDetachment bounds retained wire data without sharing caller bytes.
func TestInvocationPayloadBoundsAndDetachment(t *testing.T) {
	input := json.RawMessage(`{"message":"retained"}`)
	detached, err := invocationPayload(input)
	if err != nil {
		t.Fatal(err)
	}
	input[2] = 'x'
	if string(detached) != `{"message":"retained"}` {
		t.Fatal("invocation retained caller bytes")
	}
	if _, err := invocationPayload(json.RawMessage(`"` + strings.Repeat(`\u003c`, 1<<20) + `"`)); err != nil {
		t.Fatalf("text that is longer only on the wire: %v", err)
	}
	for _, value := range []string{
		`{"invalid":`,
		`"` + string([]byte{255}) + `"`,
		strings.Repeat("[", 34) + "0" + strings.Repeat("]", 34),
		"[" + strings.Repeat("0,", 16384) + "0]",
		`"` + strings.Repeat("x", 1<<20+1) + `"`,
		`"` + strings.Repeat(`\u003c`, 8<<20/6) + `"`,
	} {
		if _, err := invocationPayload(json.RawMessage(value)); err == nil {
			t.Fatal("invalid invocation payload accepted")
		}
	}
}

// TestInvocationPayloadRejectsMalformedEscapes checks syntax before examining unicode escape suffixes.
func TestInvocationPayloadRejectsMalformedEscapes(t *testing.T) {
	for _, input := range []string{
		`"\`, `"\u`, `"\u1`, `"\u12`, `"\u123`, `"\uZZZZ"`,
		`{"message":"\`, `{"message":"\u`, `"\ud800"`, `"\udfff"`,
		`"\ud800\u0041"`, `"\ud800\u`, `"\ud83d\ude00" trailing`,
	} {
		t.Run(input, func(t *testing.T) {
			if data, err := invocationPayload(json.RawMessage(input)); err == nil || data != nil {
				t.Fatalf("invalid payload returned data: %q, %v", data, err)
			}
		})
	}

	for _, input := range []string{`"\ud83d\ude00"`, `"�"`, `"\ufffd"`, `"\\u"`} {
		if data, err := invocationPayload(json.RawMessage(input)); err != nil || string(data) != input {
			t.Fatalf("valid payload changed: %q, %v", data, err)
		}
	}
}

// TestInvocationMalformedPayloadSettlesNativeReplies rejects malformed requests and terminates invalid replies once.
func TestInvocationMalformedPayloadSettlesNativeReplies(t *testing.T) {
	r := openTestRuntime(t, `
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function() end,
})
`)
	definition := r.Manifest().Providers[0]
	binding := InvocationBinding{"provider", definition.Name, "chat", definition.Owner, definition.Lease, definition.Chat, definition.Revision}
	for _, input := range []string{`"\`, `"\u`, `"\u123`, `"\ud800"`} {
		call, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: binding, Data: json.RawMessage(input)})
		if err == nil || call != nil {
			t.Fatalf("malformed request allocated a handle: %v, %v", call, err)
		}
	}
	r.invocations.mu.Lock()
	count, serial := len(r.invocations.records), r.invocations.serial
	r.invocations.mu.Unlock()
	if count != 0 || serial != 0 {
		t.Fatal("invalid request consumed native identity or capacity")
	}

	for _, kind := range []string{"emit", "finish"} {
		t.Run(kind, func(t *testing.T) {
			call, _ := beginTestInvocation(t, r, `null`)
			err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: kind, Data: json.RawMessage(`"\u`)})
			if err == nil || r.InvocationValid(call.ID) {
				t.Fatal("malformed reply left its invocation active")
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			event, err := call.Next(ctx)
			if err != nil || !event.Final || event.Error == "" || len(event.Data) != 0 {
				t.Fatalf("invalid reply lost terminal failure: %+v, %v", event, err)
			}
			if _, err := call.Next(ctx); !errors.Is(err, io.EOF) {
				t.Fatalf("invalid reply produced a second terminal event: %v", err)
			}
		})
	}
}
