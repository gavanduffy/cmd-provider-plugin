package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// quotaDescription names the provider this quota reader serves.
func quotaDescription() pluginapi.QuotaDescribeResponse {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{providerID},
		DisplayName:        pluginName,
		SupportsReset:     false,
	}
}

// quotaFetch reads the Vibe account's plan from the console whoami endpoint.
// The whoami response carries the plan name, tier and entitlement flag, which
// is the quota Mistral's own CLI surfaces for its API keys.
func quotaFetch(req pluginapi.QuotaFetchRequest, sender httpSender) (pluginapi.QuotaFetchResponse, error) {
	cred, err := readCredential(req.StorageJSON, req.Attributes)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodGet,
		URL:    getConfig().BrowserAuthAPIBase + "/api/vibe/whoami",
		Headers: http.Header{
			"Accept":        {"application/json"},
			"Authorization": {"Bearer " + cred.APIKey},
			"User-Agent":    {vibeUserAgent()},
		},
	})
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, errors.New("Mistral quota endpoint is unavailable")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return pluginapi.QuotaFetchResponse{}, errors.New("Mistral rejected the API key")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.QuotaFetchResponse{}, errors.New("Mistral quota endpoint refused the request")
	}
	var whoami struct {
		PlanType              string `json:"plan_type"`
		PlanName              string `json:"plan_name"`
		HasPaidVibeEntitlement bool   `json:"has_paid_vibe_entitlement"`
		OrganizationKind      string `json:"organization_kind"`
	}
	if json.Unmarshal(resp.Body, &whoami) != nil {
		return pluginapi.QuotaFetchResponse{}, errors.New("Mistral quota response is invalid")
	}
	summary := []pluginapi.QuotaMetric{
		{Key: "plan_name", Label: "Plan", Value: 0, Unit: whoami.PlanName},
	}
	if whoami.HasPaidVibeEntitlement {
		summary = append(summary, pluginapi.QuotaMetric{Key: "paid_entitlement", Label: "Vibe entitlement", Value: 1, Unit: "active"})
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{
			Plan:     whoami.PlanName,
			TierName: whoami.PlanType,
			TierID:   whoami.PlanType,
		},
		Summary: summary,
	}, nil
}

func quotaReset() (pluginapi.QuotaResetResponse, error) {
	return pluginapi.QuotaResetResponse{}, nil
}
