package contextual

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/session"
)

func TestOnlyExplicitWellFormedRequestsAreActionable(t *testing.T) {
	valid := "```wraith-run\n{\"command\":\"printf hello\",\"reason\":\"check output\"}\n```"
	request, err := RequestedCommand(valid)
	if err != nil || request.Command != "printf hello" {
		t.Fatalf("valid request: %v", err)
	}

	for _, text := range []string{valid + "\n" + valid, "```wraith-run\n{}\n```", "```wraith-run\n{\"command\":\"x\",\"reason\":\"y\",\"extra\":1}\n```"} {
		if _, err := RequestedCommand(text); err == nil {
			t.Fatalf("accepted malformed request %q", text)
		}
	}

	for _, text := range []string{"```sh\nprintf hello\n```", "explain commands", "```wraith-run\n{unfinished"} {
		if request, err := RequestedCommand(text); err != nil || request != nil {
			t.Fatal("ordinary text became a request")
		}
	}
}

func TestExecutionPolicyIsIsolatedFromCompaction(t *testing.T) {
	c := settled()
	s := session.New("test")
	if !strings.Contains(ForChat(s, c, "")[0].Content, AgentPrompt) {
		t.Fatal("agent policy missing")
	}

	c.Execution.Mode = "blocks"

	if !strings.Contains(ForChat(s, c, "")[0].Content, BlocksPrompt) {
		t.Fatal("blocks policy missing")
	}

	if strings.Contains(CompactPrompt, "wraith-run") || strings.Contains(AuditPrompt, "wraith-run") {
		t.Fatal("execution leaked into compaction")
	}

	if ChatUsed(s, c, "") <= Used(s, "") {
		t.Fatal("execution policy not budgeted")
	}
}

func TestContextBudgetCannotOverflowWithLargeCapacities(t *testing.T) {
	c := settled()
	c.Context = int(^uint(0) >> 1)
	c.ReplyLimit = c.Context

	if Fits(session.Session{}, c, "") == nil {
		t.Fatal("overflow allowed an impossible output reservation")
	}

	c.ReplyLimit = 2048

	if err := Fits(session.Session{}, c, ""); err != nil {
		t.Fatal(err)
	}
}

// TestARequestWrittenWithASlipIsTheRequestItNames covers the marker above a json fence and the wrong fence, and
// leaves an example in a fence of its own alone.
func TestARequestWrittenWithASlipIsTheRequestItNames(t *testing.T) {
	above := "I will check.\n\nwraith-run\n```json\n{\n  \"command\": \"pwd\",\n  \"reason\": \"see where we are\"\n}\n```\n"
	if request, err := RequestedCommand(OneFence(above)); err != nil || request == nil || request.Command != "pwd" {
		t.Fatalf("a marker above a json fence: %+v %v\n%s", request, err, OneFence(above))
	}
	tool := "```wraith-run\n{\"tool\":\"extension\",\"name\":\"inspect\",\"arguments\":{}}\n```\n"
	if request, err := RequestedTool(OneFence(tool)); err != nil || request == nil || request.Name != "inspect" {
		t.Fatalf("a tool object in the command fence: %+v %v", request, err)
	}
	ending := "I will look.\n\n```json\n{\"title\":\"Print working directory\",\"command\":\"pwd\",\"reason\":\"see where we are\"}\n```"
	if request, err := RequestedCommand(OneFence(ending)); err != nil || request == nil || request.Command != "pwd" {
		t.Fatalf("an answer that ends with the request object: %+v %v\n%s", request, err, OneFence(ending))
	}
	for _, kept := range []string{"```json\n{\"command\":\"pwd\",\"reason\":\"x\",\"shell\":\"zsh\"}\n```\n", "```json\n{\"command\":\"pwd\",\"reason\":\"x\"}\n```\nand this is what a request looks like.\n", "```json\n{\"command\":\"pwd\"}\n```\n", "```sh\nwraith-run\n```json\n{}\n```\n```\n", "the word is\nwraith-run\nand then prose\n"} {
		if OneFence(kept) != kept {
			t.Fatalf("an answer without a slip was rewritten:\n%s\n->\n%s", kept, OneFence(kept))
		}
	}
	if len(AgentPrompt) > 2000 || len(NativePolicy("agent", true)) > 2200 {
		t.Fatalf("the policy grew back: %d and %d bytes", len(AgentPrompt), len(NativePolicy("agent", true)))
	}
	c := config.Default()
	if said := ForChat(session.New("m"), c, "")[0].Content; !strings.Contains(said, "Limits of one turn: 150 calls to tools that answer at once, 4 commands running at once.") {
		t.Fatalf("manual mode states a limit on requests, or not the others:\n%s", said)
	}
	c.Execution.Mode = "auto"
	if said := ForChat(session.New("m"), c, "")[0].Content; !strings.Contains(said, "Limits of one turn: 150 requests, 150 calls to tools that answer at once, 4 commands running at once.") {
		t.Fatalf("the limits of a turn are not stated:\n%s", said)
	}
}
