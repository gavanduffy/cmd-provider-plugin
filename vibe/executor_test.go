package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestPrepareRequestRequiresExplicitAPIBillingOptIn(t *testing.T) {
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := configure(nil); err != nil {
			t.Errorf("reset plugin config: %v", err)
		}
	})

	request := pluginapi.ExecutorRequest{
		Model:       "mistral-large-4-0",
		StorageJSON: []byte(`{"type":"vibe","api_key":"test-vibe-key"}`),
		Payload:     []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
	}
	_, err := prepareRequest(request, false)
	var pluginErr *pluginabi.Error
	if !errors.As(err, &pluginErr) {
		t.Fatalf("prepareRequest error = %v, want plugin billing-policy error", err)
	}
	if pluginErr.Code != "billing_policy" || pluginErr.HTTPStatus != 403 {
		t.Fatalf("billing guard error = %+v", pluginErr)
	}
	if !strings.Contains(pluginErr.Message, "API allowance") {
		t.Fatalf("billing guard message = %q", pluginErr.Message)
	}

	if err := configure([]byte("allow_api_billing: true\n")); err != nil {
		t.Fatal(err)
	}
	plan, err := prepareRequest(request, false)
	if err != nil {
		t.Fatalf("prepareRequest with explicit opt-in: %v", err)
	}
	if plan.HTTP.URL != "https://api.mistral.ai/v1/chat/completions" {
		t.Fatalf("inference URL = %q", plan.HTTP.URL)
	}
}
