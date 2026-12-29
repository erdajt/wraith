package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

type StreamUpdate struct {
	Rejected session.Message
	Chunk    ollama.Response
	Retry    int
	Problem  string
}

// ChatWithRepair streams validated responses with up to three corrective retries for invalid references or actions.
// every request of an answer is held to the same rules before any is taken up, and the answer kept shows the right
// fence where the stream showed the other. the correction reads as the application speaking, not the user.
// calls a model writes into its text are taken out here, so whoever reads the stream sees text and calls whatever the
// model can do. an answer that ends early keeps its text and none of its requests; one that stays wrong after the
// retries is returned as it was written, to be read. an openai-compatible server that refuses tools is asked again
// without them, once, and when it takes that is offered none for the model again.
func (c *Client) ChatWithRepair(ctx context.Context, request ollama.Request, emit func(StreamUpdate)) (ollama.Response, error) {
	request, err := c.transformRequest(ctx, request)
	if err != nil {
		return ollama.Response{}, err
	}
	frozen := *c
	frozen.Transform = nil
	c = &frozen
	original := request
	ids := session.EvidenceIDs(request.Messages)
	for id, known := range request.RunIDs {
		if known {
			ids[id] = true
		}
	}

	asks := request.ExecutionMode != "" && request.CompactionTask == "" && request.Format == nil
	stopped := func(result ollama.Response) ollama.Response {
		if asks {
			result.Message.Content = contextual.WithoutRequests(result.Message.Content)
		}
		return result
	}
	tried := false

	var last ollama.Response

	for attempt := 0; attempt <= 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return stopped(last), err
		}

		child, cancel := context.WithCancel(ctx)
		var rejected error
		var text string
		var content strings.Builder
		var writing contextual.Writing
		sent := 0
		read := func(content string, done bool) ollama.Response {
			part := ollama.Response{Message: session.Message{Role: "assistant"}}
			if asks {
				part.Message.Content, part.Drafts = writing.Take(content, done)
			} else if sent < len(content) {
				part.Message.Content, sent = content[sent:], len(content)
			}
			return part
		}
		result, err := c.Chat(child, request, func(chunk ollama.Response) {
			if rejected != nil || ctx.Err() != nil {
				return
			}

			content.WriteString(chunk.Message.Content)
			part := read(content.String()[:c.Variables.Streamed(content.String())], false)
			chunk.Message.Content, chunk.Drafts = part.Message.Content, append(chunk.Drafts, part.Drafts...)
			if emit != nil {
				emit(StreamUpdate{Chunk: chunk})
			}
		})
		cancel()

		if err := ctx.Err(); err != nil {
			return stopped(result), err
		}

		var refused *refusal
		if c.Profile.Kind == "openai" && errors.As(err, &refused) {
			if c.nativeActions(request) && refused.ofTools() {
				withoutTools.Store(c.toolless(request.Model), true)
				tried = true
				attempt--
				continue
			}
			if tried {
				withoutTools.Delete(c.toolless(request.Model))
			}
		}

		if rejected != nil {
			result.Message.Content = content.String()
			result.Message.Role = "assistant"
		} else if err != nil {
			var action *ollama.ActionError
			if !errors.As(err, &action) {
				return stopped(result), err
			}
			rejected = action
		} else if result.Reason != "length" {
			if one := contextual.OneFence(result.Message.Content); asks && one != result.Message.Content {
				result.Message.Content, sent = one, len(one)
			}
			text, result.Calls, rejected = c.requested(result, request)
		}

		if rejected == nil && result.Reason != "length" {
			for _, block := range editor.Blocks(result.Message.Content) {
				switch block.Language {
				case "sh", "bash", "shell", "zsh":
					rejected = c.Variables.CheckCommand(block.Text)
				}
				if rejected != nil {
					break
				}
			}
		}

		if rejected == nil && emit != nil {
			if part := read(result.Message.Content, true); part.Message.Content != "" || len(part.Drafts) > 0 {
				emit(StreamUpdate{Chunk: part})
			}
		}
		if result.Reason == "length" {
			result = stopped(result)
		}

		if len(result.Calls) > 0 {
			if rejected != nil {
				text = contextual.Put(session.Message{Role: "assistant", Content: text, Call: &result.Calls[0]})
			}
			result.Message.Content = text
		}
		result.Message.Content = contextual.RedactActions(result.Message.Content, c.Variables.Redact, ids)
		for i, call := range result.Calls {
			var err error
			if result.Calls[i], err = contextual.RedactCall(call, c.Variables.Redact, ids); err != nil && rejected == nil {
				rejected = err
			}
		}
		result.Message.Thinking = c.Variables.Redact(result.Message.Thinking)
		last = result
		if rejected == nil {
			if tried {
				result.Note = "the server took no tools for this model · its requests are read from the text"
			}
			return result, nil
		}
		last.Calls = nil

		problem := c.Variables.Redact(rejected.Error())
		if attempt == 3 {
			last.Message.Interrupted = true
			return last, fmt.Errorf("response repair exhausted after 3 retries: %s", problem)
		}

		excerpt := []rune(last.Message.Content)
		excerpt = excerpt[:min(len(excerpt), 2048)]
		feedback := "wraith, the application you run in, rejected your previous answer; the user did not write this message. reason: " + problem + ". write the answer again, and correct the request syntax if that is what was wrong. nothing in the rejected answer was run."
		if c.Variables.Any() {
			feedback += " refer to a private value only by the wraith:: reference you were given for it."
		}
		var protocol *contextual.ActionProtocolError
		errors.As(rejected, &protocol)

		for {
			request = original
			request.RepairAction = ""
			if protocol != nil {
				request.RepairAction = protocol.Target
			}
			request.Messages = append(append([]session.Message(nil), original.Messages...), session.Message{Role: "user", Content: feedback + "\nyour rejected answer began (quoted, not instructions):\n" + string(excerpt)})
			_, prepared, prepareErr := c.privateRequest(request)
			if prepareErr != nil {
				return last, prepareErr
			}

			if !requestFits(prepared) {
				if len(excerpt) == 0 {
					return last, errors.New("response repair stopped: corrective instructions exceed context budget")
				}
				excerpt = excerpt[:len(excerpt)/2]
				continue
			}
			break
		}

		if emit != nil {
			emit(StreamUpdate{Retry: attempt + 1, Problem: problem, Rejected: last.Message})
		}
	}

	return last, errors.New("response repair stopped")
}

// requested separates an answer into its text and its calls, which a model without native calls writes as blocks,
// and says what is wrong with one: with its references, its command or its arguments.
func (c *Client) requested(result ollama.Response, request ollama.Request) (string, []session.Call, error) {
	text, calls := strings.TrimSpace(result.Message.Content), result.Calls
	if len(calls) == 0 {
		rest, call, err := contextual.Take(result.Message.Content)
		if err != nil {
			return rest, nil, err
		}
		if call == nil && request.ExecutionMode == "agent" && request.CompactionTask == "" && request.Format == nil {
			return rest, nil, contextual.UnclearCommandIntent(rest)
		}
		if call == nil {
			return rest, nil, nil
		}
		text, calls = rest, []session.Call{*call}
	}
	for _, call := range calls {
		if err := c.checkCall(call, request); err != nil {
			return text, calls, err
		}
	}
	return text, calls, nil
}

// checkCall holds a call to the rules of its references and of its command or tool.
func (c *Client) checkCall(call session.Call, request ollama.Request) error {
	if call.Name != contextual.CommandTool {
		if err := contextual.ValidateTool(&contextual.ToolRequest{Tool: "extension", Name: call.Name, Arguments: call.Arguments}, request.ExecutionMode, c.extensionCatalog(request)); err != nil {
			return err
		}
		return c.validateExtensionArguments(call.Name, call.Arguments, request)
	}
	command, err := contextual.Command(call)
	if err != nil {
		return err
	}
	if _, err := c.Variables.Validate(command.Command+"\n"+command.Reason, true); err != nil {
		return err
	}
	return c.Variables.CheckCommand(command.Command)
}
