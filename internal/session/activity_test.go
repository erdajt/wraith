package session

import (
	"strings"
	"testing"
)

// TestActivityKeepsWhatMattersOnTheFoldedRow names the outcome, an error and withheld output in the headline.
func TestActivityKeepsWhatMattersOnTheFoldedRow(t *testing.T) {
	id := "3f2a1c9e0b7d4a6f8e1c2d3b"
	for want, evidence := range map[string]Evidence{
		"started job 3f2a1c9e · sleep 60 · output withheld":                     {ID: id, Kind: "started", Status: "starting", Command: "sleep  60\n", Hidden: true},
		"job 3f2a1c9e moved to the background · sleep 60":                       {ID: id, Kind: "started", Status: "running", Command: "sleep 60"},
		"job 3f2a1c9e timed out · sleep 60 · deadline":                          {ID: id, Kind: "finished", Status: "timed_out", ExitCode: -1, Command: "sleep 60", Error: "deadline"},
		"ran make · exit 2 · 1.5s":                                              {ID: id, Kind: "result", Status: "failed", ExitCode: 2, Command: "make", Error: "exit status 2", Stats: &OutputStats{ElapsedMS: 1520}},
		"job 3f2a1c9e failed · exit 2 · make":                                   {ID: id, Kind: "finished", Status: "failed", ExitCode: 2, Command: "make", Error: "exit status 2"},
		"ran nope · failed · fork/exec nope: no such file":                      {ID: id, Kind: "result", Status: "failed", ExitCode: -1, Command: "nope", Error: "fork/exec nope: no such file"},
		"ran make · cancelled by you":                                           {ID: id, Kind: "result", Status: "cancelled", Stopped: "user", ExitCode: -1, Command: "make", Error: "context canceled"},
		"searched job 3f2a1c9e · 3 matching lines":                              {ID: id, Kind: "output", Status: "completed", Page: &OutputPage{Lines: []OutputLine{{Number: 7, Text: "open"}}, Stats: OutputStats{MatchedLines: 3}}},
		"read job 3f2a1c9e · lines 5-5 of 9 · capture truncated":                {ID: id, Kind: "output", Status: "completed", Page: &OutputPage{Lines: []OutputLine{{Number: 5, Text: "x"}}, Stats: OutputStats{RetainedLines: 9}, Truncated: true}},
		"read job 3f2a1c9e · no lines":                                          {ID: id, Kind: "output", Status: "completed", Page: &OutputPage{}},
		"ran " + strings.Repeat("a", 71) + "… · exit 0":                         {ID: id, Kind: "result", Status: "completed", Command: strings.Repeat("a", 90)},
		"agent · map the lab · running":                                         {ID: id, Kind: "started", Status: "starting", Tool: "agent", Command: `agent {"prompt":"scan 10.0.0.0/24 and list hosts","description":"map the lab"}`},
		"send_message · stop and report · done":                                 {ID: id, Kind: "result", Status: "completed", Tool: "send_message", Command: `send_message {"interrupt":true,"message":"stop and report","to":"` + id + `"}`},
		"inspect · done · 2.3s":                                                 {ID: id, Kind: "result", Status: "completed", Tool: "inspect", Command: `inspect {"depth":2}`, Stats: &OutputStats{ElapsedMS: 2300}},
		"inspect · failed":                                                      {ID: id, Kind: "result", Status: "failed", ExitCode: 1, Tool: "inspect", Command: `inspect {"depth":2}`},
		"agent · " + strings.Repeat("b", 39) + "… · done":                       {ID: id, Kind: "result", Status: "completed", Tool: "agent", Command: `agent {"description":"` + strings.Repeat("b", 60) + `"}`},
		"ran true · exit 0":                                                     {ID: id, Kind: "result", Status: "completed", Command: "true", Stats: &OutputStats{ElapsedMS: 6}},
		"verify the file · cat hi · exit 0 · 1.2s":                              {ID: id, Kind: "result", Status: "completed", Title: "verify  the file", Command: "cat hi", Stats: &OutputStats{ElapsedMS: 1200}},
		"scan the lab · nmap -sV -p- " + strings.Repeat("9", 26) + "… · exit 1": {ID: id, Kind: "result", Status: "failed", ExitCode: 1, Title: "scan the lab", Command: "nmap -sV -p- " + strings.Repeat("9", 60)},
		"started job 3f2a1c9e · scan the lab · nmap -sV 10.0.0.5":               {ID: id, Kind: "started", Status: "starting", Title: "scan the lab", Command: "nmap -sV 10.0.0.5"},
		"ran echo {\"a\":1} · exit 0":                                           {ID: id, Kind: "result", Status: "completed", Command: `echo {"a":1}`},
	} {
		if got := evidence.Message().Activity().Headline; got != want {
			t.Errorf("headline %q, want %q", got, want)
		}
	}

	hidden := Evidence{ID: id, Kind: "result", Status: "completed", Command: "id", Output: "uid=0\n", Hidden: true}.Message().Activity()
	if strings.Contains(strings.Join(hidden.Detail, "\n"), "uid=0") {
		t.Fatalf("withheld output reached the row: %+v", hidden)
	}
	for output, told := range map[string]bool{"done\n": true, "done\nand more\n": false} {
		if got := (Evidence{ID: id, Kind: "reply", Status: "completed", Tool: "inspect", Command: "inspect", Output: output}).Message().Activity(); got.Told != told || got.Detail[0] != "done" {
			t.Errorf("%q: %+v", output, got)
		}
	}
	long := Message{Role: "notice", Content: "snapshot:\n" + strings.Repeat("row\n", 20)}.Activity()
	if long.Headline != "snapshot:" || len(long.Detail) != 20 {
		t.Fatalf("a long notice did not keep its rows under its first line: %+v", long)
	}
}

// TestBriefNamesAJobOnOneShortLine names a job by its title, a tool call by the tool and its subject, and any
// other command by its start.
func TestBriefNamesAJobOnOneShortLine(t *testing.T) {
	for want, got := range map[string]string{
		"scan the lab":                       Brief("scan  the\nlab", "", "nmap -sV 10.0.0.5"),
		"nmap -sV 10.0.0.5":                  Brief("", "", "nmap -sV\n10.0.0.5"),
		"agent · check ports":                Brief("ignored for a tool", "agent", `agent {"description":"check ports"}`),
		strings.Repeat("界", 95) + "…":        Brief("", "", strings.Repeat("界", 11000)),
		"a " + strings.Repeat("b", 93) + "…": Brief("", "", "a "+strings.Repeat("b", 500)),
	} {
		if got != want {
			t.Errorf("brief %q, want %q", got, want)
		}
	}
}
