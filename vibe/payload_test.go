package main

import (
	"encoding/json"
	"testing"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

func TestBuildVibeRequestShape(t *testing.T) {
	raw := []byte(`{
		"model":"vibe/mistral-large-4-0",
		"messages":[
			{"role":"system","content":"be useful"},
			{"role":"user","content":"hello"},
			{"role":"assistant","content":"working","reasoning_content":"plan","tool_calls":[{"id":"call_1","type":"function","function":{"name":"shell","arguments":"{\"cmd\":\"ls\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","name":"shell","content":"a.txt"}
		],
		"tools":[{"type":"function","function":{"name":"shell","description":"run","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}}],
		"max_tokens":1234,
		"temperature":0.3,
		"reasoning_effort":"max"
	}`)
	req, err := oa.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	body, err := buildVibeRequest(req, oa.StripModelPrefix(req.Model), true)
	if err != nil {
		t.Fatal(err)
	}
	if body.Model != "mistral-large-4-0" || !body.Stream || body.MaxTokens != 1234 {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Temperature != 0.3 || body.ReasoningEffort != "high" {
		t.Fatalf("sampling mismatch: %+v", body)
	}
	if len(body.Messages) != 4 || body.Messages[0].Role != "system" || body.Messages[0].Content != "be useful" {
		t.Fatalf("messages mismatch: %+v", body.Messages)
	}
	assistant, ok := body.Messages[2].Content.([]map[string]any)
	if !ok || len(assistant) != 2 || assistant[0]["type"] != "thinking" {
		t.Fatalf("assistant content mismatch: %#v", body.Messages[2].Content)
	}
	if body.Messages[3].Role != "tool" || body.Messages[3].ToolCallID != "call_1" {
		t.Fatalf("tool message mismatch: %+v", body.Messages[3])
	}
	if len(body.Tools) != 1 || body.Tools[0].Function.Name != "shell" || !body.ParallelToolCalls {
		t.Fatalf("tools mismatch: %+v", body.Tools)
	}
	encoded, _ := json.Marshal(body)
	if !json.Valid(encoded) {
		t.Fatalf("body is not JSON: %s", encoded)
	}
}

func TestVibeHeadersMatchCLI(t *testing.T) {
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	stream := vibeHeaders("secret", true)
	if stream.Get("Authorization") != "Bearer secret" || stream.Get("Accept") != "text/event-stream" {
		t.Fatalf("stream headers mismatch: %v", stream)
	}
	if stream.Get("User-Agent") != "mistral-client-python/Mistral-Vibe/3.1.5" {
		t.Fatalf("unexpected user agent: %q", stream.Get("User-Agent"))
	}
	plain := vibeHeaders("secret", false)
	if plain.Get("Accept") != "application/json" {
		t.Fatalf("plain accept mismatch: %q", plain.Get("Accept"))
	}
}
