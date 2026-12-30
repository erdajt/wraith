package contextual

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCommandDisplayPreservesReasonAndHidesTransport(t *testing.T) {
	raw := `{"command":"printf evidence","reason":"inspect local output"}`

	for _, content := range []string{"wraith-run " + raw, "```wraith-run\n" + raw + "\n```", "~~~wraith-run\n" + raw + "\n~~~"} {
		request, err := storedCommand(content)
		if err != nil || request == nil || request.Command != "printf evidence" {
			t.Fatalf("request: %+v %v", request, err)
		}

		visible := DisplayContent(content)
		if strings.Contains(visible, "wraith-run") || !strings.Contains(visible, "reason: inspect local output") || !strings.Contains(visible, "```sh\nprintf evidence") {
			t.Fatalf("display: %s", visible)
		}
	}
}

func TestPlaceholderRequestsStaySuggestions(t *testing.T) {
	for _, command := range []string{"nmap <TARGET_IP_OR_HOST>", "curl https://YOUR_HOST", "ping {{target}}"} {
		content := `wraith-run {"command":"` + command + `","reason":"inspect the supplied target"}`
		request, err := storedCommand(content)
		if err != nil || request != nil {
			t.Fatalf("placeholder became actionable: %s", command)
		}

		if !strings.Contains(DisplayContent(content), command) {
			t.Fatal("suggestion disappeared")
		}
	}
}

// TestLiteralMarkupIsNotAPlaceholder runs commands whose angle brackets and braces are their own data.
func TestLiteralMarkupIsNotAPlaceholder(t *testing.T) {
	for _, command := range []string{
		`docker ps --format '{{.Names}}'`,
		`docker ps --format {{.Names}}`,
		`sort <input.txt >output.txt`,
		`mysql lab <dump.sql 2>err.log`,
		`grep -rn '<title>' site/`,
		`curl "http://lab.test/?q=<script>alert(1)</script>"`,
		`curl -d 'name={{7*7}}' http://lab.test/render`,
		`curl -d "user={{name}}" http://lab.test/render`,
		"cat > page.html <<EOF\n<html>\n<body>{{title}}</body>\nEOF",
		`echo \<b\>`,
	} {
		encoded, err := json.Marshal(CommandRequest{Command: command, Reason: "inspect the lab"})
		if err != nil {
			t.Fatal(err)
		}
		request, err := storedCommand("```wraith-run\n" + string(encoded) + "\n```")
		if err != nil || request == nil || request.Command != command {
			t.Fatalf("a literal was taken for a placeholder: %s (%v)", command, err)
		}
	}
	for _, command := range []string{"nmap <target>", "nmap -sV <target-ip> -p <PORT>", "ping {{ target }}", `curl "https://YOUR_HOST"`, `echo 'a' <host>`} {
		if !unfilled(command) {
			t.Fatalf("a template slot was taken for a literal: %s", command)
		}
	}
}

func TestOrdinaryFencesCannotSmuggleRequests(t *testing.T) {
	content := "```text\nwraith-run {\"command\":\"printf x\",\"reason\":\"example\"}\n```"
	request, err := storedCommand(content)
	if err != nil || request != nil {
		t.Fatal("example became a request")
	}

	if strings.Contains(DisplayContent("```wraith-run\n{\"command\":\"unfinished"), "wraith-run") {
		t.Fatal("streaming wrapper leaked")
	}
}

func TestWrappedSuggestionsDisplayOnlyCommandAndReason(t *testing.T) {
	for _, fence := range []string{"```sh", "```text", "~~~bash"} {
		content := "before\n" + fence + "\nwraith-run {\"command\":\"printf x\",\"reason\":\"example\"}\n" + fence[:3] + "\nafter"
		visible := DisplayContent(content)
		if strings.Contains(visible, "wraith-run") || strings.Contains(visible, "{\"command\"") || !strings.Contains(visible, "reason: example") || !strings.Contains(visible, "printf x") || !strings.HasSuffix(visible, "after") {
			t.Fatalf("wrapper leaked or content lost: %s", visible)
		}

		request, err := storedCommand(content)
		if err != nil || request != nil {
			t.Fatal("ordinary example became an execution request")
		}
	}

	visible := DisplayContent("```sh\nwraith-run {\"command\":\"unfinished")
	if strings.Contains(visible, "wraith-run") || !strings.Contains(visible, "incomplete") {
		t.Fatal("partial wrapper leaked")
	}
}

// TestARequestThatWasNotTakenIsShownAsWhatItSaid draws a request with a surplus brace or a missed block name as
// the command and the fields it holds, with the reason it was not run, instead of its JSON.
func TestARequestThatWasNotTakenIsShownAsWhatItSaid(t *testing.T) {
	for name, test := range map[string]struct{ content, want string }{
		"surplus braces in a command request": {
			"checking.\n\n```wraith-run\n{\"command\":\"cat hi\",\"reason\":\"verify one line\",\"title\":\"verify first line\"}}}\n```\n",
			"checking.\n\nrequest not run: action request has trailing data: the object is complete, and 2 closing braces follow it; remove them\n\n```sh\ncat hi\n```\n\n- title: verify first line\n- reason: verify one line\n",
		},
		"surplus braces in a tool request": {
			"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"agent\",\"arguments\":{\"prompt\":\"run\\none command\",\"description\":\"create hi\"}}}}\n```\n",
			"request not run: action request has trailing data: the object is complete, and 2 closing braces follow it; remove them\n\n- tool: agent\n- description: create hi\n- prompt: run one command\n",
		},
		"a block with a missed name": {
			"```wraith_run\n{\"command\":\"cat hi\",\"reason\":\"look\"}\n```\n",
			"request not run: the block is named wraith_run, and a request is named wraith-run\n\n```sh\ncat hi\n```\n\n- reason: look\n",
		},
		"a tool of older builds that has a name": {
			"```wraith-tool\n{\"tool\":\"poll\",\"name\":\"x\"}\n```\n",
			"request not run: unknown tool\n\n- tool: x\n",
		},
		"nothing that can be read": {
			"```wraith-run\nnot an object\n```\n",
			"[invalid command request; nothing was run]\n",
		},
	} {
		if got := DisplayContent(test.content); got != test.want {
			t.Errorf("%s:\n%q", name, got)
		}
	}
}

// TestACommandLooksTheSameInEitherBlock shows a command in the block of every tool as one in the block of its own that
// earlier versions wrote, taken, answered or wrong.
func TestACommandLooksTheSameInEitherBlock(t *testing.T) {
	for _, arguments := range []string{`{"command":"ls -la","reason":"look"}`, `{"command":"ls -la"}`} {
		own := "Looking.\n\n```wraith-run\n" + arguments + "\n```\n"
		tool := "Looking.\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + arguments + "}\n```\n"
		if DisplayContent(own) != DisplayContent(tool) || DisplayAnswered(own) != DisplayAnswered(tool) || strings.Contains(DisplayContent(tool), "wraith-tool") {
			t.Fatalf("the blocks are shown as\n%s\nand\n%s", DisplayContent(own), DisplayContent(tool))
		}
	}
	if example := commandBlock("ssh <host>"); DisplayAnswered(example) != DisplayContent(example) {
		t.Fatalf("an example is gone once a call beside it is answered: %q", DisplayAnswered(example))
	}
	if shown := DisplayContent("```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"comm"); shown != "[command request is incomplete]\n" {
		t.Fatalf("an unfinished command is shown as %q", shown)
	}
}
