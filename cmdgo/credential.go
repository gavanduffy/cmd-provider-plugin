package main

import (
	"encoding/json"
	"errors"
	"strings"
)

// credential is the persisted auth record for one Command Code API key.
type credential struct {
	Type     string `json:"type"`
	APIKey   string `json:"api_key"`
	Label    string `json:"label,omitempty"`
	Email    string `json:"email,omitempty"`
	UserID   string `json:"user_id,omitempty"`
	UserName string `json:"user_name,omitempty"`
	KeyName  string `json:"key_name,omitempty"`
	BaseURL  string `json:"base_url,omitempty"`
}

func readCredential(storage []byte, attributes map[string]string) (credential, error) {
	var c credential
	if len(storage) > 0 {
		if err := json.Unmarshal(storage, &c); err != nil {
			return c, errors.New("invalid Command Code credential")
		}
	}
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.APIKey == "" && attributes != nil {
		c.APIKey = strings.TrimSpace(attributes["api_key"])
	}
	if c.APIKey == "" {
		return c, errors.New("Command Code credential has no API key")
	}
	if strings.ContainsAny(c.APIKey, "\r\n\t ") {
		return c, errors.New("Command Code API key contains whitespace")
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	return c, nil
}

func (c credential) apiBase() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return getConfig().APIBase
}

func (c credential) label() string {
	return firstNonEmpty(c.Email, c.UserName, c.Label, c.KeyName, "Command Code Go")
}
