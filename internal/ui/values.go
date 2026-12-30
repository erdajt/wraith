package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/variables"
)

// a package has this long to say what the private values are, and is asked this often when they change meanwhile.
const (
	valuesTimeout = 10 * time.Second
	valuesRounds  = 5
)

var (
	errValuesUnknown = errors.New("the private values are not known yet")
	// errValuesAsked says that a package is being asked: whoever needs the values is called again when it answered.
	errValuesAsked = errors.New("waiting for the private values")
)

// providedValues is how a conversation stands with the package that provides its private values. fresh is used up by
// the request or the call that starts with them. stale says that something changed since, so that not even what was
// prepared with them may start. due asks again although nothing needs them yet.
type providedValues struct {
	session, source   string
	fresh, stale, due bool
	asking            *valuesQuestion
	failed            error
}

// valuesQuestion is a question to the package until it is answered. values and err may be read once done is closed.
type valuesQuestion struct {
	context context.Context
	cancel  context.CancelFunc
	began   time.Time
	rounds  int
	done    chan struct{}
	values  variables.Snapshot
	err     error
}

// end closes an open question for whoever waits for it beside the event loop, and takes what is known for old.
func (v *providedValues) end(values variables.Snapshot, err error) {
	if q := v.asking; q != nil {
		q.cancel()
		q.values, q.err = values, err
		close(q.done)
	}
	v.asking, v.fresh, v.stale = nil, false, true
}

// refreshVariables reports whether the private values are known, which are what the package last said for this
// conversation. where it has given none yet it is asked for them, so that the next try has some.
func (a *App) refreshVariables() error {
	a.openVariables()
	if a.Variables.Known() {
		return nil
	}
	a.provided.due = a.provided.asking == nil || a.provided.due
	return errValuesUnknown
}

// openVariables readies them where nothing is sent or filled in yet, so they may still be unknown. without a package
// that provides them there are none, and what one hid before stays hidden.
func (a *App) openVariables() {
	if a.pluginManifest.Standins == nil {
		if a.provided.session != "" || !a.Variables.Known() {
			none := variables.NewSnapshot(nil, nil).Within(a.hidden)
			a.provided.end(none, nil)
			a.provided = providedValues{}
			a.useVariables(none)
		}
		return
	}
	if a.provided.session != a.Session.ID {
		unknown := variables.Unknown(a.hidden)
		a.provided.end(unknown, errValuesUnknown)
		a.provided = providedValues{session: a.Session.ID, stale: true, due: true}
		a.useVariables(unknown)
	}
}

// useVariables gives the conversation its private values.
func (a *App) useVariables(values variables.Snapshot) {
	if a.onScreen() && !a.Variables.Equal(values) {
		a.resetMouseRows()
	}
	a.Variables = values
	client := *a.Client
	client.Variables = values
	a.Client = &client
}

// chatInstructions combines persistent instructions with what the assistant is told of the private values.
func (a *App) chatInstructions() string {
	return a.Instructions + a.Variables.Instructions()
}

// freshValues readies the private values for a request or a call that starts now. a package that provides them is
// asked again for each, and nothing starts before it answered. what went wrong is told whoever waits for the answer
// that did not come, and the next try asks anew.
func (a *App) freshValues() (tea.Cmd, error) {
	if a.pluginManifest.Standins == nil {
		return nil, nil
	}
	a.openVariables()
	switch v := &a.provided; {
	case v.failed != nil:
		return nil, v.failed
	case v.fresh && v.source == a.valuesSource():
		return nil, nil
	case v.asking != nil:
		return nil, errValuesAsked
	}
	cmd, err := a.askValues()
	if err != nil {
		return nil, a.valuesFailed(err)
	}
	return cmd, errValuesAsked
}

// openValues asks for the values of a conversation that was opened, and again after the package said they changed.
func (a *App) openValues() tea.Cmd {
	if a.demo || a.pluginManifest.Standins == nil {
		return nil
	}
	if a.openVariables(); !a.provided.due || a.provided.asking != nil {
		return nil
	}
	cmd, err := a.askValues()
	if err != nil {
		a.notice = a.valuesFailed(err).Error()
	}
	return cmd
}

// refreshValues takes every answer for old. one that is on its way is not used either: the question is put again. a
// conversation beside the screen asks when it needs them or is shown.
func (a *App) refreshValues() {
	for _, c := range a.conversations() {
		v := &c.provided
		v.fresh, v.stale, v.due = false, true, v.due || v.asking != nil || c == a.shown
	}
}

// valuesFailed ends a question without an answer and says why.
func (a *App) valuesFailed(err error) error {
	err = errors.New("private values: " + clean(a.Variables.Redact(err.Error())))
	a.provided.end(a.Variables, err)
	a.provided.due = false
	return err
}

// valuesAnswered asks for fresh values and returns what waits for them beside the event loop.
func (a *App) valuesAnswered() (tea.Cmd, func(context.Context) (variables.Snapshot, error)) {
	cmd, err := a.freshValues()
	question, values := a.provided.asking, a.Variables
	if !errors.Is(err, errValuesAsked) {
		return cmd, func(context.Context) (variables.Snapshot, error) { return values, err }
	}
	return cmd, func(ctx context.Context) (variables.Snapshot, error) {
		select {
		case <-question.done:
			return question.values, question.err
		case <-ctx.Done():
			return values, ctx.Err()
		}
	}
}

// valuesSource names who is asked. a package that was loaded again is another one.
func (a *App) valuesSource() string {
	p := a.pluginManifest.Standins
	return fmt.Sprintf("%p %s %d", a.plugins, p.Lease, p.Revision)
}

// askValues puts the question to the package. its answer, or why there is none, takes on what waits in the
// conversation. when something changed or the package was loaded again meanwhile, the question is put once more in the
// same time.
func (a *App) askValues() (tea.Cmd, error) {
	v := &a.provided
	if v.asking == nil {
		ctx, cancel := context.WithCancel(context.Background())
		v.asking = &valuesQuestion{context: ctx, cancel: cancel, began: time.Now(), done: make(chan struct{})}
	}
	v.due = false
	owner, source, question := a.conversation, a.valuesSource(), v.asking
	left := valuesTimeout - time.Since(question.began)
	if question.rounds++; question.rounds > valuesRounds || left < time.Millisecond {
		return nil, errors.New("they changed again and again while the package was asked")
	}

	data, _ := json.Marshal(map[string]string{"session": a.Session.ID, "parent": a.Session.Parent, "directory": a.runDirectory()})
	invocation, err := a.plugins.BeginInvocation(question.context, plugin.InvocationRequest{Binding: a.pluginManifest.Standins.Binding(), Data: data, Timeout: left})
	if err != nil {
		return nil, err
	}
	return a.awaitPackage(question.context, invocation, func(data json.RawMessage, err error) tea.Cmd {
		if owner.provided.asking != question || owner.ended {
			return nil
		}
		return a.within(owner, func() tea.Cmd { return a.settleValues(source, data, err) })
	}), nil
}

// settleValues acts on what the package said to the question that is open.
func (a *App) settleValues(source string, data json.RawMessage, err error) tea.Cmd {
	v := &a.provided
	if a.openVariables(); v.asking == nil {
		return a.advance()
	}
	if v.due || source != a.valuesSource() {
		cmd, again := a.askValues()
		if again == nil {
			return cmd
		}
		err = again
	}
	if err == nil {
		err = a.takeValues(data)
	}
	if err != nil {
		v.failed = a.valuesFailed(err)
		if a.onScreen() {
			a.notice = v.failed.Error()
			a.shellsWait(v.failed)
		}
		cmd := a.advance()
		v.failed = nil
		return cmd
	}

	v.end(a.Variables, nil)
	v.source, v.fresh, v.stale = source, true, false
	return a.advance()
}

// shellsWait says in every shell that waits for the private values why it has not started.
func (a *App) shellsWait(why error) {
	for _, p := range a.shells {
		if p.waits {
			p.Err = why.Error()
		}
	}
}

// launchWaiting starts the shells that were opened before the private values were known, once they are or no package
// provides them any more. where they cannot be read the shell says so.
func (a *App) launchWaiting() tea.Cmd {
	var cmds []tea.Cmd
	for id, p := range a.shells {
		if !p.waits || !a.onScreen() {
			continue
		}
		if a.openVariables(); a.Variables.Known() {
			cmds = append(cmds, a.launch(id, p))
		}
	}
	return tea.Batch(cmds...)
}

// takeValues reads what the package answered.
func (a *App) takeValues(data json.RawMessage) error {
	var said struct {
		Values []struct {
			Name string `json:"name"`
			Text string `json:"text"`
		} `json:"values"`
		Instructions string `json:"instructions"`
	}
	if plugin.ReadAnswer(data, &said) != nil {
		return errors.New("the package gave no valid answer")
	}
	entries := make([]variables.Entry, len(said.Values))
	for i, value := range said.Values {
		entries[i] = variables.Entry{Name: value.Name, Value: value.Text}
	}
	values, err := variables.Provided(entries, said.Instructions, a.hidden)
	if err != nil {
		return err
	}
	a.useVariables(values)
	return nil
}

// filledText is a text with the private values in it.
type filledText struct {
	Text string `json:"text"`
	Bare string `json:"bare,omitempty"`
}

// filledIn writes the private values into a text of a package: those the call it acts in was prepared with, or those
// of the conversation on screen. in shell source each is written as the word the shell has to read, and a bare name of
// one is pointed out.
func (a *App) filledIn(query plugin.WorkspaceQuery) (filled filledText, err error) {
	a.within(a.shown, func() tea.Cmd {
		err = a.refreshVariables()
		return nil
	})
	values := a.shown.Variables
	if c := a.askedIn(query.Invocation); c != nil && c.taken().prepared != nil {
		values, err = c.taken().prepared.variables, nil
	}
	if err != nil {
		return filled, err
	}

	text := query.Options.Text
	if editor.Extension(query.Options.Language) == ".sh" {
		filled.Bare = values.BareName(text)
		text, err = values.Shell(text)
	} else if _, err = values.Validate(text, true); err == nil {
		text, _ = values.Expand(text)
	}
	if err != nil {
		return filled, queryFailure{"refused", a.Variables.Redact(err.Error())}
	}
	filled.Text = text
	return filled, nil
}
