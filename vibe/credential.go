package main

import (
	"encoding/json"
	"errors"
	"strings"
)

// credential is the persisted auth record for one Mistral account.
type credential struct {
	Type    string `json:"type"`
	APIKey  string `json:"api_key"`
	Label   string `json:"label,omitempty"`
	Email   string `json:"email,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
}

func readCredential(storage []byte, attributes map[string]string) (credential, error) {
	var c credential
	if len(storage) > 0 {
		if err := json.Unmarshal(storage, &c); err != nil {
			return c, errors.New("invalid Vibe credential")
		}
	}
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.APIKey == "" && attributes != nil {
		c.APIKey = strings.TrimSpace(attributes["api_key"])
	}
	if c.APIKey == "" {
		return c, errors.New("Vibe credential has no API key")
	}
	if strings.ContainsAny(c.APIKey, "\r\n\t ") {
		return c, errors.New("Vibe API key contains whitespace")
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = getConfig().APIBase
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	return c, nil
}

// apiBase is the Mistral API origin this account talks to.
func (c credential) apiBase() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return getConfig().APIBase
}

func (c credential) label() string {
	if strings.TrimSpace(c.Email) != "" {
		return strings.TrimSpace(c.Email)
	}
	if strings.TrimSpace(c.Label) != "" {
		return strings.TrimSpace(c.Label)
	}
	return "Mistral"
}
