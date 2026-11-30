package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const mistralStream = "data: {\"id\":\"x\",\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"thinking\":[{\"type\":\"text\",\"text\":\"why\"}]}]}}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"calc\",\"arguments\":\"{\\\"a\\\":\"}}]}}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"1}\"}}]}}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\n"

func TestMistralStreamEvents(t *testing.T) {
	decoder := &sseDecoder{}
	acc := newAccumulator()
	var events []string
	for _, data := range decoder.feed([]byte(mistralStream)) {
		got, err := acc.events([]byte(data), "mistral-large-4-0")
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range got {
			switch {
			case event.Text != "":
				events = append(events, "text:"+event.Text)
			case event.Reasoning != "":
				events = append(events, "reasoning:"+event.Reasoning)
			case event.Tool != nil:
				events = append(events, "tool:"+event.Tool.ID+":"+event.Tool.Name)
			case event.Args != nil:
				events = append(events, "args:"+event.Args.Text)
			case event.Stop != "":
				events = append(events, "stop:"+event.Stop)
			}
		}
	}
	joined := strings.Join(events, "|")
	for _, want := range []string{"text:Hel", "reasoning:why", "tool:call_1:calc", "args:1}", "stop:tool_calls"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %q", want, joined)
		}
	}
}

func TestNormalizeMistralCompletion(t *testing.T) {
	body := []byte(`{"id":"x","model":"m","created":1,"choices":[{"message":{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"plan"}]},{"type":"text","text":"done"}],"tool_calls":[{"id":"c1","function":{"name":"shell","arguments":"{\"cmd\":\"ls\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)
	raw, err := normalizeCompletion(body, "m")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					Function struct {
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Choices[0].Message.Content != "done" || out.Choices[0].Message.ReasoningContent != "plan" {
		t.Fatalf("unexpected message: %+v", out.Choices[0].Message)
	}
	if len(out.Choices[0].Message.ToolCalls) != 1 || out.Choices[0].Message.ToolCalls[0].Function.Arguments != `{"cmd":"ls"}` {
		t.Fatalf("unexpected tool call: %+v", out.Choices[0].Message.ToolCalls)
	}
}
