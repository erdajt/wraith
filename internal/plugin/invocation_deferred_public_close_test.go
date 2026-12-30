package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPublicRuntimeCloseDiscardsCleanupObligations waits for VM destruction before checking that trusted cleanup never
// ran.
func TestPublicRuntimeCloseDiscardsCleanupObligations(t *testing.T) {
	for _, issued := range []bool{false, true} {
		t.Run(map[bool]string{false: "held", true: "issued"}[issued], func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "cleanup-ran")
			r := openTestRuntime(t, fmt.Sprintf(`wraith.providers.register("deferred", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		wraith.invocation.defer(ctx.invocation.id, function() end, {
			cleanup = function()
				wraith.fs.write(%q, "must not run")
			end,
		})
	end,
})`, marker))
			original, start := beginTestInvocation(t, r, `{}`)
			decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
			var notice InvocationStart
			if issued {
				r.AbortInvocation(original.ID, context.Canceled)
				notice = receivePublicCleanup(t, r)
			}
			r.Close()
			select {
			case <-r.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("runtime did not finish closing its actor")
			}

			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("runtime close entered cleanup Lua: %v", err)
			}
			if r.InvocationValid(original.ID) {
				t.Fatal("closed runtime retained original native authority")
			}
			if issued {
				if pending, err := r.SubmitInvocation(notice, nil, r.Manifest().Config); !errors.Is(err, context.Canceled) || pending != nil {
					t.Fatalf("closed runtime admitted issued cleanup: %v", err)
				}
			}
		})
	}
}
