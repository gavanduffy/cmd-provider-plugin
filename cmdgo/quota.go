package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func quotaDescription() pluginapi.QuotaDescribeResponse {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{providerID},
		DisplayName:        pluginName,
		SupportsReset:     false,
	}
}

// quotaFetch reads the Command Code account's billing credits, subscription
// and usage summary from the alpha billing endpoints the CLI uses. Credits are
// dollar-denominated, so the summary reports them with the currency format.
func quotaFetch(req pluginapi.QuotaFetchRequest, sender httpSender) (pluginapi.QuotaFetchResponse, error) {
	cred, err := readCredential(req.StorageJSON, req.Attributes)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	base := cred.apiBase()
	authHeaders := http.Header{
		"Accept":        {"application/json"},
		"Authorization": {"Bearer " + cred.APIKey},
		"User-Agent":    {"cli"},
	}
	whoami, err := quotaWhoami(sender, base, authHeaders)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	orgID := strings.TrimSpace(whoami.Org.ID)
	credits, err := quotaCredits(sender, base, authHeaders, orgID)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	subscription, err := quotaSubscription(sender, base, authHeaders, orgID)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	summary := []pluginapi.QuotaMetric{
		{Key: "monthly_credits", Label: "Monthly credits remaining", Value: credits.MonthlyCredits, Format: "currency", Currency: "USD"},
		{Key: "purchased_credits", Label: "Purchased credits remaining", Value: credits.PurchasedCredits, Format: "currency", Currency: "USD"},
		{Key: "free_credits", Label: "Free credits remaining", Value: credits.FreeCredits, Format: "currency", Currency: "USD"},
	}
	out := pluginapi.QuotaFetchResponse{Summary: summary}
	if subscription.PlanID != "" || subscription.Status != "" {
		out.Subscription = &pluginapi.QuotaSubscription{
			Plan:     subscription.PlanID,
			TierName: subscription.Status,
			TierID:   subscription.PlanID,
		}
	}
	return out, nil
}

type quotaWhoamiResult struct {
	User struct {
		UserName string `json:"userName"`
	} `json:"user"`
	Org struct {
		ID     string `json:"id"`
		Login  string `json:"login"`
	} `json:"org"`
}

func quotaWhoami(sender httpSender, base string, headers http.Header) (quotaWhoamiResult, error) {
	var result quotaWhoamiResult
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     base + "/alpha/whoami",
		Headers: headers,
	})
	if err != nil {
		return result, errors.New("Command Code whoami is unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, errors.New("Command Code rejected the API key")
	}
	if json.Unmarshal(resp.Body, &result) != nil {
		return result, errors.New("Command Code whoami response is invalid")
	}
	return result, nil
}

type quotaCreditsResult struct {
	MonthlyCredits   float64 `json:"monthlyCredits"`
	PurchasedCredits  float64 `json:"purchasedCredits"`
	FreeCredits      float64 `json:"freeCredits"`
	PlanID           string  `json:"planId"`
}

func quotaCredits(sender httpSender, base string, headers http.Header, orgID string) (quotaCreditsResult, error) {
	var result quotaCreditsResult
	target := base + "/alpha/billing/credits"
	if orgID != "" {
		target += "?orgId=" + orgID
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     target,
		Headers: headers,
	})
	if err != nil {
		return result, errors.New("Command Code credits endpoint is unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, fmt.Errorf("Command Code credits endpoint refused the request")
	}
	var envelope struct {
		Credits quotaCreditsResult `json:"credits"`
	}
	if json.Unmarshal(resp.Body, &envelope) != nil {
		return result, errors.New("Command Code credits response is invalid")
	}
	return envelope.Credits, nil
}

type quotaSubscriptionResult struct {
	PlanID             string `json:"planId"`
	Status             string `json:"status"`
	CurrentPeriodEnd   string `json:"currentPeriodEnd"`
	CurrentPeriodStart string `json:"currentPeriodStart"`
}

func quotaSubscription(sender httpSender, base string, headers http.Header, orgID string) (quotaSubscriptionResult, error) {
	var result quotaSubscriptionResult
	target := base + "/alpha/billing/subscriptions"
	if orgID != "" {
		target += "?orgId=" + orgID
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     target,
		Headers: headers,
	})
	if err != nil {
		return result, errors.New("Command Code subscription endpoint is unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, errors.New("Command Code subscription endpoint refused the request")
	}
	var envelope struct {
		Data quotaSubscriptionResult `json:"data"`
	}
	if json.Unmarshal(resp.Body, &envelope) != nil {
		return result, errors.New("Command Code subscription response is invalid")
	}
	return envelope.Data, nil
}

func quotaReset() (pluginapi.QuotaResetResponse, error) {
	return pluginapi.QuotaResetResponse{}, nil
}
