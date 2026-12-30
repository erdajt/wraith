package plugin

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestCompletionSettlementReleasesLocksBeforeCancelingChildren permits native cancellation dependencies to read current
// host state. the observer times out and returns, so a regression holding a lock can unwind instead of hanging test
// cleanup.
func TestCompletionSettlementReleasesLocksBeforeCancelingChildren(t *testing.T) {
	_, r, request := nativeCompletionFixture(t)
	var call *Invocation
	var cancellations atomic.Int32
	observed := make(chan error, 2)
	r.invocations.cancelChildren = func(children []string) {
		if len(children) == 0 {
			return
		}
		cancellations.Add(1)
		if !slices.Equal(children, []string{"native-child"}) {
			observed <- errors.New("terminal transition changed its detached child IDs")
			return
		}
		read := make(chan bool, 1)
		go func() {
			manifest := r.Manifest()
			_, found := manifest.LookupCommand("probe")
			read <- found && !r.InvocationValid(call.ID) && r.CompletionValid(call.ID, *request.Completion)
		}()
		select {
		case valid := <-read:
			if !valid {
				observed <- errors.New("child cancellation observed an incomplete terminal transition")
			} else {
				observed <- nil
			}
		case <-time.After(time.Second):
			observed <- errors.New("child cancellation could not reenter native reads")
		}
	}

	var err error
	call, err = r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	if err := r.invocations.attach(call.ID, "native-child"); err != nil {
		t.Fatal(err)
	}

	completed := make(chan error, 1)
	go func() {
		completed <- r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")})
	}()
	select {
	case err := <-completed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("terminal commit did not release its cancellation dependency")
	}
	select {
	case err := <-observed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("terminal transition did not cancel its attached child")
	}
	if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")}); err == nil || cancellations.Load() != 1 {
		t.Fatal("duplicate terminal transition repeated child cancellation")
	}
	receiveCompletionTerminal(t, call)
}

// TestOrdinaryInvocationReplyRejectionsStayLive preserves provider and tool transport semantics through the shared
// transition refactor.
func TestOrdinaryInvocationReplyRejectionsStayLive(t *testing.T) {
	manager := newInvocationManager("ordinary-transition", func([]string) {})
	t.Cleanup(manager.close)
	call, err := manager.begin(t.Context(), InvocationRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, effect := range []InvocationEffect{
		{ID: call.ID, Kind: "other"},
		{ID: call.ID, Kind: "fail"},
		{ID: call.ID, Kind: "fail", Error: strings.Repeat("x", 4097)},
	} {
		if err := manager.commit(effect); err == nil || !manager.valid(call.ID) {
			t.Fatalf("ordinary rejection changed native lifetime: %v", err)
		}
	}
	if err := manager.commit(InvocationEffect{ID: call.ID, Kind: "emit", Data: []byte(`{"delta":1}`)}); err != nil {
		t.Fatal(err)
	}
	if err := manager.commit(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte(`{"done":true}`)}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for index, data := range []string{`{"delta":1}`, `{"done":true}`} {
		event, err := call.Next(ctx)
		if err != nil || event.Sequence != uint64(index+1) || event.Final != (index == 1) || event.Error != "" || string(event.Data) != data {
			t.Fatalf("ordinary ordered reply changed: %+v, %v", event, err)
		}
	}
}
