package main

import (
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	providerID = "vibe"
	pluginID   = "vibe"
	pluginName = "Vibe"
)

type config struct {
	// APIBase is the Mistral API origin the CLI talks to.
	APIBase string `yaml:"api_base"`
	// VibeBilling spoofs the Vibe CLI billing attribution: injects
	// metadata.call_type=main_call so Mistral books the call against the
	// Vibe allowance (measured by kaecho/mistral; User-Agent alone does nothing).
	VibeBilling bool `yaml:"vibe_billing"`
	// AllowAPIBilling is a legacy no-op kept so old configs still parse.
	AllowAPIBilling bool `yaml:"allow_api_billing"`
	// BrowserAuthAPIBase serves /vibe/sign-in and the API-key exchange.
	BrowserAuthAPIBase string `yaml:"browser_auth_api_base"`
	// BrowserBaseURL is the origin used by the browser sign-in page.
	BrowserBaseURL string `yaml:"browser_base_url"`
	// ClientVersion is the Vibe release claimed in the User-Agent.
	ClientVersion string `yaml:"client_version"`
	// MaxTokens is used when the client names no output budget.
	MaxTokens int `yaml:"max_tokens"`
	// Temperature is the CLI's own sampling temperature.
	Temperature float64 `yaml:"temperature"`
	// MaxConcurrency bounds simultaneous requests per credential.
	MaxConcurrency int `yaml:"max_concurrency"`
}

var configMu sync.RWMutex
var currentConfig = defaults()

func defaults() config {
	return config{
		VibeBilling:        true,
		APIBase:            "https://api.mistral.ai",
		BrowserAuthAPIBase: "https://console.mistral.ai/api",
		BrowserBaseURL:     "https://console.mistral.ai",
		ClientVersion:      "3.2.0",
		MaxTokens:          32000,
		Temperature:        1.0,
		MaxConcurrency:     3,
	}
}

func getConfig() config { configMu.RLock(); defer configMu.RUnlock(); return currentConfig }

func configure(raw []byte) error {
	c := defaults()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &c); err != nil {
			return fmt.Errorf("invalid plugin configuration")
		}
	}
	c.APIBase = strings.TrimRight(strings.TrimSpace(c.APIBase), "/")
	if !strings.HasPrefix(c.APIBase, "https://") && !strings.HasPrefix(c.APIBase, "http://") {
		return fmt.Errorf("invalid Vibe plugin configuration: api_base must be an http(s) URL")
	}
	c.BrowserAuthAPIBase = strings.TrimRight(strings.TrimSpace(c.BrowserAuthAPIBase), "/")
	if !strings.HasPrefix(c.BrowserAuthAPIBase, "https://") && !strings.HasPrefix(c.BrowserAuthAPIBase, "http://") {
		return fmt.Errorf("invalid Vibe plugin configuration: browser_auth_api_base must be an http(s) URL")
	}
	c.BrowserBaseURL = strings.TrimRight(strings.TrimSpace(c.BrowserBaseURL), "/")
	if !strings.HasPrefix(c.BrowserBaseURL, "https://") && !strings.HasPrefix(c.BrowserBaseURL, "http://") {
		return fmt.Errorf("invalid Vibe plugin configuration: browser_base_url must be an http(s) URL")
	}
	c.ClientVersion = strings.TrimSpace(c.ClientVersion)
	if c.ClientVersion == "" || len(c.ClientVersion) > 32 || strings.ContainsAny(c.ClientVersion, "\r\n\t ") {
		return fmt.Errorf("invalid Vibe plugin configuration: client_version must be a short version string")
	}
	if c.MaxTokens < 1 || c.MaxTokens > 1_000_000 {
		return fmt.Errorf("invalid Vibe plugin configuration: max_tokens must be 1-1000000")
	}
	if c.Temperature < 0 || c.Temperature > 2 {
		return fmt.Errorf("invalid Vibe plugin configuration: temperature must be 0-2")
	}
	if c.MaxConcurrency < 1 || c.MaxConcurrency > 100 {
		return fmt.Errorf("invalid Vibe plugin configuration: max_concurrency must be 1-100")
	}
	configMu.Lock()
	currentConfig = c
	configMu.Unlock()
	return nil
}
