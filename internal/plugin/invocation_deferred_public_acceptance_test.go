package plugin

import (
	"context"
	"strings"
	"testing"
)

// TestPublicDeferredBirthPublicationSeparatesNativeCancellation keeps rejected Lua births from creating cleanup
// obligations.
func TestPublicDeferredBirthPublicationSeparatesNativeCancellation(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		for _, ended := range []bool{false, true} {
			name := map[bool]string{false: "rejected", true: "accepted"}[accepted] + "/" + map[bool]string{false: "live", true: "canceled while pending"}[ended]
			t.Run(name, func(t *testing.T) {
				r := publicDeferredFixture(t)
				original, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
				birth := submitPublicInvocation(t, r, start, nil)
				if ended {
					r.AbortInvocation(original.ID, context.Canceled)
				}
				decidePublicDeferred(t, r, birth, accepted)
				if r.InvocationValid(original.ID) == ended {
					t.Fatal("publication changed independently settled native authority")
				}

				if accepted && ended {
					notice := receivePublicCleanup(t, r)
					result := submitPublicInvocation(t, r, notice, map[string]any{"prompt": "accepted birth"})
					if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "canceled:1:accepted birth" {
						t.Fatalf("accepted terminal birth lost cleanup: %+v", result)
					}
					return
				}
				resume := submitManagerCommand(t, r, "resume", "")
				if accepted {
					decidePublicDeferred(t, r, resume, true)
				} else if resume.Err != nil || resume.Manifest != nil || len(resume.Effects) != 1 || resume.Effects[0].Argument != "false" {
					t.Fatalf("rejected birth retained a continuation: %+v", resume)
				}
				if !accepted {
					r.AbortInvocation(original.ID, context.Canceled)
					receipt := submitManagerCommand(t, r, "receipt", "")
					if receipt.Err != nil || len(receipt.Effects) != 1 {
						t.Fatalf("rejected birth receipt unavailable: %+v", receipt)
					}
					notice := InvocationStart{ID: strings.Replace(receipt.Effects[0].Argument, "lua.schedule.", "lua.cleanup.", 1), Delivery: InvocationCleanup}
					probe := submitPublicInvocation(t, r, notice, map[string]any{"prompt": "rejected birth"})
					if probe.Err != nil || probe.Manifest != nil || len(probe.Effects) != 0 {
						t.Fatalf("rejected birth left a cleanup obligation: %+v", probe)
					}
				}
				status := submitManagerCommand(t, r, "status", "")
				if status.Err != nil || len(status.Effects) != 1 || status.Effects[0].Argument != "0" {
					t.Fatal("birth publication executed cleanup without a delivery")
				}
			})
		}
	}
}

// TestPublicDeferredCancellationWaitsForPublication makes rejected cancellation retryable unless native authority ended
// independently.
func TestPublicDeferredCancellationWaitsForPublication(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		for _, ended := range []bool{false, true} {
			name := map[bool]string{false: "rejected", true: "accepted"}[accepted] + "/" + map[bool]string{false: "live", true: "canceled while pending"}[ended]
			t.Run(name, func(t *testing.T) {
				r := publicDeferredFixture(t)
				original, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
				decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
				cancellation := submitManagerCommand(t, r, "cancel", "")
				if !r.InvocationValid(original.ID) {
					t.Fatal("unaccepted cancellation settled its original request")
				}
				if ended {
					r.AbortInvocation(original.ID, context.Canceled)
				}
				decidePublicDeferred(t, r, cancellation, accepted)
				if !accepted && !ended {
					if !r.InvocationValid(original.ID) {
						t.Fatal("rejected cancellation settled a live request")
					}
					decidePublicDeferred(t, r, submitManagerCommand(t, r, "cancel", ""), true)
				}

				notice := receivePublicCleanup(t, r)
				result := submitPublicInvocation(t, r, notice, map[string]any{"prompt": "after cancellation"})
				if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "canceled:1:after cancellation" || r.InvocationValid(original.ID) {
					t.Fatalf("accepted cancellation did not settle and clean once: %+v", result)
				}
			})
		}
	}
}
