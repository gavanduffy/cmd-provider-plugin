package main

import (
	"encoding/json"
	"testing"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

func testConfig(t *testing.T) {
	t.Helper()
	if err := configure([]byte("collect_git: false\n")); err != nil {
		t.Fatal(err)
	}
	configMu.Lock()
	currentConfig.WorkingDir = t.TempDir()
	configMu.Unlock()
}

func TestBuildEnvelopeShape(t *testing.T) {
	testConfig(t)
	raw := []byte(`{
		"model":"deepseek/deepseek-v4-pro",
		"messages":[
			{"role":"system","content":"be useful"},
			{"role":"user","content":"hello"},
			{"role":"assistant","content":"working","reasoning_content":"plan","tool_calls":[{"id":"call_1","type":"function","function":{"name":"shell","arguments":"{\"cmd\":\"ls\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"a.txt"}
		],
		"tools":[{"type":"function","function":{"name":"shell","description":"run","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}}],
		"temperature":0.2,
		"reasoning_effort":"xhigh"
	}`)
	req, err := oa.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	body, err := buildEnvelope(req, req.Model)
	if err != nil {
		t.Fatal(err)
	}
	if body.Params.Model != "deepseek/deepseek-v4-pro" || !body.Params.Stream {
		t.Fatalf("params mismatch: %+v", body.Params)
	}
	if body.Params.MaxTokens != 64000 || body.Params.Temperature == nil || *body.Params.Temperature != 0.2 {
		t.Fatalf("sampling mismatch: %+v", body.Params)
	}
	if body.Params.ReasoningEffort != "xhigh" || body.Params.System != "be useful" {
		t.Fatalf("system/effort mismatch: %+v", body.Params)
	}
	if body.Config.Environment != nodeEnvironment() || len(body.Config.Date) != 10 || body.Config.Structure == nil {
		t.Fatalf("config mismatch: %+v", body.Config)
	}
	if body.PermissionMode != "standard" || body.Skills != nil {
		t.Fatalf("mode mismatch: %+v", body)
	}
	if len(body.Params.Tools) != 1 || body.Params.Tools[0].Name != "shell" {
		t.Fatalf("tools mismatch: %+v", body.Params.Tools)
	}
	assistant, ok := body.Params.Messages[1].Content.([]map[string]any)
	if !ok || len(assistant) != 3 || assistant[0]["type"] != "reasoning" || assistant[1]["type"] != "text" || assistant[2]["type"] != "tool-call" {
		t.Fatalf("assistant mismatch: %#v", body.Params.Messages[1].Content)
	}
	tool, ok := body.Params.Messages[2].Content.([]map[string]any)
	if !ok || len(tool) != 1 || tool[0]["toolName"] != "shell" {
		t.Fatalf("tool result mismatch: %#v", body.Params.Messages[2].Content)
	}
	encoded, _ := json.Marshal(body)
	if !json.Valid(encoded) {
		t.Fatalf("body is not JSON: %s", encoded)
	}
}

func TestCCHeadersFingerprint(t *testing.T) {
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	h := ccHeaders("key", "sess_0123456789abcdef", "workspace")
	if h.Get("User-Agent") != "cli" || h.Get("x-command-code-version") != "1.31.0" {
		t.Fatalf("version fingerprint mismatch: %v", h)
	}
	if h.Get("x-cli-environment") != "production" || h.Get("x-taste-learning") != "false" {
		t.Fatalf("environment fingerprint mismatch: %v", h)
	}
	if h.Get("x-session-id") != "sess_0123456789abcdef" || h.Get("x-project-slug") != "workspace" {
		t.Fatalf("session fingerprint mismatch: %v", h)
	}
}

func TestCmdgoModelKeepsProviderSlash(t *testing.T) {
	if got := cmdgoModel("commandcode-go/deepseek/deepseek-v4-pro"); got != "deepseek/deepseek-v4-pro" {
		t.Fatalf("unexpected model: %q", got)
	}
	if got := cmdgoModel("deepseek/deepseek-v4-pro"); got != "deepseek/deepseek-v4-pro" {
		t.Fatalf("unexpected model: %q", got)
	}
}

func TestGoModelFilter(t *testing.T) {
	for _, id := range []string{"deepseek/deepseek-v4-pro", "moonshotai/kimi-k2.6", "xai/grok-4.5", "gpt-5.6-luna", "gpt-6-luna", "meta/muse-spark-1.2-contributor", "tencent/hy4-flash"} {
		if !isGoModel(id) {
			t.Fatalf("%s should be on the Go plan", id)
		}
	}
	for _, id := range []string{"anthropic/claude-sonnet-4.5", "google/gemini-3", "xai/grok-4.6", "gpt-5.5", "muse-spark-1.1", "claude-sonnet-5-5", "deepseek/deepseek-v4.1-flash-ultrafast", "Qwen/Qwen3.8-Max-Prime"} {
		if isGoModel(id) {
			t.Fatalf("%s should not be on the Go plan", id)
		}
	}
}
