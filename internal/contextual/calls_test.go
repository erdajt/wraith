package contextual

import (
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// commandBlock is a request for a command as an answer without native calls writes it.
func commandBlock(command string) string {
	return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"" + command + "\",\"reason\":\"look\"}}\n```\n"
}

// TestACallSurvivesItsWayThroughText takes the call out of every form an answer writes one in, writes it back and
// takes it again: text and call stay what they were.
func TestACallSurvivesItsWayThroughText(t *testing.T) {
	for content, want := range map[string][3]string{
		"I will look.\n\n```wraith-run\n{\"title\":\"list files\",\"command\":\"ls -la\",\"reason\":\"see <all>\"}\n```\n":                                                        {"I will look.", CommandTool, `{"command":"ls -la","reason":"see \u003call\u003e","title":"list files"}`},
		"I will look.\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"ls -la\",\"reason\":\"look\",\"notify\":true}}\n```\n": {"I will look.", CommandTool, `{"notify":true,"command":"ls -la","reason":"look"}`},
		"~~~wraith-run\n{\"reason\":\"build\",\"command\":\"printf '```\\n'\",\"notify\":true}\n~~~\n\nI will wait.":                                                              {"I will wait.", CommandTool, "{\"notify\":true,\"command\":\"printf '```\\n'\",\"reason\":\"build\"}"},
		"wraith-run {\"command\":\"id\",\"reason\":\"who\"}":                                                                                                                      {"", CommandTool, `{"command":"id","reason":"who"}`},
		"One.\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"a\",\"count\":1e2}}\n```\nTwo.":                                               {"One.\nTwo.", "lookup", `{"key":"a","count":1e2}`},
		"```wraith-tool\n{\"tool\":\"poll\",\"id\":\"abcdef\",\"offset\":4}\n```":                                                                                                 {"", "task_output", `{"id":"abcdef","offset":4}`},
		"Such as:\n" + commandBlock("ssh <host>") + "Now:\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{}}\n```":                                    {"Such as:\n" + commandBlock("ssh <host>") + "Now:", "lookup", `{}`},
		"Not this:\n```text\nwraith-run {\"command\":\"no\",\"reason\":\"example\"}\n```\nBut this:\n```wraith-run\n{\"command\":\"yes\",\"reason\":\"real\"}\n```":               {"Not this:\n```text\nwraith-run {\"command\":\"no\",\"reason\":\"example\"}\n```\nBut this:", CommandTool, `{"command":"yes","reason":"real"}`},
		"```wraith-run\n{\"command\":\"id\",\"reason\":\"who\"}\n```\nLike this:\n```sh\nls":                                                                                      {"Like this:\n```sh\nls", CommandTool, `{"command":"id","reason":"who"}`},
		"```wraith-run\n{\"command\":\"id\",\"reason\":\"who\"}\n```\n```wraith-run\n{\"command\":":                                                                               {"```wraith-run\n{\"command\":", CommandTool, `{"command":"id","reason":"who"}`},
		"```wraith-run\n{\"command\":\"id\",\"reason\":\"who\"}\n```\nAs asked\nwraith-run":                                                                                       {"As asked\nwraith-run", CommandTool, `{"command":"id","reason":"who"}`},
	} {
		text, call, err := Take(content)
		if err != nil || call == nil || [3]string{text, call.Name, string(call.Arguments)} != want {
			t.Fatalf("%q was taken as %q and %+v: %v", content, text, call, err)
		}
		again, same, err := Take(Put(session.Message{Role: "assistant", Content: text, Call: call}))
		if err != nil || again != text || !reflect.DeepEqual(same, call) {
			t.Fatalf("%q came back as %q and %+v: %v", content, again, same, err)
		}
	}
}

// TestAnAnswerWithoutOneClearCallStaysText leaves the words of an answer alone and says what is wrong with a call
// that cannot be taken.
func TestAnAnswerWithoutOneClearCallStaysText(t *testing.T) {
	run, tool := "```wraith-run\n{\"command\":\"id\",\"reason\":\"who\"}\n```\n", "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{}}\n```\n"
	for content, problem := range map[string]string{
		"Only words.\n":  "",
		"```sh\nls\n```": "",
		"```wraith-run\n{\"command\":\"ssh <host>\",\"reason\":\"sign in\"}\n```": "",
		"Writing.\n```wraith-run\n{\"command\":\"touch":                           "",
		run + run:   "multiple commands",
		tool + tool: "one tool at a time",
		run + tool:  "one command or tool",
		tool + "```wraith-tool\n{\"tool\":\"extension\"\n```\n":                                                                                        "not closed",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{}\n```":                                                            "not closed",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\n```":                                                             "not closed",
		"```wraith-tool\n{\"name\":\"lookup\",\"arguments\":{}}\n```":                                                                                  `these three fields and nothing else: {"tool":"extension"`,
		"```wraith-tool\n{\"tool\":\"lookup\",\"arguments\":{}}\n```":                                                                                  `these three fields and nothing else: {"tool":"extension"`,
		"```wraith-run\n{\"command\":\"id\"}\n```":                                                                                                     "empty",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\"}}\n```":                                "empty",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"ssh <host>\",\"reason\":\"sign in\"}}\n```": "",
	} {
		text, call, err := Take(content)
		if text != content || call != nil || (err == nil) != (problem == "") || err != nil && !strings.Contains(err.Error(), problem) {
			t.Fatalf("%q was taken as %q and %+v: %v", content, text, call, err)
		}
	}
}
