package ui

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func TestCommandNotificationRetainsDeliveryOwnership(t *testing.T) {
	for _, state := range []string{"later turn", "stopped", "cancelled", "resumed", "other session", "save failure"} {
		t.Run(state, func(t *testing.T) {
			a := fixture(t)
			a.generation, a.agentStopped = session.ID(), false
			r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: session.ID(), Notify: true, Status: "failed", ExitCode: 3, Finished: time.Now()}
			if state == "cancelled" {
				r.Status, r.StopCause = "cancelled", "user"
			}
			if err := a.history().Save(r); err != nil {
				t.Fatal(err)
			}
			if state == "resumed" {
				a.Config = a.Config.WithModelContext(a.Session.Model, 8192)
				a.Session.Directory = a.Directory
				if err := a.Store.Save(a.Session); err != nil {
					t.Fatal(err)
				}
				probe := a.resume(a.Session.ID)
				a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
					switch req.URL.Path {
					case "/api/tags":
						return response(`{"models":[]}`), nil
					case "/api/show":
						return response(`{}`), nil
					case "/api/generate":
						return response(`{"done":true}`), nil
					}
					return nil, fmt.Errorf("unexpected probe request: %s", req.URL.Path)
				})
				a.Update(probe())
				if a.loading || !a.connected {
					t.Fatalf("resume probe failed: %s", a.notice)
				}
				if !a.agentStopped || a.generation != "" || a.Session.ID != r.Session {
					t.Fatalf("resume failed: %s", a.notice)
				}
			}
			seen := requests(a)
			a.reconcileJobs()
			if state == "stopped" {
				a.stopAgent("user")
			}
			if state == "other session" {
				a.Session = session.New("other")
			}
			root := a.Store.Root
			if state == "save failure" {
				a.Store.Root = filepath.Join(t.TempDir(), "blocked")
				if err := os.WriteFile(a.Store.Root, nil, 0600); err != nil {
					t.Fatal(err)
				}
				a.deliverRuns()
				drain(t, a)
				if len(*seen) != 0 || len(a.Session.DeliveredRuns) != 0 || len(a.pendingRuns) != 1 || a.receiptSession != "" {
					t.Fatal("failed save lost completion or started a call")
				}
				a.Store.Root, a.owedAfter = root, time.Time{}
			}
			a.deliverRuns()
			drain(t, a)
			a.reconcileJobs()
			a.deliverRuns()
			drain(t, a)
			want := 0
			if state == "later turn" || state == "save failure" {
				want = 1
			}
			if len(*seen) != want {
				t.Fatalf("wrong continuation count: %d", len(*seen))
			}
			if state == "other session" {
				if len(a.Session.Messages) != 0 || len(a.pendingRuns) != 1 {
					t.Fatal("completion crossed session ownership")
				}
			} else if len(a.Session.DeliveredRuns) != 1 || len(a.Session.Messages) != want+1 || a.Session.Messages[0].Evidence == nil || a.Session.Messages[0].Evidence.ID != r.ID {
				t.Fatalf("completion was not stored exactly once: %+v, %s", a.Session, a.notice)
			}
		})
	}
}
