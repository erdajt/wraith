package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestOpenAINativeArgumentsStreamIntoOneApprovalRequest(t *testing.T) {
	t.Parallel()
	c := config.Default()
	c.Provider = "openai"
	profile := c.Providers[c.Provider]
	profile.ActionProtocol = "native"
	c.Providers[c.Provider] = profile
	client := New(c)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	previewed, written := make(chan struct{}), make(chan struct{})
	opened := false
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if opened {
			return nil, errors.New("unexpected repair of valid native request")
		}
		opened = true
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body["tools"]) == 0 || body["parallel_tool_calls"] != nil {
			t.Fatal("missing serialized tool contract")
		}
		reader, writer := io.Pipe()
		stop := context.AfterFunc(r.Context(), func() { reader.CloseWithError(r.Context().Err()) })
		go func() {
			defer close(written)
			defer stop()
			defer writer.Close()
			if _, err := io.WriteString(writer, "data: "+`{"choices":[{"index":0,"delta":{"content":"checking\n","tool_calls":[{"index":0,"id":"call_one","type":"function","function":{"name":"request_com","arguments":"{\"command\":\"printf "}}]}}]}`+"\n\n"); err != nil {
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-previewed:
			}
			_, err := io.WriteString(writer, "data: "+`{"choices":[{"index":0,"delta":{"content":"ready to ask\n","tool_calls":[{"index":0,"function":{"name":"mand","arguments":"ready\",\"reason\":\"check\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			if err != nil && r.Context().Err() == nil {
				t.Error(err)
			}
		}()
		result := response("")
		result.Body = reader
		return result, nil
	})
	var streamed, ordinary, reconciled strings.Builder
	tails := 0
	var drafts [][]ollama.CallDelta
	result, err := client.ChatWithRepair(ctx, ollama.Request{ExecutionMode: "agent"}, func(update StreamUpdate) {
		if len(update.Chunk.Calls) != 0 {
			t.Error("unvalidated call was emitted")
		}
		streamed.WriteString(update.Chunk.Message.Content)
		if update.Reconciled {
			tails++
			reconciled.WriteString(update.Chunk.Message.Content)
			if len(update.Chunk.Drafts) != 0 || update.Retry != 0 {
				t.Error("reconciliation carried a draft or retry")
			}
		} else {
			ordinary.WriteString(update.Chunk.Message.Content)
		}
		if len(update.Chunk.Drafts) > 0 {
			drafts = append(drafts, update.Chunk.Drafts)
			if len(drafts) == 1 {
				close(previewed)
			}
		}
	})
	cancel()
	select {
	case <-written:
	case <-time.After(time.Second):
		t.Fatal("stream writer did not stop")
	}
	if len(drafts) != 2 || !slices.Equal(drafts[0], []ollama.CallDelta{{Index: 0, Name: "request_com", Arguments: `{"command":"printf `}}) || !slices.Equal(drafts[1], []ollama.CallDelta{{Index: 0, Name: "mand", Arguments: `ready","reason":"check"}`}}) || len(result.Drafts) != 0 {
		t.Fatalf("draft fragments changed or were delayed until completion: %+v, %v", drafts, err)
	}
	request, decodeErr := contextual.RequestedCommand(result.Message.Content)
	if err != nil || decodeErr != nil || request == nil || request.Command != "printf ready" || streamed.String() != result.Message.Content {
		t.Fatalf("streamed call failed: %+v, %v, %v", result, err, decodeErr)
	}
	if tails != 1 || ordinary.String() != "checking\nready to ask\n" || !strings.HasPrefix(reconciled.String(), "\n\n```wraith-run\n") || ordinary.String()+reconciled.String() != result.Message.Content {
		t.Fatalf("normalization lost stream origin: ordinary=%q reconciled=%q tails=%d", ordinary.String(), reconciled.String(), tails)
	}

	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Messages []struct {
				Role, Content string
				ID            string `json:"tool_call_id"`
				Calls         []struct {
					ID, Type string
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		called, answered := body.Messages[len(body.Messages)-2], body.Messages[len(body.Messages)-1]
		if len(called.Calls) != 1 || called.Calls[0].Type != "function" || called.Calls[0].Function.Name != "request_command" || called.Calls[0].Function.Arguments != `{"command":"printf ready","reason":"check"}` {
			t.Errorf("the call was not sent back as a call: %+v", called)
		}
		if answered.Role != "tool" || answered.ID == "" || answered.ID != called.Calls[0].ID || answered.Content != "ready" {
			t.Errorf("wraith's answer was not sent as the call's result: %+v", answered)
		}
		return response("data: " + `{"choices":[{"index":0,"delta":{"content":"done"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"), nil
	})
	history := []session.Message{{Role: "user", Content: "print it"}, result.Message, {Role: "user", Automated: true, Content: "ready"}}
	if _, err := client.ChatWithRepair(t.Context(), ollama.Request{ExecutionMode: "agent", Messages: history}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestOpenAINativeFailuresNeverReturnCalls(t *testing.T) {
	t.Parallel()
	first := "data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"one","function":{"name":"request_command","arguments":"{}"}}]}}]}` + "\n\n"
	oversize, err := json.Marshal(strings.Repeat("x", modeltool.MaxArguments))
	if err != nil {
		t.Fatal(err)
	}
	for _, tail := range []string{
		"",
		"data: " + `{"choices":[{"finish_reason":"length"}]}` + "\n\ndata: [DONE]\n\n",
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"two"}]}}]}` + "\n\n",
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"two","function":{"arguments":"rejected-id"}}]}}]}` + "\n\n",
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"index":2,"function":{"arguments":"rejected-order"}}]}}]}` + "\n\n",
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":` + string(oversize) + `}}]}}]}` + "\n\n",
		"data: " + `{"error":{"message":"failed"}}` + "\n\n",
		"data: " + `{"choices":[{"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\ndata: " + `{"choices":[{"delta":{"content":"late"}}]}` + "\n\n",
	} {
		api := &API{Config: config.DefaultProviders()["openai"], HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) { return response(first + tail), nil })}}
		var drafts []ollama.CallDelta
		result, err := api.OpenAI(t.Context(), ollama.Request{Tools: contextual.ActionTools("agent")}, func(chunk ollama.Response) {
			if len(chunk.Calls) != 0 {
				t.Fatal("unvalidated call was emitted")
			}
			drafts = append(drafts, chunk.Drafts...)
		})
		if err == nil || len(result.Calls) > 0 || !slices.Equal(drafts, []ollama.CallDelta{{Index: 0, Name: "request_command", Arguments: "{}"}}) {
			t.Fatalf("failed stream returned a call or emitted rejected fragments: %v", err)
		}
	}
	api := &API{Config: config.DefaultProviders()["openai"], HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return response(strings.Replace(first, `"index":0`, `"index":-1`, 1)), nil
	})}}
	result, err := api.OpenAI(t.Context(), ollama.Request{Tools: contextual.ActionTools("agent")}, func(chunk ollama.Response) {
		if len(chunk.Calls)+len(chunk.Drafts) > 0 {
			t.Fatal("negative call index was emitted")
		}
	})
	if err == nil || len(result.Calls) > 0 {
		t.Fatal("negative call index was accepted")
	}
}

// TestSeveralNativeCallsOfOneAnswerComeInTheirOrder makes the first call the answer's request and keeps the
// others, each a request of its own, for after it. outside agent mode one answer still makes one request.
func TestSeveralNativeCallsOfOneAnswerComeInTheirOrder(t *testing.T) {
	t.Parallel()
	c := config.Default()
	c.Provider = "openai"
	profile := c.Providers[c.Provider]
	profile.ActionProtocol, profile.APIKey = "native", "key"
	c.Providers[c.Provider] = profile
	client := New(c)
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var stream strings.Builder
		for _, event := range []string{
			`{"choices":[{"index":0,"delta":{"content":"two checks\n","tool_calls":[{"index":0,"id":"call_one","type":"function","function":{"name":"request_command","arguments":"{\"command\":\"printf one\","}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"reason\":\"first\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_two","type":"function","function":{"name":"request_command","arguments":"{\"command\":\"printf two\",\"reason\":\"second\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`[DONE]`,
		} {
			stream.WriteString("data: " + event + "\n\n")
		}
		return response(stream.String()), nil
	})
	request := ollama.Request{ExecutionMode: "agent", Options: ollama.Options{Predict: 256, Context: 100000}, Messages: []session.Message{{Role: "user", Content: "check both"}}}
	var drafts []ollama.CallDelta
	result, err := client.ChatWithRepair(t.Context(), request, func(update StreamUpdate) { drafts = append(drafts, update.Chunk.Drafts...) })
	if !slices.Equal(drafts, []ollama.CallDelta{
		{Index: 0, Name: "request_command", Arguments: `{"command":"printf one",`},
		{Index: 0, Arguments: `"reason":"first"}`},
		{Index: 1, Name: "request_command", Arguments: `{"command":"printf two","reason":"second"}`},
	}) {
		t.Fatalf("same-name calls lost their draft order: %+v", drafts)
	}
	first, firstErr := contextual.RequestedCommand(result.Message.Content)
	if err != nil || firstErr != nil || first == nil || first.Command != "printf one" || len(result.Further) != 1 || !strings.HasPrefix(result.Message.Content, "two checks") {
		t.Fatalf("the first call: %+v %v %v further=%v", first, err, firstErr, result.Further)
	}
	if second, err := contextual.RequestedCommand(result.Further[0]); err != nil || second == nil || second.Command != "printf two" {
		t.Fatalf("the second call: %+v %v", second, err)
	}
	request.ExecutionMode = "blocks"
	if _, err := client.Chat(t.Context(), request, nil); err == nil || !strings.Contains(err.Error(), "exactly one native action") {
		t.Fatalf("several calls outside agent mode: %v", err)
	}
}
