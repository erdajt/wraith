package ui

import (
	"maps"
	"math"
	"slices"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
)

// chatRequest assembles one transport-independent request for budgeting and generation.
func (a *App) chatRequest(s session.Session, think any) ollama.Request {
	return ollama.Request{
		RunIDs: s.RunIDs(), Offers: a.offers(), OneCall: a.protocol() == "blocks",
		PrivateInventory: true, Directory: a.runDirectory(),
		Model: s.Model, Messages: contextual.Messages(s, a.systemPrompt()),
		Think: think, KeepAlive: a.Config.KeepAlive, Capabilities: append([]string(nil), a.Info.Capabilities...),
		Options: ollama.Options{Context: a.contextLimit(), Predict: a.Config.ReplyLimit, Temperature: a.Config.Temperature, Threads: a.Config.Threads},
	}
}

// offers is what the assistant may call: the tools of the application's own, then those of packages it may use here.
func (a *App) offers() []ollama.Offer {
	var offers []ollama.Offer
	for _, name := range slices.Sorted(maps.Keys(a.tools)) {
		offers = append(offers, a.tools[name].offer)
	}
	for _, offer := range ollama.Offers(a.pluginManifest.ToolCatalog) {
		if a.Session.Parent == "" || !slices.ContainsFunc(a.pluginManifest.Tools, func(d plugin.ToolDefinition) bool { return d.Own && d.Name == offer.Name }) {
			offers = append(offers, offer)
		}
	}
	return offers
}

// reserve is the room a reply must find in the context before a request is sent.
func (a *App) reserve() int {
	return ollama.Options{Context: a.contextLimit(), Predict: a.Config.ReplyLimit}.Reserve()
}

// chatBudget checks the prepared request while retaining conservative observed-token calibration.
func (a *App) chatBudget(s session.Session) (int, error) {
	input, err := a.Client.Estimate(a.chatRequest(s, nil))
	if err != nil {
		return 0, err
	}
	if s.Usage.InputEstimate > 0 && s.Usage.Prompt > s.Usage.InputEstimate {
		input = int(math.Ceil(float64(input) * float64(s.Usage.Prompt) / float64(s.Usage.InputEstimate)))
	}
	return input, provider.CheckContext(input, a.reserve(), a.contextLimit())
}

// countedPrompt is the system prompt with the tokens a request of this conversation adds on its way.
func (a *App) countedPrompt(s session.Session) (contextual.Prompt, error) {
	p, request := a.systemPrompt(), a.chatRequest(s, nil)
	if _, err := a.Client.Estimate(request); err != nil {
		return p, err
	}

	request.Messages = request.Messages[:1]
	alone, err := a.Client.Estimate(request)
	p.Added = alone - contextual.Estimate(request.Messages)
	return p, err
}

// chatUsed returns prepared usage for status displays, falling back only when request preparation fails.
func (a *App) chatUsed() int {
	used, err := a.chatBudget(a.Session)
	if used == 0 && err != nil {
		p := a.systemPrompt()
		p.User = a.chatInstructions()
		return contextual.Used(a.Session, p)
	}
	return used
}
