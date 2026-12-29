package contextual

import (
	"testing"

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

// TestWhatEachFeatureSaysComesBeforeTheUser writes the sections, then the instructions of the provider and of the user,
// and counts them with what the request adds.
func TestWhatEachFeatureSaysComesBeforeTheUser(t *testing.T) {
	s := session.New("test")
	s.Pins = []string{"a pin"}
	p := Prompt{Sections: []string{"one", "", "two"}, Provider: "three", User: "four", Added: 1000}
	want := System + "\n\none\n\ntwo\n\nProvider instructions:\nthree\n\nPersistent user instructions:\nfour\n\nExact user-pinned context:\n- a pin"
	if got := Messages(s, p)[0].Content; got != want {
		t.Fatalf("got\n%s", got)
	}
	if used := Used(s, p); used != Estimate(Messages(s, p))+1000 {
		t.Fatalf("%d tokens", used)
	}
}

func TestContextBudgetCannotOverflowWithLargeCapacities(t *testing.T) {
	c := settled()
	c.Context = int(^uint(0) >> 1)
	c.ReplyLimit = c.Context

	if Fits(session.Session{}, c, Prompt{}) == nil {
		t.Fatal("overflow allowed an impossible output reservation")
	}

	c.ReplyLimit = 2048

	if err := Fits(session.Session{}, c, Prompt{}); err != nil {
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
}
