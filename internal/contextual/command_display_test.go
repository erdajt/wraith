package contextual

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCommandDisplayPreservesReasonAndHidesTransport(t *testing.T) {
	raw := `{"command":"printf evidence","reason":"inspect local output"}`

	for _, content := range []string{"wraith-run " + raw, "```wraith-run\n" + raw + "\n```", "~~~wraith-run\n" + raw + "\n~~~"} {
		request, err := RequestedCommand(content)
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
		request, err := RequestedCommand(content)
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
		request, err := RequestedCommand("```wraith-run\n" + string(encoded) + "\n```")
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
	request, err := RequestedCommand(content)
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

		request, err := RequestedCommand(content)
		if err != nil || request != nil {
			t.Fatal("ordinary example became an execution request")
		}
	}

	visible := DisplayContent("```sh\nwraith-run {\"command\":\"unfinished")
	if strings.Contains(visible, "wraith-run") || !strings.Contains(visible, "incomplete") {
		t.Fatal("partial wrapper leaked")
	}
}
