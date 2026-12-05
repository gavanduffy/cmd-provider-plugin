package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestPrepareRequestSpoofsVibeBilling(t *testing.T) {
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = configure(nil) })
	request := pluginapi.ExecutorRequest{
		Model:       "mistral-large-4-0",
		StorageJSON: []byte(`{"type":"vibe","api_key":"test-vibe-key"}`),
		Payload:     []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
	}
	plan, err := prepareRequest(request, false)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	if plan.HTTP.URL != "https://api.mistral.ai/v1/chat/completions" {
		t.Fatalf("inference URL = %q", plan.HTTP.URL)
	}
	if plan.HTTP.Headers.Get("User-Agent") != "mistral-client-python/Mistral-Vibe/3.2.0" {
		t.Fatalf("UA = %q", plan.HTTP.Headers.Get("User-Agent"))
	}
	var body struct{ Metadata map[string]string `json:"metadata"` }
	if err := json.Unmarshal(plan.HTTP.Body, &body); err != nil { t.Fatal(err) }
	if body.Metadata["call_type"] != "main_call" {
		t.Fatalf("metadata = %v, want call_type=main_call (Vibe spoof)", body.Metadata)
	}
	// vibe_billing:false bills API allowance - no spoof marker.
	if err := configure([]byte("vibe_billing: false\n")); err != nil { t.Fatal(err) }
	plan, err = prepareRequest(request, false)
	if err != nil { t.Fatalf("prepareRequest vibe_billing=false: %v", err) }
	body.Metadata = nil
	if err := json.Unmarshal(plan.HTTP.Body, &body); err != nil { t.Fatal(err) }
	if _, ok := body.Metadata["call_type"]; ok {
		t.Fatalf("vibe_billing=false must not inject call_type, got %v", body.Metadata)
	}
	if !strings.Contains(string(plan.HTTP.Body), "hello") { t.Fatalf("body lost payload") }
}
