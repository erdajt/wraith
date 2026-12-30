package provider

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

// offerTools writes what a request offers and how it is called: as functions, or as text for a model that writes its
// calls. private values may not stand in the description of a tool.
func (c *Client) offerTools(request ollama.Request, native, replayed bool) (string, []ollama.Tool, error) {
	if len(request.Offers) == 0 {
		return "", nil, nil
	}

	var tools []ollama.Tool
	var definitions []modeltool.Definition
	for _, offer := range request.Offers {
		tools = append(tools, ollama.Tool{Type: "function", Function: ollama.Function{Name: offer.Name, Description: offer.Description, Parameters: offer.Parameters}})
		definitions = append(definitions, offer.Definition)
		if c.Variables.Contains(offer.Name) {
			return "", nil, errors.New("private variable collides with the name of a tool; give it another value")
		}
		collides := fmt.Errorf("private variable collides with the description of the tool %s; give it another value", offer.Name)
		if c.Variables.Contains(offer.Description) {
			return "", nil, collides
		}
		_, err := modeltool.TransformArguments(offer.Parameters, func(value string) (string, error) {
			if c.Variables.Contains(value) {
				return "", collides
			}
			return value, nil
		})
		if err != nil {
			return "", nil, err
		}
	}

	form := contextual.CallForm(native, replayed)
	if native {
		return form, tools, nil
	}
	encoded, err := json.Marshal(definitions)
	return form + " Tools:\n" + string(encoded), nil, err
}

// validateArguments checks both symbolic and redacted values against the rules of a tool.
// the id of a known job travels as the id it is, as it does in the stored request.
func (c *Client) validateArguments(offer ollama.Offer, arguments json.RawMessage, request ollama.Request) error {
	if err := offer.Check(arguments); err != nil {
		return err
	}
	redacted, err := modeltool.TransformArguments(arguments, func(value string) (string, error) {
		if _, err := c.Variables.Validate(value, true); err != nil {
			return "", err
		}
		if contextual.TrackedID(request.RunIDs, value) {
			return value, nil
		}
		return c.Variables.Redact(value), nil
	})
	if err != nil {
		return err
	}
	return offer.Check(redacted)
}
