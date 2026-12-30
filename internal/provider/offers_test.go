package provider

import (
	"encoding/json"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

// commandDefinition is the tool a package registers to run commands.
var commandDefinition = modeltool.Definition{
	Name: contextual.CommandTool, Description: "request one concrete shell command",
	Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command","reason"],"properties":{"title":{"type":"string","description":"three to six words naming the step; the user sees it while the command runs"},"command":{"type":"string"},"reason":{"type":"string"},"background":{"type":"boolean","description":"run it in the background"},"notify":{"type":"boolean","description":"run it in the background and be told only when it ends; overrides background"}}}`),
}

// offers is what a chat request offers: commands and the tools of a catalog.
func offers(catalog *modeltool.Catalog) []ollama.Offer {
	commands, err := modeltool.NewCatalog([]modeltool.Definition{commandDefinition})
	if err != nil {
		panic(err)
	}
	return append(ollama.Offers(commands), ollama.Offers(catalog)...)
}

var commandTools = []ollama.Tool{{Type: "function", Function: ollama.Function{Name: commandDefinition.Name, Description: commandDefinition.Description, Parameters: commandDefinition.Parameters}}}
