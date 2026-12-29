package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/chatgpt"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
)

// toolSpace is the namespace wraith's tools are offered in, which is how this route takes function tools.
const toolSpace = "wraith"

// Account returns the chatgpt sign-in of a provider profile, kept under a data directory: the user's own
// where none is given.
func Account(name, data string, client *http.Client) (chatgpt.Account, error) {
	if data == "" {
		paths, err := config.Locations()
		if err != nil {
			return chatgpt.Account{}, err
		}
		data = paths.Data
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return chatgpt.Account{Directory: filepath.Join(data, "chatgpt"), Name: name, Endpoints: chatgpt.OpenAI, HTTP: client}, nil
}

// token returns the access token of the profile's sign-in, renewed when it is about to run out.
func (a *API) token(ctx context.Context) (string, error) {
	account, err := Account(a.Name, a.Data, a.HTTP)
	if err != nil {
		return "", err
	}
	return account.Token(ctx)
}

// planHints says what to do about the refusals openai documents for use of a chatgpt plan.
var planHints = map[string]string{
	"subscription_sharing_usage_limit_exceeded":   "the chatgpt plan's limit is reached for now; see " + chatgpt.Usage,
	"subscription_sharing_usage_unavailable":      "usage could not be checked; try again later",
	"subscription_sharing_user_unavailable":       "the account could not be looked up; try again later",
	"subscription_sharing_user_not_eligible":      "this account or workspace may not use its chatgpt plan here",
	"subscription_sharing_unsupported_capability": "the request used something this route does not take",
	"subscription_sharing_route_not_supported":    "this route does not serve chatgpt plan use",
	"subscription_sharing_invalid_user":           "run /login again",
}

// planError says what a refusal means to the user: the status, openai's code for it and what to do.
func planError(status int, code, message, parameter, request string) error {
	said := "chatgpt plan request failed"
	if status > 0 {
		said = fmt.Sprintf("chatgpt plan request returned http %d", status)
	}
	if code != "" {
		said += ": " + code[:min(len(code), 80)]
	}
	if parameter != "" {
		said += " (" + parameter[:min(len(parameter), 80)] + ")"
	}
	if hint := planHints[code]; hint != "" {
		said += "; " + hint
	} else if message = strings.Join(strings.Fields(message), " "); message != "" {
		said += "; " + message[:min(len(message), 300)]
	} else if status == http.StatusUnauthorized {
		said += "; run /login again"
	}
	if request != "" {
		said += " · request " + request[:min(len(request), 80)]
	}
	return errors.New(said)
}

// responsesError turns a failed call into planError's words. a refusal before the stream opens may carry only
// a detail, which is read as its message.
func responsesError(err error) error {
	var failed *responses.Error
	if err == nil || !errors.As(err, &failed) {
		return err
	}
	var body struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal([]byte(failed.RawJSON()), &body)
	message, request := failed.Message, ""
	if message == "" {
		message = body.Detail
	}
	if failed.Response != nil {
		request = failed.Response.Header.Get("x-request-id")
	}
	return planError(failed.StatusCode, failed.Code, message, failed.Param, request)
}

// Responses streams a reply from the responses api on the user's chatgpt plan, through openai's own sdk.
// the route keeps nothing between requests, so each one carries the whole conversation.
// the reasoning summary is asked for, or the model shows nothing; it comes in parts, each a paragraph of its own.
func (a *API) Responses(ctx context.Context, req ollama.Request, emit func(ollama.Response)) (ollama.Response, error) {
	result := ollama.Response{Message: session.Message{Role: "assistant"}}
	token, err := a.token(ctx)
	if err != nil {
		return result, err
	}

	var instructions []string
	var input responses.ResponseInputParam
	for _, m := range req.Messages {
		switch {
		case m.Role == "system":
			instructions = append(instructions, m.Content)
		case m.Call == nil && m.Role == "assistant":
			input = append(input, responses.ResponseInputItemParamOfMessage(m.Content, responses.EasyInputMessageRoleAssistant))
		case m.Call == nil:
			input = append(input, responses.ResponseInputItemParamOfMessage(m.Content, responses.EasyInputMessageRoleUser))
		case m.Role == "tool":
			output := responses.ResponseInputItemParamOfFunctionCallOutput(m.Content)
			output.OfFunctionCallOutput.CallID = param.NewOpt(m.Call.ID)
			input = append(input, output)
		default:
			if strings.TrimSpace(m.Content) != "" {
				input = append(input, responses.ResponseInputItemParamOfMessage(m.Content, responses.EasyInputMessageRoleAssistant))
			}
			arguments := string(m.Call.Arguments)
			if !json.Valid(m.Call.Arguments) {
				arguments = "{}"
			}
			called := responses.ResponseInputItemParamOfFunctionCall(arguments, m.Call.ID, m.Call.Name)
			called.OfFunctionCall.Namespace = param.NewOpt(toolSpace)
			input = append(input, called)
		}
	}
	if req.Format != nil {
		instructions = append(instructions, "Return a single valid JSON object without markdown fences.")
	}

	params := responses.ResponseNewParams{Model: req.Model, Store: param.NewOpt(false), Input: responses.ResponseNewParamsInputUnion{OfInputItemList: input}}
	if text := strings.Join(instructions, "\n\n"); text != "" {
		params.Instructions = param.NewOpt(text)
	}
	if len(req.Tools) > 0 {
		space := responses.NamespaceToolParam{Name: toolSpace, Description: "what wraith can run and read on the user's machine"}
		for _, tool := range req.Tools {
			var schema any
			_ = json.Unmarshal(tool.Function.Parameters, &schema)
			space.Tools = append(space.Tools, responses.NamespaceToolToolUnionParam{OfFunction: &responses.NamespaceToolToolFunctionParam{Name: tool.Function.Name, Description: param.NewOpt(tool.Function.Description), Parameters: schema}})
		}
		params.Tools = []responses.ToolUnionParam{{OfNamespace: &space}}
	}
	if effort, named := req.Think.(string); named {
		params.Reasoning = responses.ReasoningParam{Effort: responses.ReasoningEffort(effort), Summary: responses.ReasoningSummaryAuto}
	} else if req.Think == true {
		params.Reasoning = responses.ReasoningParam{Summary: responses.ReasoningSummaryAuto}
	}

	client := *a.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	opts := []option.RequestOption{option.WithHTTPClient(&client), option.WithBaseURL(a.Config.BaseURL), option.WithAPIKey(token), option.WithMaxRetries(0)}
	for name, value := range a.Config.Headers {
		opts = append(opts, option.WithHeader(name, value))
	}
	for key, value := range a.Config.Extra {
		opts = append(opts, option.WithJSONSet(key, value))
	}

	start := time.Now()
	service := responses.NewResponseService(opts...)
	stream := service.NewStreaming(ctx, params)
	defer stream.Close()

	var calls responseCalls
	take := func(event responses.ResponseStreamEventUnion) error {
		if result.Done {
			return errors.New("provider stream continued after completion")
		}
		text, thinking := "", ""
		var drafts []ollama.CallDelta
		switch event.Type {
		case "response.output_item.added", "response.output_item.done", "response.function_call_arguments.delta", "response.function_call_arguments.done":
			if (event.Type == "response.output_item.added" || event.Type == "response.output_item.done") && event.Item.Type != "function_call" {
				if event.Type == "response.output_item.added" && event.Item.Type == "reasoning" && emit != nil {
					emit(ollama.Response{Thinks: true})
				}
				break
			}
			if len(req.Tools) == 0 {
				return &ollama.ActionError{Problem: "native request is unavailable"}
			}
			var err error
			drafts, err = calls.take(event)
			if err != nil {
				return err
			}
		case "response.output_text.delta":
			text = event.Delta
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			thinking = event.Delta
		case "response.reasoning_summary_part.added":
			if result.Message.Thinking != "" {
				thinking = "\n\n"
			}
		case "response.completed", "response.incomplete":
			result.Done, result.Reason = true, "stop"
			if len(calls) > 0 {
				result.Reason = "tool_calls"
			}
			if event.Type == "response.incomplete" {
				if why := event.Response.IncompleteDetails.Reason; why != "max_output_tokens" {
					return fmt.Errorf("the reply was cut short: %s", why[:min(len(why), 80)])
				}
				result.Reason = "length"
			}
			result.PromptCount, result.EvalCount = int(event.Response.Usage.InputTokens), int(event.Response.Usage.OutputTokens)
		case "response.failed":
			return planError(0, string(event.Response.Error.Code), event.Response.Error.Message, "", "")
		case "error":
			return planError(0, event.Code, event.Message, event.Param, "")
		}

		result.Message.Content += text
		result.Message.Thinking += thinking
		if len(result.Message.Content)+len(result.Message.Thinking) > 16<<20 {
			return errors.New("provider response exceeds 16 mib")
		}
		if emit != nil && (text != "" || thinking != "" || len(drafts) > 0) {
			emit(ollama.Response{Drafts: drafts, Message: session.Message{Role: "assistant", Content: text, Thinking: thinking}})
		}
		return nil
	}
	for err == nil && stream.Next() {
		err = take(stream.Current())
	}
	if err == nil {
		err = responsesError(stream.Err())
	}
	result.EvalDuration = time.Since(start).Nanoseconds()
	if err == nil && !result.Done {
		err = errors.New("provider stream ended before completion")
	}
	if err == nil && len(calls) > 0 {
		if result.Reason != "tool_calls" {
			err = &ollama.ActionError{Problem: "native request ended without a successful tool completion"}
		} else {
			var completed []session.Call
			for _, call := range calls {
				if !call.closed {
					return result, &ollama.ActionError{Problem: "native request ended before its output item closed"}
				}
				completed = append(completed, call.call)
			}
			result.Calls = completed
		}
	}
	return result, err
}

// responsesModels lists the models the signed-in account may use, in the order the service gives them, each
// with the capacity and the reasoning levels its entry names.
func (a *API) responsesModels(ctx context.Context) ([]ollama.Model, error) {
	token, err := a.token(ctx)
	if err != nil {
		return nil, err
	}
	signed := *a
	signed.Config.APIKey, signed.Config.KeyEnv = token, ""
	response, err := signed.request(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	var listed struct {
		Models []struct {
			Slug       string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
			Context    int    `json:"context_window"`
			Default    string `json:"default_reasoning_level"`
			Efforts    []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&listed); err != nil {
		return nil, err
	}

	var models []ollama.Model
	for _, entry := range listed.Models {
		if entry.Slug == "" || entry.Visibility != "list" {
			continue
		}
		model := ollama.Model{Name: entry.Slug, Label: entry.Name, Context: entry.Context}
		if model.Thinking.Values = thinkingLevels(a.Config.Thinking); len(model.Thinking.Values) == 0 {
			for _, effort := range entry.Efforts {
				if effort.Effort != "" {
					model.Thinking.Values = append(model.Thinking.Values, effort.Effort)
				}
			}
			model.Thinking.Default = entry.Default
		}
		models = append(models, model)
	}
	if len(models) == 0 {
		return nil, errors.New("the account lists no models; set providers.<name>.models or name a model directly")
	}
	return models, nil
}
