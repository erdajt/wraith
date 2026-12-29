package contextual

import (
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestNoticesReachRequestsFramedAsUserContent sends application messages as user content inside the notification frame.
// a row saved with the user role and evidence by an older build travels exactly like a stored notice.
func TestNoticesReachRequestsFramedAsUserContent(t *testing.T) {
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
	saved.Messages[2].Role = "user"

	got := Messages(current, Prompt{})
	if !reflect.DeepEqual(got, Messages(saved, Prompt{})) || len(got) != 5 {
		t.Fatalf("an older evidence row travels differently from a notice: %+v", got)
	}
	for index, role := range []string{"system", "user", "assistant", "user", "user"} {
		if got[index].Role != role {
			t.Fatalf("message %d travels as %q", index, got[index].Role)
		}
	}
	if got[1].Content != "who am i" || got[2].Content != "checking" {
		t.Fatal("the user or the assistant was framed as a notification")
	}
	if got[3].Evidence == nil || got[3].Content != session.Frame(current.Messages[2].Content) || got[4].Content != session.Frame("the requested command was declined") {
		t.Fatalf("notices were not framed: %q, %q", got[3].Content, got[4].Content)
	}
}
