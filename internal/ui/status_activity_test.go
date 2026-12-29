package ui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func TestActivityUsesCurrentWorkAndApprovalState(t *testing.T) {
	for _, tt := range []struct {
		name   string
		state  conversation
		want   string
		active bool
	}{
		{"policy over proposal", conversation{policyCancel: func() {}, proposal: &proposal{}}, "checking command policy", true},
		{"judge over proposal", conversation{busy: true, phase: "checking the request", proposal: &proposal{}}, "checking the request", true},
		{"held stops busy", conversation{busy: true, held: &question{label: "command"}}, "command · waiting for approval", false},
		{"stopped hides stale work", conversation{busy: true, agentStopped: true, proposal: &proposal{}}, "", false},
		{"decision hides stale work", conversation{busy: true, popup: &menu{Kind: "overflow", Asks: &question{owner: "room"}}}, "", false},
		{"command output", conversation{busy: true, executing: true}, "running command", true},
		{"inline", conversation{calls: calling(&toolCall{})}, "running lookup", true},
		{"inline result", conversation{calls: calling(&toolCall{result: &toolReplyMsg{}})}, "", false},
		{"read approval", conversation{calls: calling(&toolCall{result: &toolReplyMsg{read: &fileRead{Path: "main.py", settle: func(decision) tea.Cmd { return nil }}}})}, "read main.py · waiting for approval", false},
		{"create approval", conversation{calls: calling(&toolCall{result: &toolReplyMsg{change: &fileChange{Path: "main.py", prepared: true}}})}, "create main.py · waiting for approval", false},
		{"edit approval", conversation{calls: calling(&toolCall{result: &toolReplyMsg{change: &fileChange{Path: "main.py", prepared: true, before: session.FileImage{State: session.FileState{Exists: true}}}}})}, "edit main.py · waiting for approval", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.state.activity(commandActivity{})
			if got.active != tt.active || got.text(&tt.state) != tt.want {
				t.Fatalf("activity=%q active=%t", got.text(&tt.state), got.active)
			}
		})
	}

	c := &conversation{busy: true, phase: "responding", streamSerial: 2}
	d := &draftStream{owner: c, serial: 2, sources: []draftSource{{name: "write", projection: draftProjection{subject: "main.py"}}}}
	c.drafts = d
	for _, state := range []string{"current", "thinking", "retrying", "old serial", "other owner", "complete"} {
		c.phase, d.serial, d.owner, d.status = "responding", 2, c, ""
		want := "responding"
		switch state {
		case "current":
			want = "preparing write · main.py"
		case "thinking", "retrying":
			c.phase, want = state, state
		case "old serial":
			d.serial = 1
		case "other owner":
			d.owner = &conversation{}
		case "complete":
			d.status = "complete"
		}
		if got := c.activity(commandActivity{}).text(c); got != want {
			t.Fatalf("%s: activity=%q, want %q", state, got, want)
		}
	}
}

func TestActivityRedactsBeforeBoundedDisplay(t *testing.T) {
	c := &conversation{Variables: variables.NewSnapshot([]variables.Entry{{Name: "PRIVATE", Value: "private-long-value"}}, nil)}
	for _, tt := range []struct{ name, raw, want string }{
		{"clip crossing secret", strings.Repeat("x", 220) + "private-long-value" + strings.Repeat("y", 50), "edit " + strings.Repeat("x", 220) + "wrai… · waiting for approval"},
		{"stable marker", "wraith::PRIVATE", "edit wraith::PRIVATE · waiting for approval"},
		{"controls", "\x1b[31mmain\n\t\u202e.py\xff", "edit main .py� · waiting for approval"},
		{"oversize", strings.Repeat("x", activitySourceBytes+1), "edit file · waiting for approval"},
		{"clusters", "xxxx" + strings.Repeat("界é", 100), "edit xxxx" + strings.Repeat("界é", 36) + "界… · waiting for approval"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := activitySource{prefix: "edit ", subject: tt.raw, suffix: " · waiting for approval", fallback: "file"}
			got := s.text(c)
			if len(got) > activityLabelBytes || !utf8.ValidString(got) || !strings.HasSuffix(got, s.suffix) || !strings.HasPrefix(got, s.prefix) || strings.Contains(got, "private-") {
				t.Fatalf("unsafe or misleading activity: %q", got)
			}
			if tt.want != "" && got != tt.want {
				t.Fatalf("activity=%q, want %q", got, tt.want)
			}
			if tt.name == "clusters" && strings.HasSuffix(strings.TrimSuffix(got, s.suffix), "e…") {
				t.Fatal("clipping split a grapheme")
			}
		})
	}
}

func TestActivityWaitsOnlyForCurrentOwnedJobs(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	a.Session.Messages = []session.Message{{Role: "user", Content: "request"}, {Role: "assistant", Content: "waiting"}}
	var ids []string
	for _, title := range []string{"first", "second", "stale"} {
		id := session.ID()
		ids = append(ids, id)
		record := runner.Record{ID: id, Session: a.Session.ID, Generation: a.generation, Title: title, AgentRequested: title != "first", Command: "fixture", Source: "extension:lookup", Directory: a.Directory}
		if title == "stale" {
			record.Generation = "earlier turn"
		}
		if err := a.jobs.StartTask(context.Background(), record, time.Minute, func(ctx context.Context, _ io.Writer) error {
			<-ctx.Done()
			return ctx.Err()
		}); err != nil {
			t.Fatal(err)
		}
		a.awaited[id] = time.Now()
	}

	if a.activeAnswer(a.commandActivity(a.conversation)) != 1 {
		t.Fatal("earlier user-owned job hid the assistant-waited answer")
	}

	for range 20 {
		status := a.statusSnapshot()
		if status["activity"] != "waiting for 2 jobs · first" || status["commands_running"] != 0 || status["commands_waited"] != 0 {
			t.Fatalf("unstable selection or wrong command counts: %+v", status)
		}
	}
	a.awaited[ids[0]] = time.Time{}
	if a.statusSnapshot()["activity"] != "waiting for second" {
		t.Fatal("detached job remained in activity")
	}
	delete(a.awaited, ids[1])
	if a.statusSnapshot()["activity"] != "" || a.statusSnapshot()["working"] != false || a.activeAnswer(a.commandActivity(a.conversation)) != -1 {
		t.Fatal("old generation revived current work")
	}
}

// calling is the queue of a turn that is at a call to a tool answered in place.
func calling(made *toolCall) []*pendingCall {
	return []*pendingCall{{Call: session.Call{Name: "lookup"}, taken: true, made: made}}
}
