package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// shown returns the transcript as plain text, one row per line.
func shown(a *App) string {
	rows := []string{}
	for _, row := range a.transcript(100) {
		rows = append(rows, strings.TrimRight(ansi.Strip(row.Text), " "))
	}
	return strings.Join(rows, "\n")
}

// TestToolCallsReadAsRowsInsideOneAnswer draws a poll and a waited command as rows under the answer that asked,
// keeps the answer under one header, and starts a new one for a reply to a later completion.
func TestToolCallsReadAsRowsInsideOneAnswer(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	job := "3f2a1c9e0b7d4a6f8e1c2d3b"
	page := session.OutputPage{Lines: []session.OutputLine{{Number: 1, Text: "22/tcp open"}, {Number: 2, Text: "80/tcp open"}}, Stats: session.OutputStats{RetainedLines: 412}}
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "scan the host"},
		{Role: "assistant", Content: "the scan is running, reading it.\n\n```wraith-tool\n{\"tool\":\"task_output\",\"id\":\"" + job + "\"}\n```\n"},
		session.Evidence{ID: job, Kind: "output", Status: "running", Page: &page}.Message(),
		{Role: "assistant", Content: "```wraith-tool\n{\"tool\":\"task_stop\",\"id\":\"" + job + "\"}\n```\n"},
		session.Evidence{ID: job, Kind: "result", Command: "nmap -sV 10.0.0.5", Status: "cancelled", Stopped: "model", ExitCode: -1, Output: strings.Repeat("line\n", 9)}.Message(),
		{Role: "assistant", Content: "two ports are open.", Interrupted: true},
		session.Evidence{ID: job, Kind: "finished", Command: "sleep 9", Status: "completed"}.Message(),
		{Role: "assistant", Content: "the other job is done."},
		{Role: "notice", Content: "request declined by the user"},
	}

	text := shown(a)
	for _, want := range []string{
		"◇ WRAITH  02\nthe scan is running, reading it.\n\n  ⎿ read job 3f2a1c9e · lines 1-2 of 412 · running · +2 lines\n\n  ⎿ ran nmap -sV 10.0.0.5 · cancelled by the assistant · exit -1 · +9 lines\n\n",
		"\ntwo ports are open.\ninterrupted\n\n  ⎿ job 3f2a1c9e finished · exit 0 · sleep 9\n\n◇ WRAITH  08\nthe other job is done.\n\n  ⎿ request declined by the user\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the transcript lacks %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"NOTICE", "[task_", "WRAITH  04", "WRAITH  06", "22/tcp", "    line", "untrusted evidence", "{\"stats\""} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("the transcript still shows %q:\n%s", unwanted, text)
		}
	}

	a.toggleThinking(2)
	if text = shown(a); !strings.Contains(text, "· running\n         1  22/tcp open\n         2  80/tcp open\n") || strings.Contains(text, "running · +2 lines") {
		t.Fatalf("the row did not unfold its page:\n%s", text)
	}
	a.toggleThinking(2)
	if strings.Contains(shown(a), "22/tcp") {
		t.Fatal("the row did not fold again")
	}

	p := a.Config.Palette()
	for _, row := range a.transcript(100) {
		plain := strings.TrimSpace(ansi.Strip(row.Text))
		if quiet := strings.Contains(row.Text, color(p.Muted, false)); plain == "the scan is running, reading it." && !quiet || plain == "the other job is done." && quiet {
			t.Fatalf("narration before a tool call and a conclusion are not told apart: %q", row.Text)
		}
	}

	other := a.Session.Messages[6]
	a.Session.Messages = append(a.Session.Messages, a.Session.Messages[3], session.Evidence{ID: "aaaaaaaaaaaaaaaaaaaaaaaa", Kind: "finished", Command: "true", Status: "completed"}.Message(), other)
	if text = shown(a); strings.Count(text, "[task_stop · command "+job+"]") != 1 {
		t.Fatalf("a request answered by another job's notice lost its label:\n%s", text)
	}

	a.selected = 2
	a.stepMessage(1)
	if a.selected != 4 {
		t.Fatalf("moving on from the read stopped at message %d, which draws nothing", a.selected+1)
	}
	a.stepMessage(-1)
	if a.selected != 2 {
		t.Fatalf("moving back stopped at message %d", a.selected+1)
	}
}
