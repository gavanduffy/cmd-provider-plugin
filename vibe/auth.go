package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type loginFlow struct {
	ProcessID string
	PollURL   string
	Verifier  string
	Expires   time.Time
}

var loginMu sync.Mutex
var loginFlows = map[string]loginFlow{}

func parseAuth(req pluginapi.AuthParseRequest) (pluginapi.AuthParseResponse, error) {
	var raw credential
	if err := json.Unmarshal(req.RawJSON, &raw); err != nil {
		if req.Provider == providerID {
			return pluginapi.AuthParseResponse{}, errors.New("Vibe auth record has invalid JSON")
		}
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	if req.Provider != "" && req.Provider != providerID {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	if raw.Type != "" && raw.Type != providerID && raw.Type != "mistral-vibe" {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	key := strings.TrimSpace(raw.APIKey)
	if key == "" || strings.ContainsAny(key, "\r\n\t ") {
		return pluginapi.AuthParseResponse{}, errors.New("Vibe auth record has no usable API key")
	}
	normalized, _ := json.Marshal(credential{Type: providerID, APIKey: key, Label: raw.Label, Email: raw.Email, BaseURL: raw.BaseURL})
	var metadata map[string]any
	_ = json.Unmarshal(normalized, &metadata)
	auth := pluginapi.AuthData{
		Provider:    providerID,
		ID:          authID(key),
		FileName:    req.FileName,
		Label:       firstNonEmpty(raw.Email, raw.Label, "Mistral"),
		StorageJSON: normalized,
		Metadata:    metadata,
		Attributes:  map[string]string{"api_key": key},
	}
	return pluginapi.AuthParseResponse{Handled: true, Auth: auth}, nil
}

func refreshAuth(req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	c, err := readCredential(req.StorageJSON, req.Attributes)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, err
	}
	storage := req.StorageJSON
	if len(storage) == 0 {
		storage, _ = json.Marshal(credential{Type: providerID, APIKey: c.APIKey, Label: "Mistral"})
	}
	return pluginapi.AuthRefreshResponse{Auth: pluginapi.AuthData{
		Provider: req.AuthProvider, ID: req.AuthID, StorageJSON: storage,
		Metadata: req.Metadata, Attributes: map[string]string{"api_key": c.APIKey},
	}}, nil
}

func startLogin(req pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	verifier, err := randomToken(32)
	if err != nil {
		return pluginapi.AuthLoginStartResponse{}, errors.New("cannot create sign-in verifier")
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	body, _ := json.Marshal(map[string]string{"code_challenge": challenge, "code_challenge_method": "S256"})
	resp, err := cpaSender{callbackID: callbackIDOf(req.Metadata)}.Do(pluginapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     getConfig().BrowserAuthAPIBase + "/vibe/sign-in",
		Headers: http.Header{"Accept": {"application/json"}, "Content-Type": {"application/json"}, "User-Agent": {vibeUserAgent()}},
		Body:    body,
	})
	if err != nil {
		return pluginapi.AuthLoginStartResponse{}, errors.New("Mistral sign-in is unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.AuthLoginStartResponse{}, fmt.Errorf("Mistral sign-in refused with HTTP %d", resp.StatusCode)
	}
	var start struct {
		ProcessID  string          `json:"process_id"`
		SignInURL  string          `json:"sign_in_url"`
		PollURL    string          `json:"poll_url"`
		ExpiresAt  json.RawMessage `json:"expires_at"`
		ExpiresAlt json.RawMessage `json:"expiresAt"`
	}
	if json.Unmarshal(resp.Body, &start) != nil || start.ProcessID == "" || start.SignInURL == "" || start.PollURL == "" {
		return pluginapi.AuthLoginStartResponse{}, errors.New("Mistral sign-in returned an invalid response")
	}
	if !validSignInURL(start.SignInURL) {
		return pluginapi.AuthLoginStartResponse{}, errors.New("Mistral sign-in returned an untrusted browser URL")
	}
	if !validPollURL(start.PollURL) {
		return pluginapi.AuthLoginStartResponse{}, errors.New("Mistral sign-in returned an untrusted poll URL")
	}
	expires := parseExpiry(firstJSON(start.ExpiresAt, start.ExpiresAlt), time.Now().Add(10*time.Minute))
	state, err := randomToken(24)
	if err != nil {
		return pluginapi.AuthLoginStartResponse{}, errors.New("cannot create sign-in state")
	}
	loginMu.Lock()
	pruneLogins(time.Now())
	loginFlows[state] = loginFlow{ProcessID: start.ProcessID, PollURL: start.PollURL, Verifier: verifier, Expires: expires}
	loginMu.Unlock()
	return pluginapi.AuthLoginStartResponse{Provider: providerID, URL: start.SignInURL, State: state, ExpiresAt: expires}, nil
}

func pollLogin(req pluginapi.AuthLoginPollRequest) (pluginapi.AuthLoginPollResponse, error) {
	loginMu.Lock()
	flow, ok := loginFlows[req.State]
	loginMu.Unlock()
	if !ok {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in session not found"}, nil
	}
	if time.Now().After(flow.Expires) {
		loginMu.Lock()
		delete(loginFlows, req.State)
		loginMu.Unlock()
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in expired"}, nil
	}
	resp, err := cpaSender{callbackID: callbackIDOf(req.Metadata)}.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     flow.PollURL,
		Headers: http.Header{"Accept": {"application/json"}, "User-Agent": {vibeUserAgent()}},
	})
	if err != nil {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: "waiting for browser sign-in"}, nil
	}
	if resp.StatusCode == http.StatusGone {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in expired"}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: "waiting for browser sign-in"}, nil
	}
	var poll struct {
		Status        string `json:"status"`
		ExchangeToken string `json:"exchange_token"`
		Message       string `json:"message"`
	}
	if json.Unmarshal(resp.Body, &poll) != nil {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: "waiting for browser sign-in"}, nil
	}
	switch poll.Status {
	case "pending", "":
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: firstNonEmpty(poll.Message, "waiting for browser sign-in")}, nil
	case "completed":
		if poll.ExchangeToken == "" {
			return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in completed without an exchange token"}, nil
		}
		key, err := exchangeLogin(flow, poll.ExchangeToken, callbackIDOf(req.Metadata))
		if err != nil {
			return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: err.Error()}, nil
		}
		loginMu.Lock()
		delete(loginFlows, req.State)
		loginMu.Unlock()
		storage, _ := json.Marshal(credential{Type: providerID, APIKey: key, Label: "Mistral"})
		return pluginapi.AuthLoginPollResponse{
			Status: pluginapi.AuthLoginStatusSuccess,
			Auth: pluginapi.AuthData{
				Provider: providerID, ID: authID(key), FileName: "vibe-" + authID(key)[:12] + ".json",
				Label: "Mistral", StorageJSON: storage,
				Metadata:   map[string]any{"type": providerID, "api_key": key, "label": "Mistral"},
				Attributes: map[string]string{"api_key": key},
			},
		}, nil
	case "expired":
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in expired"}, nil
	case "denied":
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in was denied"}, nil
	case "error":
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: firstNonEmpty(poll.Message, "sign-in failed")}, nil
	default:
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in returned an unknown state"}, nil
	}
}

func exchangeLogin(flow loginFlow, exchangeToken, callbackID string) (string, error) {
	body, _ := json.Marshal(map[string]string{"exchange_token": exchangeToken, "code_verifier": flow.Verifier})
	resp, err := cpaSender{callbackID: callbackID}.Do(pluginapi.HTTPRequest{
		Method: http.MethodPost,
		URL:    getConfig().BrowserAuthAPIBase + "/vibe/sign-in/" + flow.ProcessID + "/exchange",
		Headers: http.Header{
			"Accept":       {"application/json"},
			"Content-Type": {"application/json"},
			"User-Agent":   {vibeUserAgent()},
		},
		Body: body,
	})
	if err != nil {
		return "", errors.New("could not exchange the sign-in")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Mistral refused the key exchange with HTTP %d", resp.StatusCode)
	}
	var out struct {
		APIKey string `json:"api_key"`
	}
	if json.Unmarshal(resp.Body, &out) != nil || strings.TrimSpace(out.APIKey) == "" {
		return "", errors.New("Mistral did not return an API key")
	}
	return strings.TrimSpace(out.APIKey), nil
}

func vibeUserAgent() string {
	return "mistral-client-python/Mistral-Vibe/" + getConfig().ClientVersion
}

func validSignInURL(raw string) bool {
	return validURLUnderBase(raw, getConfig().BrowserBaseURL)
}

func validPollURL(raw string) bool {
	return validURLUnderBase(raw, getConfig().BrowserAuthAPIBase)
}

func validURLUnderBase(raw, baseURL string) bool {
	base, err := url.Parse(baseURL)
	if err != nil || base.Scheme == "" || base.Hostname() == "" {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if !strings.EqualFold(parsed.Scheme, base.Scheme) || !strings.EqualFold(parsed.Hostname(), base.Hostname()) {
		return false
	}
	if effectivePort(parsed) != effectivePort(base) {
		return false
	}
	basePath := path.Clean("/" + strings.TrimLeft(base.Path, "/"))
	requestPath := path.Clean("/" + strings.TrimLeft(parsed.Path, "/"))
	if basePath == "/" {
		return true
	}
	return requestPath == basePath || strings.HasPrefix(requestPath, basePath+"/")
}

func effectivePort(parsed *url.URL) string {
	if port := parsed.Port(); port != "" {
		return port
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

func authID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func callbackIDOf(metadata map[string]any) string {
	if metadata == nil {
		return ""
	}
	v, _ := metadata["host_callback_id"].(string)
	return v
}

func pruneLogins(now time.Time) {
	for state, flow := range loginFlows {
		if now.After(flow.Expires) {
			delete(loginFlows, state)
		}
	}
}

func parseExpiry(raw json.RawMessage, fallback time.Time) time.Time {
	if len(raw) == 0 {
		return fallback
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339, strings.ReplaceAll(s, "Z", "+00:00")); err == nil {
			return t
		}
	}
	return fallback
}

func firstJSON(values ...json.RawMessage) json.RawMessage {
	for _, v := range values {
		if len(v) > 0 && string(v) != "null" {
			return v
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

var _ = pluginabi.ABIVersion
