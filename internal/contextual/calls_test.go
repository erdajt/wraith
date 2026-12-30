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
		"I will look.\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"title\":\"list files\",\"command\":\"ls -la\",\"reason\":\"see <all>\"}}\n```\n":                                                                                                               {"I will look.", CommandTool, `{"title":"list files","command":"ls -la","reason":"see \u003call\u003e"}`},
		"I will look.\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"ls -la\",\"reason\":\"look\",\"notify\":true}}\n```\n":                                                                                                                             {"I will look.", CommandTool, `{"command":"ls -la","reason":"look","notify":true}`},
		"~~~wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"reason\":\"build\",\"command\":\"printf '```\\n'\",\"notify\":true}}\n~~~\n\nI will wait.":                                                                                                                     {"I will wait.", CommandTool, "{\"reason\":\"build\",\"command\":\"printf '```\\n'\",\"notify\":true}"},
		"wraith-tool {\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\",\"reason\":\"who\"}}":                                                                                                                                                                             {"", CommandTool, `{"command":"id","reason":"who"}`},
		"One.\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"a\",\"count\":1e2}}\n```\nTwo.":                                                                                                                                                                           {"One.\nTwo.", "lookup", `{"key":"a","count":1e2}`},
		"Not this:\n```text\nwraith-tool {\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"no\",\"reason\":\"example\"}}\n```\nBut this:\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"yes\",\"reason\":\"real\"}}\n```": {"Not this:\n```text\nwraith-tool {\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"no\",\"reason\":\"example\"}}\n```\nBut this:", CommandTool, `{"command":"yes","reason":"real"}`},
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\",\"reason\":\"who\"}}\n```\nLike this:\n```sh\nls":                                                                                                                                             {"Like this:\n```sh\nls", CommandTool, `{"command":"id","reason":"who"}`},
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\",\"reason\":\"who\"}}\n```\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":":                                                                  {"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":", CommandTool, `{"command":"id","reason":"who"}`},
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\",\"reason\":\"who\"}}\n```\nAs asked\nwraith-tool":                                                                                                                                             {"As asked\nwraith-tool", CommandTool, `{"command":"id","reason":"who"}`},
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
	run, tool := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\",\"reason\":\"who\"}}\n```\n", "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{}}\n```\n"
	for content, problem := range map[string]string{
		"Only words.\n":  "",
		"```sh\nls\n```": "",
		"Writing.\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"touch": "",
		run + run:   "one tool at a time",
		tool + tool: "one tool at a time",
		run + tool:  "one tool at a time",
		tool + "```wraith-tool\n{\"tool\":\"extension\"\n```\n":                             "not closed",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{}\n```": "not closed",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\n```":  "not closed",
		"```wraith-tool\n{\"name\":\"lookup\",\"arguments\":{}}\n```":                       "without its tool and name",
		"```wraith-tool\n{\"tool\":\"lookup\",\"arguments\":{}}\n```":                       "unknown tool",
		"```wraith-tool\n{\"tool\":\"task_output\",\"id\":\"abcdef\",\"offset\":4}\n```":    `"id", "offset" is not a field of the request`,
	} {
		text, call, err := Take(content)
		if text != content || call != nil || (err == nil) != (problem == "") || err != nil && !strings.Contains(err.Error(), problem) {
			t.Fatalf("%q was taken as %q and %+v: %v", content, text, call, err)
		}
	}
}

func TestOnlyExplicitWellFormedRequestsAreActionable(t *testing.T) {
	valid := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"printf hello\",\"reason\":\"check output\"}}\n```"
	request, err := askedCommand(valid)
	if err != nil || request.Command != "printf hello" {
		t.Fatalf("valid request: %v", err)
	}

	for _, text := range []string{valid + "\n" + valid, "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{}}\n```", "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"x\",\"reason\":\"y\",\"extra\":1}}\n```"} {
		if _, err := askedCommand(text); err == nil {
			t.Fatalf("accepted malformed request %q", text)
		}
	}

	for _, text := range []string{"```sh\nprintf hello\n```", "explain commands", "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{unfinished"} {
		if request, err := askedCommand(text); err != nil || request != nil {
			t.Fatal("ordinary text became a request")
		}
	}
}

// TestARequestWrittenWithASlipIsTheRequestItNames covers the marker above a json fence and an answer that ends with the
// request in a json fence, and leaves an example alone.
func TestARequestWrittenWithASlipIsTheRequestItNames(t *testing.T) {
	object := `{"tool":"extension","name":"inspect","arguments":{"path":"notes"}}`
	for _, slip := range []string{
		"I will check.\n\nwraith-tool\n```json\n" + object + "\n```\n",
		"I will look.\n\n```json\n" + object + "\n```",
	} {
		if request, err := askedTool(OneFence(slip)); err != nil || request == nil || request.Name != "inspect" {
			t.Fatalf("%q is %+v %v", OneFence(slip), request, err)
		}
	}
	for _, kept := range []string{
		"```json\n{\"command\":\"pwd\",\"reason\":\"x\"}\n```\n",
		"```json\n{\"tool\":\"extension\",\"name\":\"inspect\",\"shell\":\"zsh\"}\n```\n",
		"```json\n{\"tool\":\"extension\",\"name\":\"inspect\",\"arguments\":{\"path\":\"<file>\"}}\n```\n",
		"```json\n" + object + "\n```\nand this is what a request looks like.\n",
		"```sh\nwraith-tool\n```json\n{}\n```\n```\n",
		"the word is\nwraith-tool\nand then prose\n",
	} {
		if OneFence(kept) != kept {
			t.Fatalf("an answer without a slip was rewritten:\n%s\n->\n%s", kept, OneFence(kept))
		}
	}
}
