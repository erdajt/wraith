package ui

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoginWaitsForTheBrowserAndTakesItsAnswer opens a sign-in, shows where it is, and takes a refusal from the
// browser without leaving anything behind. profiles that take no sign-in say what they take.
func TestLoginWaitsForTheBrowserAndTakesItsAnswer(t *testing.T) {
	a := fixture(t)
	path := filepath.Join(t.TempDir(), "clipboard")
	a.Config.Clipboard = []string{"/bin/sh", "-c", `cat > "$1"`, "copy", path}
	firstCopy := a.copyText("keep register", false)
	opened := ""
	before := openBrowser
	openBrowser = func(address string) error { opened = address; return nil }
	t.Cleanup(func() { openBrowser = before })

	cmd := a.runCommand("login")
	if cmd == nil || a.popup == nil || a.popup.Title != signInTitle || a.signIn == nil || !strings.HasPrefix(opened, "https://auth.openai.com/api/accounts/authorize?") {
		t.Fatalf("login did not open a sign-in: %q %q", a.notice, opened)
	}
	asked, _ := url.Parse(opened)
	query := asked.Query()
	if query.Get("agent_name_hint") != "Wraith" || query.Get("client_id") != "dynamic_agent_client" {
		t.Fatalf("the sign-in asked for the wrong things: %v", query)
	}
	_, copyURL := a.Update(firstCopy())
	if copyURL == nil {
		t.Fatal("sign-in did not queue its URL behind the active copy")
	}
	a.Update(copyURL())
	clipboard, err := os.ReadFile(path)
	if err != nil || string(clipboard) != opened || string(a.Prompt.Register) != "keep register" || a.notice != "waiting for the chatgpt sign-in" {
		t.Fatalf("sign-in clipboard changed register or notice: %v", err)
	}
	response, err := http.Get(query.Get("redirect_uri") + "?" + url.Values{"error": {"access_denied"}, "state": {query.Get("state")}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	a.Update(cmd())
	if a.popup != nil || a.signIn != nil || a.notice != "the chatgpt sign-in was declined in the browser" {
		t.Fatalf("a declined sign-in was not taken: %q", a.notice)
	}

	if cmd := a.runCommand("login anthropic"); cmd != nil || !strings.Contains(a.notice, "ant auth login") {
		t.Fatalf("anthropic's own sign-in was not named: %q", a.notice)
	}
	if cmd := a.runCommand("login ollama"); cmd != nil || !strings.Contains(a.notice, "not a sign-in") {
		t.Fatalf("a profile without a sign-in: %q", a.notice)
	}
	cmd = a.runCommand("logout")
	if cmd == nil {
		t.Fatalf("logout did not run: %q", a.notice)
	}
	if a.Update(cmd()); a.notice != "not signed in to chatgpt: run /login" {
		t.Fatalf("a profile that is not signed in: %q", a.notice)
	}
}
