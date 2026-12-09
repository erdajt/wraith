package ui

import (
	"context"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/chatgpt"
	"github.com/erdajt/wraith/internal/provider"
)

type signedInMsg struct {
	Record chatgpt.Record
	Err    error
	Name   string
	Serial uint64
	First  bool
}

type signedOutMsg struct {
	Err       error
	Name      string
	Confirmed bool
}

const signInTitle = "continue with chatgpt"

// openBrowser hands an address to the user's browser.
var openBrowser = func(address string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, address).Start()
}

// signInProfile names the profile a sign-in is for: the one asked for, the one in use, or the first that takes one.
func (a *App) signInProfile(arg string) (string, bool) {
	name := arg
	if name == "" {
		name = a.Config.Provider
		if a.Config.Providers[name].Kind != "chatgpt" && a.Config.Providers[name].Kind != "anthropic" {
			var takes []string
			for profile, p := range a.Config.Providers {
				if p.Kind == "chatgpt" {
					takes = append(takes, profile)
				}
			}
			if slices.Sort(takes); len(takes) > 0 {
				name = takes[0]
			}
		}
	}
	p, known := a.Config.Providers[name]
	switch {
	case !known:
		a.notice = "unknown provider: " + name
	case p.Kind == "chatgpt":
		return name, true
	case p.Kind == "anthropic":
		a.notice = "anthropic signs in outside wraith: run `ant auth login` in a shell, or set a key"
	case strings.HasSuffix(p.Kind, "-cli"):
		a.notice = name + " uses the sign-in of its own program"
	default:
		a.notice = name + " takes a key or nothing, not a sign-in"
	}
	return "", false
}

// login starts a sign-in with chatgpt in the browser and waits for its answer beside whatever else goes on.
// the address goes to the clipboard alone, so the user's register keeps what they yanked.
func (a *App) login(arg string) tea.Cmd {
	name, ok := a.signInProfile(arg)
	if !ok {
		return nil
	}
	account, err := provider.Account(name, a.Paths.Data, nil)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	if a.signIn != nil {
		a.signIn.Close()
	}
	attempt, err := account.Begin("Wraith")
	if err != nil {
		a.notice = "sign-in could not start: " + err.Error()
		return nil
	}
	a.signIn = attempt
	a.signInSerial++
	serial := a.signInSerial

	said := "the browser opens for the sign-in."
	if err := openBrowser(attempt.URL); err != nil {
		said = "no browser could be opened from here."
	}
	a.showText("help", signInTitle, said+" the address is on the clipboard too, for a browser of your choosing:\n\n"+attempt.URL+"\n\nonce you agree there, requests of the "+name+" profile use your chatgpt plan. what wraith may use of it is yours to see and limit at "+chatgpt.Usage+"\n\nthis closes when the answer arrives. esc closes it sooner; the sign-in is waited for five minutes all the same.")
	wait := func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		record, first, err := attempt.Wait(ctx)
		return signedInMsg{Serial: serial, Name: name, Record: record, First: first, Err: err}
	}
	a.notice = "waiting for the chatgpt sign-in"
	argv := slices.Clone(a.Config.Clipboard)
	if len(argv) == 0 {
		return wait
	}
	copied := func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(attempt.URL)
		_ = cmd.Run()
		return nil
	}
	return tea.Batch(copied, wait)
}

// signedIn takes the answer of the sign-in that is still the one waited for.
func (a *App) signedIn(m signedInMsg) tea.Cmd {
	if m.Serial != a.signInSerial {
		return nil
	}
	a.signIn = nil
	if a.popup != nil && a.popup.Title == signInTitle {
		a.popup = nil
	}
	who := m.Record.Email
	if who == "" {
		who = "your account"
	}
	switch {
	case m.Err != nil:
		a.notice = m.Err.Error()
		return nil
	case !m.Record.Plan():
		a.notice = "signed in as " + who + ", without leave to use the chatgpt plan · /login again and allow it"
		return nil
	case m.First && a.popup == nil:
		a.showText("help", "you're using your chatgpt plan", "requests of the "+m.Name+" profile now use the chatgpt plan of "+who+".\n\nwhat wraith may use of it is yours to see and limit at "+chatgpt.Usage+"\n\n/provider "+m.Name+" switches to it · /logout "+m.Name+" signs out · esc closes")
	}
	a.notice = "signed in to chatgpt as " + who
	if a.Config.Provider != m.Name {
		a.notice += " · /provider " + m.Name + " uses it"
		return nil
	}
	return a.later("probe", "the model of "+m.Name, false, a.probe)
}

// logout ends a profile's chatgpt session and forgets its tokens.
func (a *App) logout(arg string) tea.Cmd {
	name, ok := a.signInProfile(arg)
	if !ok {
		return nil
	}
	account, err := provider.Account(name, a.Paths.Data, nil)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	a.notice = "signing out of chatgpt"
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		confirmed, err := account.SignOut(ctx)
		return signedOutMsg{Name: name, Confirmed: confirmed, Err: err}
	}
}

// signedOut says how a sign-out ended.
func (a *App) signedOut(m signedOutMsg) {
	switch {
	case m.Err != nil:
		a.notice = m.Err.Error()
	case m.Confirmed:
		a.notice = m.Name + " is signed out of chatgpt"
	default:
		a.notice = m.Name + " is signed out here; openai did not confirm it · disconnect wraith in chatgpt's settings to be sure"
	}
}
