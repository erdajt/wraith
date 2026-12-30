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

// TestToolCallsReadAsRowsInsideOneAnswer draws a read an older build stored and a waited command as rows under the
// answer that asked, and keeps everything the assistant writes until the user speaks again under one header.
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
		"⠳⢶⠞ WRAITH  02\nthe scan is running, reading it.\n  ⎿ read job 3f2a1c9e · lines 1-2 of 412 · running · +2 lines\n  ⎿ ran nmap -sV 10.0.0.5 · cancelled by the assistant · +9 lines\n\n",
		"\ntwo ports are open.\ninterrupted\n  ⎿ job 3f2a1c9e finished · exit 0 · sleep 9\n\nthe other job is done.\n  ⎿ request declined by the user\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the transcript lacks %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"NOTICE", "[tool ·", "WRAITH  03", "WRAITH  04", "WRAITH  06", "WRAITH  08", "22/tcp", "    line", "untrusted evidence", "{\"stats\""} {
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
		for _, written := range []string{"scan the host", "the scan is running, reading it.", "two ports are open.", "the other job is done."} {
			if plain == written && strings.Contains(row.Text, color(p.Muted, false)) {
				t.Fatalf("a message is drawn like thinking: %q", row.Text)
			}
		}
	}

	other := a.Session.Messages[6]
	a.Session.Messages = append(a.Session.Messages, a.Session.Messages[3], session.Evidence{ID: "aaaaaaaaaaaaaaaaaaaaaaaa", Kind: "finished", Command: "true", Status: "completed"}.Message(), other)
	if text = shown(a); strings.Count(text, "[tool · task_stop]") != 1 {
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

// TestAnAgentRunReadsAsOneAnswer draws a run that starts an agent, waits for it and checks its work: one header,
// one row for each call with its outcome, and no request repeated above the row that answers it.
func TestAnAgentRunReadsAsOneAnswer(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	agent, check := "5cb0f92d0ef3f8d8b1cab09d", "d190c41990900f3bd68dfb3c"
	call := `agent {"description":"create hi file","prompt":"create a file named hi"}`
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "have an agent create hi, then check it"},
		{Role: "assistant", Content: "starting an agent.\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"agent\",\"arguments\":{\"description\":\"create hi file\",\"prompt\":\"create a file named hi\"}}\n```\n"},
		session.Evidence{ID: agent, Kind: "started", Status: "starting", Tool: "agent", Command: call}.Message(),
		{Role: "assistant", Content: "waiting for its report."},
	}
	if text := shown(a); !strings.Contains(text, "⠳⢶⠞ WRAITH  02\nstarting an agent.\n  ⎿ agent · create hi file · running\n\nwaiting for its report.\n") || strings.Contains(text, "[tool") {
		t.Fatalf("a running agent is not one row under the text that started it:\n%s", text)
	}

	a.Session.Messages = append(a.Session.Messages,
		session.Evidence{ID: agent, Kind: "result", Status: "completed", Tool: "agent", Command: call, Output: "created hi\n", Stats: &session.OutputStats{ElapsedMS: 10700}}.Message(),
		saved("checking.\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"cat hi\",\"reason\":\"verify the file\"}}\n```\n"),
		session.Evidence{ID: check, Kind: "result", Status: "completed", Command: "cat hi", Output: "hello\n", Stats: &session.OutputStats{ElapsedMS: 6}}.Message(),
		session.Message{Role: "assistant", Content: "it holds:\n\n```\nhello\n```"},
		session.Message{Role: "user", Content: "thanks"},
		session.Message{Role: "assistant", Content: "to see it again:\n\n```sh\ncat hi\n```\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"rm hi\",\"reason\":\"tidy up\"}}\n```\n"},
	)
	text := shown(a)
	want := "⠳⢶⠞ WRAITH  02\nstarting an agent.\n\nwaiting for its report.\n  ⎿ agent · create hi file · done · 10.7s · +1 line\n\nchecking.\n  ⎿ ran cat hi · exit 0 · +1 line\n\nit holds:\n\n╭─\n│ hello\n╰"
	if !strings.Contains(text, want) || !strings.Contains(text, "◇ YOU  03\nthanks\n\n⠳⢶⠞ WRAITH  04\nto see it again:") {
		t.Fatalf("the run does not read as one answer:\n%s", text)
	}
	for _, unwanted := range []string{"running", "[tool", "reason: verify the file", "│ cat hi\n╰────────────────────────────────────────\n\nreason: verify", "WRAITH  05", "0s"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("the transcript still shows %q:\n%s", unwanted, text)
		}
	}
	if !strings.Contains(text, "block 2 · enter opens\n│ rm hi") || !strings.Contains(text, "reason: tidy up") {
		t.Fatalf("a request waiting for an answer is not shown:\n%s", text)
	}

	a.toggleThinking(6)
	if text = shown(a); !strings.Contains(text, "  ⎿ ran cat hi · exit 0\n    hello\n    reason: verify the file\n    job "+check[:8]+"\n\n") {
		t.Fatalf("the opened row lost the reason the request gave:\n%s", text)
	}
	blocks := suggested(a)
	if len(blocks) != 2 || blocks[0].(map[string]any)["first"] != "cat hi" || blocks[0].(map[string]any)["answer"] != 4 || blocks[1].(map[string]any)["first"] != "rm hi" {
		t.Fatalf("the suggested commands hold something that is not a command still to run: %+v", blocks)
	}
}

// TestJobIDInTheAssistantsWordsCarriesTheJobsName writes what a job is called beside the first mention of its
// id, and leaves ids in code, ids of nothing in this conversation and the user's own words as they are.
func TestJobIDInTheAssistantsWordsCarriesTheJobsName(t *testing.T) {
	scan, agent := "3f2a1c9e0123456789abcdef", "77aa00110123456789abcdef"
	messages := []session.Message{
		{Role: "user", Content: "what is 3f2a1c9e doing?"},
		session.Evidence{ID: scan, Kind: "started", Status: "running", Title: "scan *the* lab", Command: "nmap -sV 10.0.0.5"}.Message(),
		session.Evidence{ID: agent, Kind: "started", Status: "running", Tool: "agent", Command: `agent {"description":"check ports"}`}.Message(),
		{Role: "assistant", Content: "job 3f2a1c9e still runs, and so does `77aa0011`. i will read 3f2a1c9e again.\n" +
			"`task_output 3f2a1c9e 10` reads it; deadbeef is not a job.\n```text\nid: 77aa0011\n```\nthe full id is " + scan + "."},
	}
	want := "job **scan \\*the\\* lab** `3f2a1c9e` still runs, and so does **agent · check ports** `77aa0011`. i will read 3f2a1c9e again.\n" +
		"`task_output 3f2a1c9e 10` reads it; deadbeef is not a job.\n```text\nid: 77aa0011\n```\nthe full id is " + scan + "."
	if got := display(messages, 3); got != want {
		t.Fatalf("display:\n%s\nwant:\n%s", got, want)
	}
	if got := display(messages, 0); got != "what is 3f2a1c9e doing?" {
		t.Fatalf("the user's words were rewritten: %s", got)
	}
	alone := []session.Message{messages[1], {Role: "assistant", Content: "the full id is " + scan + "."}}
	if got := display(alone, 1); got != "the full id is **scan \\*the\\* lab** `3f2a1c9e`." {
		t.Fatalf("a full id was not named: %s", got)
	}
}

// TestAnOpenedRowSaysOnlyWhatItsHeadlineDoesNot opens a row to its output, its job and nothing the reader knows
// already: the directory is named only for a command that ran somewhere commands do not run now, and a failure
// is not said a second time in the words of the error.
func TestAnOpenedRowSaysOnlyWhatItsHeadlineDoesNot(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.Config.Terminal.Directory = "/srv/lab"
	id := "3f2a1c9e0b7d4a6f8e1c2d3b"
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "look"},
		session.Evidence{ID: id, Kind: "result", Command: "ls", Status: "completed", Directory: "/srv/lab", Output: "a\n"}.Message(),
		session.Evidence{ID: id, Kind: "result", Command: "ls", Status: "failed", ExitCode: 2, Error: "exit status 2", Directory: "/tmp/other", Output: "b\n"}.Message(),
	}
	a.toggleThinking(1)
	a.toggleThinking(2)
	want := "  ⎿ ran ls · exit 0\n    a\n    job 3f2a1c9e\n  ⎿ ran ls · exit 2\n    b\n    job 3f2a1c9e\n    directory: /tmp/other\n"
	if text := shown(a); !strings.Contains(text, want) {
		t.Fatalf("the opened rows:\n%s", text)
	}
}

// TestAWrappedRowHangsUnderItsText keeps the rows a long row or list item wraps onto under the text they
// continue, and a cursor on one of them finds its place again when the conversation is drawn anew.
func TestAWrappedRowHangsUnderItsText(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "look"},
		{Role: "assistant", Content: "- " + strings.Repeat("word ", 12)},
		session.Evidence{ID: "3f2a1c9e0b7d4a6f8e1c2d3b", Kind: "result", Command: "grep -rn " + strings.Repeat("word ", 9), Status: "completed", Output: strings.Repeat("line ", 12)}.Message(),
	}
	a.toggleThinking(2)
	var text []string
	rows := a.transcript(40)
	for _, row := range rows {
		text = append(text, strings.TrimRight(ansi.Strip(row.Text), " "))
	}
	want := "• word word word word word word word\n  word word word word word\n  ⎿ ran grep -rn word word word word\n    word word word word word · exit 0\n    line line line line line line line\n    line line line line line\n    job 3f2a1c9e"
	if got := strings.Join(text, "\n"); !strings.Contains(got, want) {
		t.Fatalf("the wrapped rows:\n%s", got)
	}
	for i, row := range rows {
		if row.Indent == 0 {
			continue
		}
		if at, column, found := anchorAt(rows, i, row.Indent+3).locate(rows); !found || at != i || column != row.Indent+3 {
			t.Fatalf("a cursor on the hung row %d landed on row %d, column %d", i, at, column)
		}
		if at, column, _ := anchorAt(rows, i, 0).locate(rows); at != i || column != row.Indent {
			t.Fatalf("a cursor in the indent of row %d landed on row %d, column %d", i, at, column)
		}
	}
}
