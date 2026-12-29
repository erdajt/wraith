package provider

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// TestAReplyIsGivenTheRoomTheContextHasLeft keeps a named limit, gives a reply with none what the input leaves
// of the context, and leaves a request with no context known as it is.
func TestAReplyIsGivenTheRoomTheContextHasLeft(t *testing.T) {
	for name, tc := range map[string]struct {
		options ollama.Options
		input   int
		want    int
	}{
		"a limit is kept":             {ollama.Options{Context: 32000, Predict: 512}, 1000, 512},
		"no limit takes what is left": {ollama.Options{Context: 32000}, 1000, 32000 - 128 - 1000 - 100},
		"never less than the reserve": {ollama.Options{Context: 32000}, 23000, 8000},
		"no context known":            {ollama.Options{}, 1000, 0},
	} {
		if got := replyRoom(tc.options, tc.input); got != tc.want {
			t.Errorf("%s: a reply was given %d tokens, not %d", name, got, tc.want)
		}
	}
	if ceiling := (&API{}).replyCeiling("unlisted", 180000); ceiling != unlistedReplyCeiling {
		t.Errorf("a model no list named was asked for %d tokens", ceiling)
	}
	listed := &API{Config: config.Provider{BaseURL: "https://listed.invalid"}}
	replyCeilings.Store("https://listed.invalid\x00big", 128000)
	if ceiling := listed.replyCeiling("big", 180000); ceiling != 128000 {
		t.Errorf("a listed model was asked for %d tokens, not its own ceiling", ceiling)
	}
	if ceiling := listed.replyCeiling("big", 4096); ceiling != 4096 {
		t.Errorf("room below the ceiling was not kept: %d", ceiling)
	}
}

// TestAReplyCutForLengthIsReturnedAsItStands sends a request with no limit the room that is left, and spends no
// corrective answer on a reply the provider cut, whether it stopped inside a fence or inside a native call.
func TestAReplyCutForLengthIsReturnedAsItStands(t *testing.T) {
	for name, stream := range map[string]string{
		"inside a fence":       `{"done":true,"done_reason":"length","message":{"role":"assistant","content":"half\n` + "```wraith-run\\n{\\\"command\\\":" + `"}}`,
		"inside a native call": `{"message":{"role":"assistant","content":"half","tool_calls":[{"function":{"name":"wraith_run_command","arguments":{"command":"printf"}}}]}}` + "\n" + `{"done":true,"done_reason":"length","message":{"role":"assistant","content":""}}`,
	} {
		t.Run(name, func(t *testing.T) {
			client := New(config.Default())
			calls, room := 0, 0
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				var sent ollama.Request
				if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
					t.Error(err)
				}
				calls, room = calls+1, sent.Options.Predict
				return response(stream + "\n"), nil
			})
			request := ollama.Request{Offers: offers(nil), Policy: contextual.Policy("agent"), Capabilities: []string{"tools"}, Messages: []session.Message{{Role: "user", Content: "write it"}}, Options: ollama.Options{Context: 16000}}
			result, err := client.ChatWithRepair(t.Context(), request, nil)
			if err != nil || calls != 1 || result.Reason != "length" || !strings.HasPrefix(result.Message.Content, "half") || len(result.Calls) != 0 {
				t.Fatalf("a cut reply was corrected or lost: %d calls, %v · %+v", calls, err, result)
			}
			if room <= request.Options.Reserve() || room >= request.Options.Context {
				t.Fatalf("the request named %d tokens for its reply in a context of %d", room, request.Options.Context)
			}
		})
	}
}
