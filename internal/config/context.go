package config

import "maps"

// unsaidContext is the capacity assumed for a model whose provider has not said what it takes.
var unsaidContext = map[string]int{"ollama": 8192, "anthropic": 200000, "claude-cli": 200000, "codex-cli": 272000, "": 128000}

// ContextSet reports whether the configuration names a capacity for the model, so none is worked out for it.
func (c Config) ContextSet(model string) bool {
	p := c.Providers[c.Provider]
	return p.ModelContexts[model] > 0 || p.Context > 0 || p.Kind == "ollama" && c.Context > 0
}

// ContextFor resolves capacity: what the configuration names for the model, the provider or ollama, else what
// the model itself reports, else an assumption for the kind of provider.
func (c Config) ContextFor(model string, reported int) int {
	p := c.Providers[c.Provider]
	if capacity := p.ModelContexts[model]; capacity > 0 {
		return capacity
	}
	if p.Context > 0 {
		return p.Context
	}
	if p.Kind == "ollama" && c.Context > 0 {
		if reported > 0 {
			return min(c.Context, reported)
		}
		return c.Context
	}
	if reported > 0 {
		return reported
	}
	if capacity, ok := unsaidContext[p.Kind]; ok {
		return capacity
	}
	return unsaidContext[""]
}

// WithModelContext copies configuration with a context override for the selected model.
func (c Config) WithModelContext(model string, capacity int) Config {
	c.Providers = maps.Clone(c.Providers)
	p := c.Providers[c.Provider]
	p.ModelContexts = maps.Clone(p.ModelContexts)
	if p.ModelContexts == nil {
		p.ModelContexts = map[string]int{}
	}

	if capacity == 0 {
		delete(p.ModelContexts, model)
	} else {
		p.ModelContexts[model] = capacity
	}

	c.Providers[c.Provider] = p
	return c
}
