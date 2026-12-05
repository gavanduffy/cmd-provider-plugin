package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type routeSender struct {
	routes map[string]pluginapi.HTTPResponse
	calls  []string
}

func (s *routeSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	s.calls = append(s.calls, req.URL)
	path := req.URL
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	resp, ok := s.routes[path]
	if !ok {
		return pluginapi.HTTPResponse{StatusCode: 404, Body: []byte(`{"error":"missing"}`)}, nil
	}
	return resp, nil
}

func TestCommandCodeQuotaIncludesResetWindows(t *testing.T) {
	resetAt := time.Now().UTC().Add(4 * time.Hour).Truncate(time.Second)
	sender := &routeSender{routes: map[string]pluginapi.HTTPResponse{
		"https://api.commandcode.ai/alpha/whoami": {StatusCode: 200, Body: []byte(`{"user":{"userName":"gavanduffy"},"org":null}`)},
		"https://api.commandcode.ai/alpha/billing/credits": {StatusCode: 200, Body: []byte(fmt.Sprintf(`{
			"credits":{"monthlyCredits":8.73,"purchasedCredits":0,"freeCredits":0},
			"windowLimits":{
				"fiveHour":{"used":0.02,"cap":3,"resetAt":%d},
				"weekly":{"used":0.15,"cap":6,"resetAt":0}
			}
		}`, resetAt.UnixMilli()))},
		"https://api.commandcode.ai/alpha/billing/subscriptions": {StatusCode: 200, Body: []byte(`{
			"data":{"planId":"individual-go-v1","status":"active","currentPeriodStart":"2026-11-03T05:37:24.000Z","currentPeriodEnd":"2099-01-01T00:00:00Z"}
		}`)},
		"https://api.commandcode.ai/alpha/usage/summary": {StatusCode: 200, Body: []byte(`{"totalCost":1.27,"totalCount":1003}`)},
	}}
	got, err := quotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: []byte(`{"type":"commandcode-go","api_key":"user_test"}`)}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subscription == nil || got.Subscription.Plan != "individual-go-v1" {
		t.Fatalf("subscription: %+v", got.Subscription)
	}
	var fiveHour, weekly, period bool
	for _, group := range got.Groups {
		for _, bucket := range group.Buckets {
			switch bucket.Window {
			case "5h":
				fiveHour = true
				if bucket.ResetTime != resetAt.Format(time.RFC3339) {
					t.Fatalf("5h reset: %s", bucket.ResetTime)
				}
				if !strings.Contains(bucket.Description, "resets in") {
					t.Fatalf("5h description: %s", bucket.Description)
				}
				if bucket.RemainingFraction <= 0.99 || bucket.RemainingFraction > 1 {
					t.Fatalf("5h remaining: %v", bucket.RemainingFraction)
				}
			case "weekly":
				weekly = true
				if bucket.ResetTime != "" {
					t.Fatalf("zero resetAt should be omitted, got %s", bucket.ResetTime)
				}
			case "monthly":
				period = true
				if bucket.ResetTime != "2099-01-01T00:00:00Z" || !strings.Contains(bucket.Description, "resets in") {
					t.Fatalf("period bucket: %+v", bucket)
				}
			}
		}
	}
	if !fiveHour || !weekly || !period {
		t.Fatalf("missing windows: %+v", got.Groups)
	}
	foundCountdown := false
	for _, metric := range got.Summary {
		if metric.Key == "billing_period_reset" && strings.Contains(metric.Unit, "until reset") && metric.Value > 0 {
			foundCountdown = true
		}
		if metric.Key == "monthly_credits" && !strings.Contains(metric.Label, "resets in") {
			t.Fatalf("monthly label missing reset: %s", metric.Label)
		}
	}
	if !foundCountdown {
		t.Fatalf("summary missing billing countdown: %+v", got.Summary)
	}
	joined := strings.Join(sender.calls, "\n")
	if !strings.Contains(joined, "/alpha/usage/summary?since=") {
		t.Fatalf("usage summary was not requested: %s", joined)
	}
	if strings.Contains(joined, "orgId=") {
		t.Fatalf("null org should not be queried: %s", joined)
	}
}

func TestResetClockParsesLiveMillisecondValue(t *testing.T) {
	at, ok := parseRawClock([]byte(`1796064518351`))
	if !ok {
		t.Fatal("expected millisecond reset")
	}
	if got := at.Format(time.RFC3339); got != "2026-11-30T18:48:38Z" {
		t.Fatalf("got %s", got)
	}
	if _, ok := resetFromNumber(0); ok {
		t.Fatal("zero resetAt is absent")
	}
}
