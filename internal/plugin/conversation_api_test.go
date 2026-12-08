package plugin

import (
	"strings"
	"testing"
)

// TestConversationRunIsStagedOncePerInvocation validates the request before the host sees it.
func TestConversationRunIsStagedOncePerInvocation(t *testing.T) {
	for source, want := range map[string]string{
		`wraith.conversations.run(ctx.invocation.id,{prompt="look around",label="scout",fork=true})`:                     "",
		`wraith.conversations.run(ctx.invocation.id,{prompt="  "})`:                                                      "requires a prompt",
		`wraith.conversations.run("0123456789abcdef01234567",{prompt="go"})`:                                             "does not belong",
		`wraith.conversations.run(ctx.invocation.id,{prompt="go",resume="two\nlines"})`:                                  "resume names an agent in one printable line",
		`wraith.conversations.run(ctx.invocation.id,{prompt="go",resume="0123456789abcdef01234567",fork=true})`:          "keeps its label",
		`wraith.conversations.run(ctx.invocation.id,{prompt="go",interrupt=true})`:                                       "only a resumed conversation",
		`wraith.conversations.run(ctx.invocation.id,{prompt="go",model="other"})`:                                        "unknown field",
		`local id=ctx.invocation.id wraith.conversations.run(id,{prompt="a"}) wraith.conversations.run(id,{prompt="b"})`: "already runs",
	} {
		r := openTestRuntime(t, `wraith.providers.register("custom",{models=function() end,show=function() end,chat=function(ctx) `+source+` end})`)
		call, start := beginTestInvocation(t, r, `{}`)
		pending, err := r.SubmitInvocation(start, nil, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if want != "" {
			if result.Err == nil || !strings.Contains(result.Err.Error(), want) {
				t.Fatalf("%s: got %v, want %q", source, result.Err, want)
			}
			continue
		}
		request, ok := result.Effects[0].Data.(ConversationRequest)
		if result.Err != nil || len(result.Effects) != 1 || !ok || result.Effects[0].Argument != call.ID || request.Label != "scout" || !request.Fork {
			t.Fatalf("the run was not staged for the host: %+v", result)
		}
		if original, err := r.InvocationStart(call.ID); err != nil || string(original.Data) != `{}` {
			t.Fatalf("the host cannot read what the invocation was started with: %+v %v", original, err)
		}
	}
}
