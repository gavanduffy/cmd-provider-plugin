package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// quotaDescription names the provider this quota reader serves.
func quotaDescription() pluginapi.QuotaDescribeResponse {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{providerID},
		DisplayName:        pluginName,
		SupportsReset:      false,
	}
}

// quotaFetch reads the Vibe account plan from the console whoami endpoint and
// the monthly budgets from the public billing API. BrowserAuthAPIBase already
// ends in /api, so whoami is /vibe/whoami, the path the CLI appends to a
// console origin of https://console.mistral.ai.
func quotaFetch(req pluginapi.QuotaFetchRequest, sender httpSender) (pluginapi.QuotaFetchResponse, error) {
	cred, err := readCredential(req.StorageJSON, req.Attributes)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	headers := http.Header{
		"Accept":        {"application/json"},
		"Authorization": {"Bearer " + cred.APIKey},
		"User-Agent":    {vibeUserAgent()},
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     getConfig().BrowserAuthAPIBase + "/vibe/whoami",
		Headers: headers,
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
		PlanType               string `json:"plan_type"`
		PlanName               string `json:"plan_name"`
		HasPaidVibeEntitlement bool   `json:"has_paid_vibe_entitlement"`
		OrganizationKind       string `json:"organization_kind"`
	}
	if json.Unmarshal(resp.Body, &whoami) != nil {
		return pluginapi.QuotaFetchResponse{}, errors.New("Mistral quota response is invalid")
	}
	now := time.Now().UTC()
	summary := []pluginapi.QuotaMetric{
		{Key: "plan_name", Label: "Plan", Value: 0, Unit: whoami.PlanName},
	}
	if whoami.HasPaidVibeEntitlement {
		summary = append(summary, pluginapi.QuotaMetric{Key: "paid_entitlement", Label: "Vibe entitlement", Value: 1, Unit: "active"})
	}
	budgets := vibeBudgets(sender, cred.apiBase(), headers)
	var buckets []pluginapi.QuotaBucket
	for _, item := range []struct {
		key   string
		label string
		entry *vibeBudgetDetail
	}{
		{key: "vibe_budget_reset", label: "Vibe Code budget", entry: budgets.Vibe},
		{key: "api_budget_reset", label: "API budget", entry: budgets.API},
	} {
		if item.entry == nil || item.entry.InitialBudget <= 0 {
			continue
		}
		resetAt, hasReset := parseClock(item.entry.ResetAt)
		bucket := budgetBucket(item.label, item.entry, resetAt, hasReset, now)
		buckets = append(buckets, bucket)
		if hasReset {
			if metric, ok := untilMetric(item.key, item.label, resetAt, now); ok {
				summary = append(summary, metric)
			}
		}
	}
	out := pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{
			Plan:     whoami.PlanName,
			TierName: whoami.PlanType,
			TierID:   whoami.PlanType,
		},
		Summary: summary,
	}
	if len(buckets) > 0 {
		out.Groups = []pluginapi.QuotaGroup{{DisplayName: "Budgets", Buckets: buckets}}
	}
	return out, nil
}

type vibeBudgetDetail struct {
	UsagePercentage float64 `json:"usage_percentage"`
	InitialBudget   float64 `json:"initial_budget"`
	Currency        string  `json:"currency"`
	ResetAt         string  `json:"reset_at"`
}

type vibeBudgetRead struct {
	Vibe *vibeBudgetDetail
	API  *vibeBudgetDetail
}

func vibeBudgets(sender httpSender, apiBase string, headers http.Header) vibeBudgetRead {
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     strings.TrimRight(apiBase, "/") + "/v1/billing/budget",
		Headers: headers,
	})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return vibeBudgetRead{}
	}
	var payload struct {
		VibeBudget *vibeBudgetDetail `json:"vibe_budget"`
		APIBudget  *vibeBudgetDetail `json:"api_budget"`
	}
	if json.Unmarshal(resp.Body, &payload) != nil {
		return vibeBudgetRead{}
	}
	return vibeBudgetRead{Vibe: payload.VibeBudget, API: payload.APIBudget}
}

func budgetBucket(label string, entry *vibeBudgetDetail, resetAt time.Time, hasReset bool, now time.Time) pluginapi.QuotaBucket {
	fraction := budgetRemainingFraction(entry.UsagePercentage)
	remaining := entry.InitialBudget * fraction
	currency := entry.Currency
	if currency == "" {
		currency = "USD"
	}
	description := fmt.Sprintf("%s · %s of %s", label, money(remaining, currency), money(entry.InitialBudget, currency))
	reset := ""
	if hasReset {
		reset = resetAt.UTC().Format(time.RFC3339)
		description += " · " + resetPhrase(resetAt, now)
	}
	return pluginapi.QuotaBucket{
		Window:            "monthly",
		RemainingFraction: fraction,
		ResetTime:         reset,
		Description:       description,
	}
}

func budgetRemainingFraction(usagePercentage float64) float64 {
	if math.IsNaN(usagePercentage) || math.IsInf(usagePercentage, 0) {
		return 0
	}
	remaining := (100 - usagePercentage) / 100
	if remaining < 0 {
		return 0
	}
	if remaining > 1 {
		return 1
	}
	return remaining
}

func money(amount float64, currency string) string {
	if currency == "USD" || currency == "" {
		return "$" + trimAmount(amount)
	}
	return trimAmount(amount) + " " + currency
}

func trimAmount(value float64) string {
	return fmt.Sprintf("%.2f", value)
}

func untilMetric(key, label string, at, now time.Time) (pluginapi.QuotaMetric, bool) {
	if at.IsZero() {
		return pluginapi.QuotaMetric{}, false
	}
	diff := at.Sub(now)
	if diff <= 0 {
		return pluginapi.QuotaMetric{Key: key, Label: label, Value: 0, Unit: "minutes until reset"}, true
	}
	minutes := int(math.Ceil(diff.Minutes()))
	if minutes < 60 {
		return pluginapi.QuotaMetric{Key: key, Label: label, Value: float64(minutes), Unit: "minutes until reset"}, true
	}
	hours := minutes / 60
	if hours < 24 {
		unit := "hours until reset"
		if hours == 1 {
			unit = "hour until reset"
		}
		return pluginapi.QuotaMetric{Key: key, Label: label, Value: float64(hours), Unit: unit}, true
	}
	days := hours / 24
	unit := "days until reset"
	if days == 1 {
		unit = "day until reset"
	}
	return pluginapi.QuotaMetric{Key: key, Label: label, Value: float64(days), Unit: unit}, true
}

func resetPhrase(at, now time.Time) string {
	diff := at.Sub(now)
	if diff <= 0 {
		return "resets soon"
	}
	minutes := int(math.Ceil(diff.Minutes()))
	if minutes < 60 {
		return fmt.Sprintf("resets in %dm", minutes)
	}
	hours := minutes / 60
	remain := minutes % 60
	if hours < 24 {
		if remain > 0 {
			return fmt.Sprintf("resets in %dh %dm", hours, remain)
		}
		return fmt.Sprintf("resets in %dh", hours)
	}
	days := hours / 24
	if days == 1 {
		return "resets in 1 day"
	}
	return fmt.Sprintf("resets in %d days", days)
}

func parseClock(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

func quotaReset() (pluginapi.QuotaResetResponse, error) {
	return pluginapi.QuotaResetResponse{}, nil
}
