package main

import (
	"encoding/json"
	"strings"
	"testing"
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
