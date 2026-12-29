package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func extensionClient(t *testing.T) (*Client, []ollama.Offer) {
	t.Helper()
	client := New(config.Default())
	catalog, err := modeltool.NewCatalog([]modeltool.Definition{{Name: "inspect", Description: "inspect metadata", Parameters: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)}})
	if err != nil {
		t.Fatal(err)
	}
	return client, offers(catalog)
}

func TestExtensionCatalogAdvertisementFollowsRequestPurpose(t *testing.T) {
	for _, native := range []bool{false, true} {
		client, tools := extensionClient(t)
		for _, request := range []ollama.Request{{Offers: tools, Policy: contextual.Policy("agent")}, {Offers: tools, OneCall: true, Policy: contextual.Policy("blocks")}, {}} {
			if native {
				request.Capabilities = []string{"tools"}
			}
			_, prepared, err := client.privateRequest(request)
			if err != nil {
				t.Fatal(err)
			}
			visible := len(request.Offers) > 0
			advertised := false
			for _, tool := range prepared.Tools {
				advertised = advertised || tool.Function.Name == "inspect"
			}
			if advertised != (native && visible) {
				t.Fatalf("wrong extension transport for %+v", request)
			}
			if !native && visible && !strings.Contains(prepared.Messages[0].Content, `"name":"inspect"`) {
				t.Fatal("text mode omitted tool schemas")
			}
			if !visible {
				for _, message := range prepared.Messages {
					if strings.Contains(message.Content, "Registered extension tools") {
						t.Fatal("extension policy leaked into another request purpose")
					}
				}
			}
		}
	}
}

// TestACommandThatIsNotOfferedIsRefused asks again for an answer with a command when only another tool may be called.
func TestACommandThatIsNotOfferedIsRefused(t *testing.T) {
	client, tools := extensionClient(t)
	client.Profile.Kind = "plugin"
	tools = slices.DeleteFunc(tools, func(o ollama.Offer) bool { return o.Name == contextual.CommandTool })
	asked := 0
	client.Adapter = adapterFixture{chat: func(context.Context, ollama.Request, func(ollama.Response)) (ollama.Response, error) {
		asked++
		return ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-run\n{\"command\":\"ls\",\"reason\":\"look\"}\n```"}}, nil
	}}
	result, err := client.ChatWithRepair(t.Context(), ollama.Request{Offers: tools}, nil)
	if err == nil || !strings.Contains(err.Error(), "no tool of that name") || asked < 2 || len(result.Calls) != 0 {
		t.Fatalf("asked %d times: %+v, %v", asked, result.Calls, err)
	}
}

func TestExtensionSchemasRejectPrivateMetadataBeforeTransport(t *testing.T) {
	client, tools := extensionClient(t)
	client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "SECRET", Value: "inspect metadata"}}, nil)
	if _, _, err := client.privateRequest(ollama.Request{Offers: tools, Policy: contextual.Policy("agent")}); err == nil {
		t.Fatal("private tool description entered model context")
	}
	client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "SECRET", Value: "path"}}, nil)
	if _, _, err := client.privateRequest(ollama.Request{Offers: tools, Policy: contextual.Policy("agent")}); err == nil {
		t.Fatal("private schema key entered model context")
	}
}

func TestExtensionResponseRepairValidatesFrozenSchemaAndPrivateArguments(t *testing.T) {
	client, tools := extensionClient(t)
	client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	calls := 0
	client.HTTP.Transport = transport(func(request *http.Request) (*http.Response, error) {
		calls++
		var prepared ollama.Request
		if err := json.NewDecoder(request.Body).Decode(&prepared); err != nil {
			t.Fatal(err)
		}
		if calls == 2 && !strings.Contains(prepared.Messages[len(prepared.Messages)-1].Content, "do not match schema") {
			t.Fatal("repair omitted schema failure")
		}
		arguments := `{"path":false}`
		if calls > 1 {
			arguments = `{"path":"private.example"}`
		}
		content := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"inspect\",\"arguments\":" + arguments + "}\n```"
		data, err := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
		if err != nil {
			t.Fatal(err)
		}
		return response(string(data)), nil
	})
	result, err := client.ChatWithRepair(t.Context(), ollama.Request{Offers: tools, Policy: contextual.Policy("agent")}, nil)
	if err != nil || calls != 2 || strings.Contains(result.Message.Content, "private.example") {
		t.Fatalf("extension repair failed: %d calls, %v", calls, err)
	}
	if len(result.Calls) != 1 || result.Calls[0].Name != "inspect" || string(result.Calls[0].Arguments) != `{"path":"wraith::TARGET"}` {
		t.Fatalf("private arguments lost structure: %+v", result.Calls)
	}
}

// TestKnownJobIdIsNotTakenForAPrivateValue accepts a call whose id happens to contain a short private value: the
// id of a job the conversation knows is checked against the schema as the id it is.
func TestKnownJobIdIsNotTakenForAPrivateValue(t *testing.T) {
	client := New(config.Default())
	catalog, err := modeltool.NewCatalog([]modeltool.Definition{{Name: "read_job", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","pattern":"^[a-f0-9]{6,24}$"}},"required":["id"],"additionalProperties":false}`)}})
	if err != nil {
		t.Fatal(err)
	}
	tools := offers(catalog)
	client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "PORT", Value: "80"}}, nil)
	id := "3f80a1c2" + strings.Repeat("0", 16)
	request := ollama.Request{Offers: tools, Policy: contextual.Policy("agent"), RunIDs: map[string]bool{id: true}}
	if err := client.validateArguments(tools[1], json.RawMessage(`{"id":"3f80a1c2"}`), request); err != nil {
		t.Fatalf("the start of a known id was refused: %v", err)
	}
	if err := client.validateArguments(tools[1], json.RawMessage(`{"id":"`+id+`"}`), request); err != nil {
		t.Fatalf("a known id was refused: %v", err)
	}
	request.RunIDs = nil
	if err := client.validateArguments(tools[1], json.RawMessage(`{"id":"3f80a1c2"}`), request); err == nil {
		t.Fatal("characters that name no known job were kept from redaction")
	}
}
