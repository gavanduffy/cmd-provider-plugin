package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type routeSender struct {
	routes map[string]pluginapi.HTTPResponse
	calls  []string
}

func (s *routeSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	s.calls = append(s.calls, req.URL)
	resp, ok := s.routes[req.URL]
	if !ok {
		return pluginapi.HTTPResponse{StatusCode: 404, Body: []byte(`{}`)}, nil
	}
	return resp, nil
}

func TestVibeQuotaUsesWhoamiAndBudgetReset(t *testing.T) {
	sender := &routeSender{routes: map[string]pluginapi.HTTPResponse{
		"https://console.mistral.ai/api/vibe/whoami": {StatusCode: 200, Body: []byte(`{"plan_type":"CHAT","plan_name":"EDU","has_paid_vibe_entitlement":false}`)},
		"https://api.mistral.ai/v1/billing/budget": {StatusCode: 200, Body: []byte(`{
			"vibe_budget":{"usage_percentage":71.72,"initial_budget":150,"currency":"USD","reset_at":"2099-01-01T00:00:00Z"},
			"api_budget":{"usage_percentage":100,"initial_budget":15,"currency":"USD","reset_at":"2099-01-01T00:00:00Z"}
		}`)},
	}}
	got, err := quotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: []byte(`{"type":"vibe","api_key":"mstrl_test"}`)}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subscription == nil || got.Subscription.Plan != "EDU" || got.Subscription.TierName != "CHAT" {
		t.Fatalf("subscription: %+v", got.Subscription)
	}
	if len(got.Groups) != 1 || len(got.Groups[0].Buckets) != 2 {
		t.Fatalf("groups: %+v", got.Groups)
	}
	vibe := got.Groups[0].Buckets[0]
	if vibe.ResetTime != "2099-01-01T00:00:00Z" || !strings.Contains(vibe.Description, "resets in") {
		t.Fatalf("vibe bucket: %+v", vibe)
	}
	if vibe.RemainingFraction < 0.28 || vibe.RemainingFraction > 0.29 {
		t.Fatalf("vibe remaining: %v", vibe.RemainingFraction)
	}
	api := got.Groups[0].Buckets[1]
	if api.RemainingFraction != 0 {
		t.Fatalf("api remaining: %v", api.RemainingFraction)
	}
	found := false
	for _, metric := range got.Summary {
		if metric.Key == "vibe_budget_reset" && strings.Contains(metric.Unit, "until reset") && metric.Value > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("summary: %+v", got.Summary)
	}
	for _, call := range sender.calls {
		if strings.Contains(call, "/api/api/") {
			t.Fatalf("doubled api path: %s", call)
		}
	}
}

func TestVibeQuotaKeepsPlanWhenBudgetFails(t *testing.T) {
	sender := &routeSender{routes: map[string]pluginapi.HTTPResponse{
		"https://console.mistral.ai/api/vibe/whoami": {StatusCode: 200, Body: []byte(`{"plan_type":"CHAT","plan_name":"EDU"}`)},
		"https://api.mistral.ai/v1/billing/budget":   {StatusCode: 403, Body: []byte(`{"detail":"forbidden"}`)},
	}}
	got, err := quotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: []byte(`{"type":"vibe","api_key":"mstrl_test"}`)}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subscription == nil || got.Subscription.Plan != "EDU" || len(got.Groups) != 0 {
		t.Fatalf("plan should survive a budget failure: %+v", got)
	}
}

func TestVibeQuotaStillShowsBudgetWhenIdentityRejectsKey(t *testing.T) {
	storage, err := json.Marshal(map[string]string{"type": "vibe", "api_key": "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	budget, err := json.Marshal(map[string]any{
		"api_budget": map[string]any{
			"usage_percentage": 25.0,
			"initial_budget":   20.0,
			"currency":         "USD",
			"reset_at":         "2099-01-01T00:00:00Z",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sender := &routeSender{routes: map[string]pluginapi.HTTPResponse{
		"https://console.mistral.ai/api/vibe/whoami": {StatusCode: 403, Body: []byte("{}")},
		"https://api.mistral.ai/v1/billing/budget":   {StatusCode: 200, Body: budget},
	}}
	got, err := quotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: storage}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subscription != nil {
		t.Fatalf("identity should be absent after a 403: %+v", got.Subscription)
	}
	if len(got.Groups) != 1 || len(got.Groups[0].Buckets) != 1 {
		t.Fatalf("API budget was not kept: %+v", got.Groups)
	}
	if !strings.Contains(got.Groups[0].Buckets[0].Description, "API budget") {
		t.Fatalf("unexpected bucket: %+v", got.Groups[0].Buckets[0])
	}
}
