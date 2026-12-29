package provider

import (
	"errors"
	"fmt"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestBudgetMatchesPreparedTransportForEachProtocol(t *testing.T) {
	for _, kind := range []string{"ollama", "openai", "anthropic"} {
		for _, mode := range []string{"agent", "blocks"} {
			for _, capabilities := range [][]string{nil, {"tools"}} {
				t.Run(fmt.Sprint(kind, "/", mode, "/", capabilities), func(t *testing.T) {
					c := config.Default()
					c.Provider, c.Execution.Mode, c.ReplyLimit = kind, mode, 2048
					client := New(c)
					req := ollama.Request{Offers: offers(nil), OneCall: mode == "blocks", Policy: contextual.Policy(mode), PrivateInventory: true, Capabilities: capabilities, Messages: contextual.ForChat(session.New("test"), c, "preserve this fact"), Options: ollama.Options{Predict: c.ReplyLimit}}
					input, err := client.Estimate(req)
					if err != nil {
						t.Fatal(err)
					}
					req.Options.Context = input + c.ReplyLimit + 128
					_, prepared, err := client.privateRequest(req)
					if err != nil || !requestFits(prepared) {
						t.Fatalf("exact-fit request rejected: %v", err)
					}
					prepared.Options.Context--
					if requestFits(prepared) {
						t.Fatal("overflow accepted by transport")
					}
					var overflow *ContextError
					if err := CheckContext(input, c.ReplyLimit, prepared.Options.Context); !errors.As(err, &overflow) {
						t.Fatalf("missing typed overflow: %v", err)
					}
				})
			}
		}
	}
}
