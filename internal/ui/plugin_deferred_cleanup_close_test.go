package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPublicCleanupRetriesCannotOutliveRuntime shuts down genuine pending cleanup without entering trusted Lua.
func TestPublicCleanupRetriesCannotOutliveRuntime(t *testing.T) {
	for _, replace := range []bool{false, true} {
		for _, discard := range []bool{false, true} {
			name := fmt.Sprintf("replacement=%t/disposal=%t", replace, discard)
			t.Run(name, func(t *testing.T) {
				marker := filepath.Join(t.TempDir(), "cleanup-ran")
				a, call := publicCleanupFixture(t, fmt.Sprintf(`wraith.fs.write(%q, "retired cleanup")`, marker))
				a.plugins.AbortInvocation(call.ID, context.Canceled)
				notice := publicCleanupNotice(t, a)
				release := fillAdmissionQueue(t, a)
				if discard {
					a.Config.Temperature = math.NaN()
				}
				_, pending := a.Update(notice)
				retry := awaitCleanupMessage(t, pending)
				if discard {
					if _, ok := retry.(pluginInvocationDiscardMsg); !ok {
						t.Fatalf("cleanup did not enter disposal retry: %T", retry)
					}
				} else if _, ok := retry.(pluginInvocationMsg); !ok {
					t.Fatalf("cleanup did not enter admission retry: %T", retry)
				}
				release()

				retired := a.plugins
				if replace {
					replacement := pluginFixture(t, "")
					a.plugins, a.pluginManifest = replacement.plugins, replacement.pluginManifest
					retired.Close()
				} else {
					a.Close()
				}
				_, next := a.Update(retry)
				if replace && next != nil {
					t.Fatal("old cleanup retry restarted a watcher after runtime replacement")
				}
				if next != nil && awaitCleanupMessage(t, next) != nil {
					t.Fatal("closed workspace delivered pending cleanup")
				}
				select {
				case <-retired.Done():
				case <-time.After(3 * time.Second):
					t.Fatal("retired runtime did not finish shutdown")
				}
				if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("retired cleanup entered trusted Lua: %v", err)
				}
			})
		}
	}
}
