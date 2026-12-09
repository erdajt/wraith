package provider

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// TestThinkingSentAsTextIsShownAsThinking takes what a model wraps in think tags out of the answer, as it is written
// and in the reply that is kept, and leaves a tag an answer only mentions alone.
func TestThinkingSentAsTextIsShownAsThinking(t *testing.T) {
	for _, tt := range []struct {
		name               string
		pieces             []string
		thinking, answered string
	}{
		{"tags cut across pieces", []string{"\n<th", "ink>weigh", " it</th", "ink>\n\nthe ", "answer"}, "weigh it", "the answer"},
		{"a tag the answer mentions", []string{"use ", "<think> to", " reason"}, "", "use <think> to reason"},
		{"a reply cut inside its thinking", []string{"<think>half a thou", "ght"}, "half a thought", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var events strings.Builder
			for _, piece := range tt.pieces {
				events.WriteString(`data: {"choices":[{"delta":{"content":` + strconv.Quote(piece) + "}}]}\n\n")
			}
			events.WriteString("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			c := config.Default()
			c.Provider = "openai"
			client := New(c)
			client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) { return response(events.String()), nil })

			var thinking, answered string
			result, err := client.Chat(context.Background(), ollama.Request{Model: "served", Messages: []session.Message{{Role: "user", Content: "question"}}, Options: ollama.Options{Predict: 64, Context: 4096}}, func(piece ollama.Response) {
				thinking += piece.Message.Thinking
				answered += piece.Message.Content
			})
			if err != nil || result.Message.Thinking != tt.thinking || result.Message.Content != tt.answered {
				t.Fatalf("kept %q and %q: %v", result.Message.Thinking, result.Message.Content, err)
			}
			if strings.TrimSpace(thinking) != tt.thinking || answered != tt.answered {
				t.Fatalf("written %q and %q", thinking, answered)
			}
		})
	}
}
