package ui

import "strings"

// withhold lets nothing go to a model for a reason, or lets it go again without one.
func (a *App) withhold(reason string) {
	reason, _, _ = strings.Cut(reason, "\n")
	a.withheldFor.Store(&reason)
}

// withheld says why nothing may go to a model now. workers that send ask it too.
func (a *App) withheld() string {
	if reason := a.withheldFor.Load(); reason != nil {
		return *reason
	}
	return ""
}

// refusesToSend tells the user why nothing is sent, if nothing is. the draft is theirs to keep, so the ways out are
// commands typed beside it.
func (a *App) refusesToSend() bool {
	reason := a.withheld()
	if reason != "" && a.pluginManifest.Installing {
		a.notice = "nothing is sent yet · " + clean(scriptFault(reason))
	} else if reason != "" {
		a.notice = "nothing is sent · try :reload or :bare · " + clean(scriptFault(reason))
	}
	return reason != ""
}
