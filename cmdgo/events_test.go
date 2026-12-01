package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

func TestAssembleCommandCodeStream(t *testing.T) {
	body := strings.Join([]string{
		`{"type":"text-delta","text":"Hel"}`,
		`{"type":"reasoning-delta","text":"plan"}`,
		`{"type":"tool-call","toolCallId":"c1","toolName":"shell","input":{"cmd":"ls"}}`,
		`{"type":"finish-step","finishReason":"tool_calls","usage":{"inputTokens":10,"outputTokens":5,"inputTokenDetails":{"noCacheTokens":7,"cacheReadTokens":3},"outputTokenDetails":{"textTokens":4,"reasoningTokens":1}}}`,
	}, "\n")
	raw, err := assembleBody([]byte(body), "deepseek/deepseek-v4-pro")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens        int `json:"prompt_tokens"`
			CompletionTokens    int `json:"completion_tokens"`
			PromptTokensDetails struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Choices[0].Message.Content != "Hel" || out.Choices[0].Message.ReasoningContent != "plan" {
		t.Fatalf("unexpected content: %+v", out.Choices[0].Message)
	}
	if out.Choices[0].Finish != "tool_calls" || len(out.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("unexpected finish/tools: %+v", out.Choices[0])
	}
	if out.Choices[0].Message.ToolCalls[0].Function.Arguments != `{"cmd":"ls"}` {
		t.Fatalf("unexpected arguments: %q", out.Choices[0].Message.ToolCalls[0].Function.Arguments)
	}
	if out.Usage.PromptTokens != 7 || out.Usage.CompletionTokens != 5 || out.Usage.PromptTokensDetails.CachedTokens != 3 {
		t.Fatalf("unexpected usage: %+v", out.Usage)
	}
}

func TestNDJSONDecoderSplitChunks(t *testing.T) {
	decoder := &ndjsonDecoder{}
	if lines := decoder.feed([]byte(`{"type":"text-delta","te`)); len(lines) != 0 {
		t.Fatalf("partial line should be buffered: %v", lines)
	}
	lines := decoder.feed([]byte("xt\":\"hi\"}\n"))
	if len(lines) != 1 || !strings.Contains(lines[0], "text-delta") {
		t.Fatalf("unexpected lines: %v", lines)
	}
}

func TestAssembleCommandCodePreservesDeltaWhitespace(t *testing.T) {
	body := strings.Join([]string{
		"{\"type\":\"text-delta\",\"text\":\"I keep\"}",
		"{\"type\":\"text-delta\",\"text\":\" \"}",
		"{\"type\":\"text-delta\",\"text\":\"missing spaces.\"}",
		"{\"type\":\"reasoning-delta\",\"text\":\"preserve \"}",
		"{\"type\":\"reasoning-delta\",\"text\":\"boundary\"}",
		"{\"type\":\"tool-input-start\",\"toolCallId\":\"c1\",\"toolName\":\"shell\"}",
		"{\"type\":\"tool-input-delta\",\"toolCallId\":\"c1\",\"delta\":\"{\\\"cmd\\\":\\\"hello\"}",
		"{\"type\":\"tool-input-delta\",\"toolCallId\":\"c1\",\"delta\":\" world\\\"}\"}",
		"{\"type\":\"finish-step\",\"finishReason\":\"stop\"}",
	}, "\n")
	raw, err := assembleBody([]byte(body), "deepseek/deepseek-v4-pro")
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]any
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	choices := response["choices"].([]any)
	message := choices[0].(map[string]any)["message"].(map[string]any)
	if message["content"] != "I keep missing spaces." {
		t.Fatalf("text delta whitespace was lost: %q", message["content"])
	}
	if message["reasoning_content"] != "preserve boundary" {
		t.Fatalf("reasoning delta whitespace was lost: %q", message["reasoning_content"])
	}
	toolCalls := message["tool_calls"].([]any)
	function := toolCalls[0].(map[string]any)["function"].(map[string]any)
	if function["arguments"] != "{\"cmd\":\"hello world\"}" {
		t.Fatalf("tool input delta whitespace was lost: %q", function["arguments"])
	}
}

func TestCommandCodeStreamingPipelinePreservesDeltaWhitespace(t *testing.T) {
	events := []map[string]any{
		{"type": "text-delta", "text": "I keep"},
		{"type": "text-delta", "text": " "},
		{"type": "text-delta", "text": "missing spaces."},
		{"type": "reasoning-delta", "text": "retain this "},
		{"type": "reasoning-delta", "text": "boundary."},
		{"type": "tool-input-start", "toolCallId": "call-1", "toolName": "shell"},
		{"type": "tool-input-delta", "toolCallId": "call-1", "delta": "{\"cmd\":\"hello"},
		{"type": "tool-input-delta", "toolCallId": "call-1", "delta": " world\"}"},
		{"type": "finish-step", "finishReason": "tool_calls"},
	}
	lines := make([]string, 0, len(events))
	for _, event := range events {
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(raw))
	}
	body := []byte(strings.Join(lines, "\n") + "\n")

	decoder := &ndjsonDecoder{}
	accumulator := newCCAccumulator()
	writer := oa.NewWriter("deepseek/deepseek-v4-pro")
	var textOutput, reasoningOutput, argumentsOutput strings.Builder
	consumeFrame := func(frame []byte) {
		t.Helper()
		if !bytes.HasPrefix(frame, []byte("data: ")) {
			t.Fatalf("stream frame has no data prefix: %q", frame)
		}
		var chunk map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(frame[len("data: "):]), &chunk); err != nil {
			t.Fatalf("decode stream frame: %v", err)
		}
		choices, _ := chunk["choices"].([]any)
		for _, rawChoice := range choices {
			choice := rawChoice.(map[string]any)
			delta := choice["delta"].(map[string]any)
			if content, ok := delta["content"].(string); ok {
				textOutput.WriteString(content)
			}
			if reasoning, ok := delta["reasoning_content"].(string); ok {
				reasoningOutput.WriteString(reasoning)
			}
			calls, _ := delta["tool_calls"].([]any)
			for _, rawCall := range calls {
				call := rawCall.(map[string]any)
				function := call["function"].(map[string]any)
				if arguments, ok := function["arguments"].(string); ok {
					argumentsOutput.WriteString(arguments)
				}
			}
		}
	}
	consumeLines := func(rawLines []string) {
		t.Helper()
		for _, line := range rawLines {
			events, err := accumulator.handle([]byte(line))
			if err != nil {
				t.Fatalf("decode Command Code event: %v", err)
			}
			for _, event := range events {
				for _, frame := range writer.Frames(event) {
					consumeFrame(frame)
				}
			}
		}
	}
	for offset := 0; offset < len(body); offset += 13 {
		end := offset + 13
		if end > len(body) {
			end = len(body)
		}
		consumeLines(decoder.feed(body[offset:end]))
	}
	consumeLines(decoder.flush())

	if got, want := textOutput.String(), "I keep missing spaces."; got != want {
		t.Errorf("stream text = %q, want %q", got, want)
	}
	if got, want := reasoningOutput.String(), "retain this boundary."; got != want {
		t.Errorf("stream reasoning = %q, want %q", got, want)
	}
	if got, want := argumentsOutput.String(), "{\"cmd\":\"hello world\"}"; got != want {
		t.Errorf("stream tool arguments = %q, want %q", got, want)
	}
}
