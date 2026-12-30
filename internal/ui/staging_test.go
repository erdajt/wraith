package ui

import "testing"

// TestAPastedTextCannotRunBeforeTheUserSeesIt takes several lines only where the shell keeps them together.
func TestAPastedTextCannotRunBeforeTheUserSeesIt(t *testing.T) {
	command := "printf first\nprintf second"

	if _, err := pastedInput(command, false); err == nil {
		t.Fatal("unprotected multiline input accepted")
	}

	b, err := pastedInput(command, true)
	if err != nil || string(b) != "\x1b[200~"+command+"\x1b[201~" {
		t.Fatalf("bad bracketed input: %q %v", b, err)
	}

	for _, control := range []string{"\x1b[201~", "\r", "\x00"} {
		if _, err := pastedInput("printf x"+control, true); err == nil {
			t.Fatal("terminal control accepted")
		}
	}
}
