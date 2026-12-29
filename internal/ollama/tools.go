package ollama

import (
	"encoding/json"
	"slices"

	"github.com/erdajt/wraith/internal/modeltool"
)

type Tool struct {
	Type     string   `json:"type"`
	Function Function `json:"function"`
}

type Function struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// MaxCalls bounds the requests one answer may make.
const MaxCalls = 8

type CallDelta struct {
	Index     int
	Name      string
	Arguments string
}

type ActionError struct{ Problem string }

// Error describes a rejected native request without exposing its arguments.
func (e *ActionError) Error() string { return e.Problem }

// Offer is a tool the model may call in one request. Check holds arguments to its rules and returns them as they
// are kept.
type Offer struct {
	modeltool.Definition
	Check func(json.RawMessage) (json.RawMessage, error)
}

// Offers makes the tools of a catalog what a request offers, each with its schema as its rules.
func Offers(catalog *modeltool.Catalog) []Offer {
	var offers []Offer
	for _, definition := range catalog.Definitions() {
		offers = append(offers, Offer{Definition: definition, Check: func(arguments json.RawMessage) (json.RawMessage, error) {
			return arguments, catalog.Validate(definition.Name, arguments)
		}})
	}
	return offers
}

// Offered finds a tool of the request by name.
func (r Request) Offered(name string) (Offer, bool) {
	index := slices.IndexFunc(r.Offers, func(o Offer) bool { return o.Name == name })
	if index < 0 {
		return Offer{}, false
	}
	return r.Offers[index], true
}
