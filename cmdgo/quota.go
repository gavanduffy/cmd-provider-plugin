package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func quotaDescription() pluginapi.QuotaDescribeResponse {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{providerID},
		DisplayName:        pluginName,
		SupportsReset:      false,
	}
}

// quotaFetch reads the Command Code account's billing credits, subscription
// and usage summary from the alpha billing endpoints the CLI uses. Credits are
// dollar-denominated. Rolling 5-hour and weekly windows, plus the billing
// period end, are reported with the time left until each one resets.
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
	summaryUsage, _ := quotaUsageSummary(sender, base, authHeaders, orgID, subscription.CurrentPeriodStart)
	now := time.Now().UTC()
	periodEnd, hasPeriodEnd := parseClock(subscription.CurrentPeriodEnd)

	monthlyLabel := "Monthly credits remaining"
	if hasPeriodEnd {
		monthlyLabel += " · " + resetPhrase(periodEnd, now)
	}
	summary := []pluginapi.QuotaMetric{
		{Key: "monthly_credits", Label: monthlyLabel, Value: credits.Credits.MonthlyCredits, Format: "currency", Currency: "USD"},
		{Key: "purchased_credits", Label: "Purchased credits remaining", Value: credits.Credits.PurchasedCredits, Format: "currency", Currency: "USD"},
		{Key: "free_credits", Label: "Free credits remaining", Value: credits.Credits.FreeCredits, Format: "currency", Currency: "USD"},
	}
	if metric, ok := untilMetric("five_hour_reset", "5-hour window", credits.Windows.FiveHour.resetAt(), now); ok {
		summary = append(summary, metric)
	}
	if metric, ok := untilMetric("weekly_reset", "Weekly window", credits.Windows.Weekly.resetAt(), now); ok {
		summary = append(summary, metric)
	}
	if hasPeriodEnd {
		if metric, ok := untilMetric("billing_period_reset", "Billing period", periodEnd, now); ok {
			summary = append(summary, metric)
		}
	}

	out := pluginapi.QuotaFetchResponse{Summary: summary}
	if subscription.PlanID != "" || subscription.Status != "" {
		out.Subscription = &pluginapi.QuotaSubscription{
			Plan:     subscription.PlanID,
			TierName: subscription.Status,
			TierID:   subscription.PlanID,
		}
	}
	if buckets := windowBuckets(credits.Windows, now); len(buckets) > 0 {
		out.Groups = append(out.Groups, pluginapi.QuotaGroup{DisplayName: "Usage windows", Buckets: buckets})
	}
	if bucket, ok := billingPeriodBucket(credits.Credits, summaryUsage, periodEnd, hasPeriodEnd, now); ok {
		out.Groups = append(out.Groups, pluginapi.QuotaGroup{DisplayName: "Billing period", Buckets: []pluginapi.QuotaBucket{bucket}})
	}
	return out, nil
}

type quotaWhoamiResult struct {
	User struct {
		UserName string `json:"userName"`
	} `json:"user"`
	Org struct {
		ID    string `json:"id"`
		Login string `json:"login"`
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
	PurchasedCredits float64 `json:"purchasedCredits"`
	FreeCredits      float64 `json:"freeCredits"`
	PlanID           string  `json:"planId"`
}

type quotaWindowEntry struct {
	Used    float64         `json:"used"`
	Cap     float64         `json:"cap"`
	ResetAt json.RawMessage `json:"resetAt"`
}

func (e *quotaWindowEntry) usable() bool {
	return e != nil && !(e.Used == 0 && e.Cap == 0)
}

func (e *quotaWindowEntry) resetAt() time.Time {
	if e == nil {
		return time.Time{}
	}
	at, ok := parseRawClock(e.ResetAt)
	if !ok {
		return time.Time{}
	}
	return at
}

type quotaWindowLimits struct {
	FiveHour *quotaWindowEntry `json:"fiveHour"`
	Weekly   *quotaWindowEntry `json:"weekly"`
}

type quotaCreditsPayload struct {
	Credits quotaCreditsResult
	Windows quotaWindowLimits
}

func quotaCredits(sender httpSender, base string, headers http.Header, orgID string) (quotaCreditsPayload, error) {
	var result quotaCreditsPayload
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     withQuery(base+"/alpha/billing/credits", orgID, ""),
		Headers: headers,
	})
	if err != nil {
		return result, errors.New("Command Code credits endpoint is unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, errors.New("Command Code credits endpoint refused the request")
	}
	var envelope struct {
		Credits      quotaCreditsResult `json:"credits"`
		WindowLimits quotaWindowLimits  `json:"windowLimits"`
	}
	if json.Unmarshal(resp.Body, &envelope) != nil {
		return result, errors.New("Command Code credits response is invalid")
	}
	result.Credits = envelope.Credits
	result.Windows = envelope.WindowLimits
	return result, nil
}

type quotaSubscriptionResult struct {
	PlanID             string `json:"planId"`
	Status             string `json:"status"`
	CurrentPeriodEnd   string `json:"currentPeriodEnd"`
	CurrentPeriodStart string `json:"currentPeriodStart"`
}

func quotaSubscription(sender httpSender, base string, headers http.Header, orgID string) (quotaSubscriptionResult, error) {
	var result quotaSubscriptionResult
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     withQuery(base+"/alpha/billing/subscriptions", orgID, ""),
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

type quotaUsageSummaryResult struct {
	TotalCost  float64 `json:"totalCost"`
	TotalCount float64 `json:"totalCount"`
	Present    bool
}

func quotaUsageSummary(sender httpSender, base string, headers http.Header, orgID, since string) (quotaUsageSummaryResult, error) {
	var result quotaUsageSummaryResult
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     withQuery(base+"/alpha/usage/summary", orgID, since),
		Headers: headers,
	})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, errors.New("Command Code usage summary is unavailable")
	}
	if json.Unmarshal(resp.Body, &result) != nil {
		return quotaUsageSummaryResult{}, errors.New("Command Code usage summary is invalid")
	}
	result.Present = true
	return result, nil
}

func withQuery(raw, orgID, since string) string {
	values := url.Values{}
	if strings.TrimSpace(orgID) != "" {
		values.Set("orgId", orgID)
	}
	if strings.TrimSpace(since) != "" {
		values.Set("since", since)
	}
	if encoded := values.Encode(); encoded != "" {
		return raw + "?" + encoded
	}
	return raw
}

func windowBuckets(limits quotaWindowLimits, now time.Time) []pluginapi.QuotaBucket {
	var buckets []pluginapi.QuotaBucket
	for _, item := range []struct {
		window string
		label  string
		entry  *quotaWindowEntry
	}{
		{window: "5h", label: "5-hour", entry: limits.FiveHour},
		{window: "weekly", label: "Weekly", entry: limits.Weekly},
	} {
		if !item.entry.usable() {
			continue
		}
		description := fmt.Sprintf("%s · %s / %s credits", item.label, creditAmount(item.entry.Used), creditAmount(item.entry.Cap))
		reset := ""
		if at := item.entry.resetAt(); !at.IsZero() {
			reset = at.UTC().Format(time.RFC3339)
			description += " · " + resetPhrase(at, now)
		}
		buckets = append(buckets, pluginapi.QuotaBucket{
			Window:            item.window,
			RemainingFraction: remainingFraction(item.entry.Used, item.entry.Cap),
			ResetTime:         reset,
			Description:       description,
		})
	}
	return buckets
}

func billingPeriodBucket(credits quotaCreditsResult, usage quotaUsageSummaryResult, periodEnd time.Time, hasPeriodEnd bool, now time.Time) (pluginapi.QuotaBucket, bool) {
	if !hasPeriodEnd {
		return pluginapi.QuotaBucket{}, false
	}
	remaining := credits.MonthlyCredits + credits.PurchasedCredits + credits.FreeCredits
	description := "Monthly credits · " + resetPhrase(periodEnd, now)
	fraction := 1.0
	if remaining < 0 {
		fraction = 0
	}
	if usage.Present {
		pool := remaining + usage.TotalCost
		if pool > 0 {
			fraction = remaining / pool
		} else {
			fraction = 0
		}
		description = fmt.Sprintf("Monthly credits · %s used · %s", currencyAmount(usage.TotalCost), resetPhrase(periodEnd, now))
	}
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	return pluginapi.QuotaBucket{
		Window:            "monthly",
		RemainingFraction: fraction,
		ResetTime:         periodEnd.UTC().Format(time.RFC3339),
		Description:       description,
	}, true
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

func remainingFraction(used, cap float64) float64 {
	if cap <= 0 {
		return 0
	}
	remaining := (cap - used) / cap
	if remaining < 0 {
		return 0
	}
	if remaining > 1 {
		return 1
	}
	return remaining
}

func creditAmount(value float64) string {
	return strconv.FormatFloat(value, 'f', 2, 64)
}

func currencyAmount(value float64) string {
	return "$" + creditAmount(value)
}

func parseRawClock(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, false
	}
	var number float64
	if json.Unmarshal(raw, &number) == nil {
		return resetFromNumber(number)
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return time.Time{}, false
	}
	return parseClock(text)
}

func parseClock(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	if isDigits(value) {
		number, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return time.Time{}, false
		}
		return resetFromNumber(number)
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

func resetFromNumber(number float64) (time.Time, bool) {
	if number <= 0 || math.IsNaN(number) || math.IsInf(number, 0) {
		return time.Time{}, false
	}
	seconds := number
	if number >= 1e12 {
		seconds = number / 1000
	}
	whole := int64(seconds)
	fraction := seconds - float64(whole)
	return time.Unix(whole, int64(fraction*float64(time.Second))).UTC(), true
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func quotaReset() (pluginapi.QuotaResetResponse, error) {
	return pluginapi.QuotaResetResponse{}, nil
}
