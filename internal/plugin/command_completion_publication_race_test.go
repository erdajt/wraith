package plugin

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// TestCompletionPublicationSerializesNativeRaces supplements deterministic orders with bounded real admission and
// commit races.
func TestCompletionPublicationSerializesNativeRaces(t *testing.T) {
	for _, operation := range []string{"admit", "finish"} {
		for round := range 8 {
			t.Run(fmt.Sprintf("%s/%d", operation, round), func(t *testing.T) {
				e, r, request := completionPublicationFixture(t, "replace")
				original, err := r.BeginInvocation(t.Context(), request)
				if err != nil {
					t.Fatal(err)
				}
				defer original.Close()
				ordinary, err := r.invocations.begin(t.Context(), InvocationRequest{})
				if err != nil {
					t.Fatal(err)
				}
				defer ordinary.Close()
				stageCompletionPublication(t, e, r, "change", "")
				type result struct {
					call *Invocation
					err  error
				}
				finished := make(chan result, 1)
				publishDeferredResult(t, e, r, true, func() {
					ready, start := make(chan struct{}), make(chan struct{})
					go func() {
						close(ready)
						<-start
						if operation == "admit" {
							call, err := r.BeginInvocation(t.Context(), request)
							finished <- result{call: call, err: err}
						} else {
							err := r.CommitInvocation(InvocationEffect{ID: original.ID, Kind: "finish", Data: []byte("[]")})
							finished <- result{err: err}
						}
					}()
					<-ready
					close(start)
				})
				var completed result
				select {
				case completed = <-finished:
				case <-time.After(3 * time.Second):
					t.Fatal("native operation did not finish after publication")
				}
				if completed.call != nil {
					defer completed.call.Close()
					if completed.err != nil || r.InvocationValid(completed.call.ID) || r.CompletionValid(completed.call.ID, *request.Completion) {
						t.Fatal("admission escaped the accepted invalidation boundary")
					}
				} else if operation == "admit" && completed.err == nil {
					t.Fatal("admission returned neither a record nor an error")
				}
				if r.CompletionValid(original.ID, *request.Completion) || !r.InvocationValid(ordinary.ID) {
					t.Fatal("publication retained stale authority or canceled unrelated work")
				}
				event := receiveCompletionTerminal(t, original)
				if operation == "finish" && completed.err == nil {
					if event.Error != "" || string(event.Data) != "[]" {
						t.Fatalf("invalidation rewrote an earlier successful commit: %+v", event)
					}
				} else if event.Error == "" || len(event.Data) != 0 {
					t.Fatalf("stale native work produced successful candidates: %+v", event)
				}
			})
		}
	}
}

// TestCompletionPublicationCancelsChildrenAfterInstallingManifest allows reentry before acknowledgment without either
// native lock held.
func TestCompletionPublicationCancelsChildrenAfterInstallingManifest(t *testing.T) {
	e, r, request := completionPublicationFixture(t, "replace")
	var call *Invocation
	var canceled atomic.Int32
	checked := make(chan error, 1)
	r.invocations.cancelChildren = func(children []string) {
		if len(children) == 0 {
			return
		}
		canceled.Add(1)
		read := make(chan bool, 1)
		go func() {
			manifest := r.Manifest()
			entry, ok := manifest.LookupCommand("probe")
			read <- ok && entry.Complete != request.Completion.Callback && !r.InvocationValid(call.ID) && !r.CompletionValid(call.ID, *request.Completion)
		}()
		select {
		case valid := <-read:
			if valid {
				checked <- nil
			} else {
				checked <- errors.New("cancellation observed an old manifest or live stale request")
			}
		case <-time.After(time.Second):
			checked <- errors.New("publication retained a native lock during cancellation")
		}
	}
	var err error
	call, err = r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	if err := r.invocations.attach(call.ID, "publication-child"); err != nil {
		t.Fatal(err)
	}
	stageCompletionPublication(t, e, r, "change", "")
	publishDeferredResult(t, e, r, true, nil)
	select {
	case err := <-checked:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("acknowledgment returned before direct child cancellation completed")
	}
	if canceled.Load() != 1 {
		t.Fatal("publication repeated native child cancellation")
	}
	if event := receiveCompletionTerminal(t, call); event.Error != errCompletionStale.Error() {
		t.Fatalf("acknowledgment did not retain the stale terminal result: %+v", event)
	}
	if err := r.invocations.finish(call.ID, nil, context.Canceled); err == nil || canceled.Load() != 1 {
		t.Fatal("later native cancellation rewrote or repeated the terminal transition")
	}
}
