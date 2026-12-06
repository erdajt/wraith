package contextual

import (
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestNoticesReachRequestsAsBefore keeps model requests identical whether a session stores notices or the older user rows.
func TestNoticesReachRequestsAsBefore(t *testing.T) {
	evidence := session.Evidence{ID: session.ID(), Kind: "result", Command: "id", Status: "done", Output: "uid=1000"}
	current := session.New("model")
	current.Messages = []session.Message{
		{Role: "user", Content: "who am i"},
		{Role: "assistant", Content: "checking"},
		evidence.Message(),
		{Role: "notice", Content: "the requested command was declined"},
		{Role: "tool", Content: "never part of a request"},
	}
	saved := current.Clone()
	saved.Messages[2].Role, saved.Messages[3].Role = "user", "user"

	got, want := Messages(current, ""), Messages(saved, "")
	if !reflect.DeepEqual(got, want) || len(got) != 5 {
		t.Fatalf("notices changed the request:\n%+v\n%+v", got, want)
	}
	for index, role := range []string{"system", "user", "assistant", "user", "user"} {
		if got[index].Role != role {
			t.Fatalf("message %d travels as %q", index, got[index].Role)
		}
	}
	if got[3].Evidence == nil || got[3].Content != current.Messages[2].Content {
		t.Fatal("notice lost its evidence or content on the way to the request")
	}
}
