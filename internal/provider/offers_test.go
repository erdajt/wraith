package provider

import (
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

// offers is what a chat request offers: a command and the tools of a catalog.
func offers(catalog *modeltool.Catalog) []ollama.Offer {
	return append([]ollama.Offer{contextual.CommandOffer()}, ollama.Offers(catalog)...)
}

var commandTools = []ollama.Tool{{Type: "function", Function: ollama.Function{Name: contextual.CommandTool, Description: contextual.CommandOffer().Description, Parameters: contextual.CommandOffer().Parameters}}}
