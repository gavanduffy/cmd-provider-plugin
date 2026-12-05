package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func parseAuth(req pluginapi.AuthParseRequest) (pluginapi.AuthParseResponse, error) {
	var raw credential
	if err := json.Unmarshal(req.RawJSON, &raw); err != nil {
		if req.Provider == providerID {
			return pluginapi.AuthParseResponse{}, errors.New("Command Code auth record has invalid JSON")
		}
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	if req.Provider != "" && req.Provider != providerID {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	claimable := raw.Type == providerID || raw.Type == "commandcode-go" || raw.Type == "cmdgo" || raw.Type == "command"
	if !claimable && req.Provider == providerID && strings.TrimSpace(raw.APIKey) != "" {
		claimable = true
	}
	if !claimable {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	key := strings.TrimSpace(raw.APIKey)
	if key == "" || strings.ContainsAny(key, "\r\n\t ") {
		return pluginapi.AuthParseResponse{}, errors.New("Command Code auth record has no usable API key")
	}
	normalized, _ := json.Marshal(credential{
		Type: providerID, APIKey: key, Label: raw.Label, Email: raw.Email,
		UserID: raw.UserID, UserName: raw.UserName, KeyName: raw.KeyName, BaseURL: raw.BaseURL,
	})
	var metadata map[string]any
	_ = json.Unmarshal(normalized, &metadata)
	return pluginapi.AuthParseResponse{Handled: true, Auth: pluginapi.AuthData{
		Provider:    providerID,
		ID:          authID(key),
		FileName:    req.FileName,
		Label:       firstNonEmpty(raw.Email, raw.UserName, raw.Label, raw.KeyName, "Command Code Go"),
		StorageJSON: normalized,
		Metadata:    metadata,
		Attributes:  map[string]string{"api_key": key},
	}}, nil
}

func refreshAuth(req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	c, err := readCredential(req.StorageJSON, req.Attributes)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, err
	}
	return pluginapi.AuthRefreshResponse{Auth: pluginapi.AuthData{
		Provider: req.AuthProvider, ID: req.AuthID, StorageJSON: req.StorageJSON,
		Metadata: req.Metadata, Attributes: map[string]string{"api_key": c.APIKey},
	}}, nil
}

// startLogin binds the CLI's loopback callback and returns the Studio page.
// The key arrives asynchronously in the POST /callback handler.
func startLogin(req pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	state, err := randomToken(32)
	if err != nil {
		return pluginapi.AuthLoginStartResponse{}, errors.New("cannot create sign-in state")
	}
	session, err := bindLoginListener(state)
	if err != nil {
		return pluginapi.AuthLoginStartResponse{}, err
	}
	signInURL := getConfig().StudioBase + "/studio/auth/cli?callback=" +
		urlQueryEscape(session.callbackURL) + "&state=" + urlQueryEscape(state)
	session.signInURL = signInURL
	return pluginapi.AuthLoginStartResponse{
		Provider:  providerID,
		URL:       signInURL,
		State:     state,
		ExpiresAt: session.expires,
		Metadata:  map[string]any{"callback_url": session.callbackURL},
	}, nil
}

func pollLogin(req pluginapi.AuthLoginPollRequest) pluginapi.AuthLoginPollResponse {
	session, ok := snapshotLogin(req.State)
	if !ok {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in session not found"}
	}
	if time.Now().After(session.expires) {
		stopLogin(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "sign-in expired"}
	}
	if session.err != "" {
		stopLogin(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: session.err}
	}
	if session.apiKey == "" {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: "waiting for the browser callback"}
	}
	key := session.apiKey
	userID, userName, keyName := session.userID, session.userName, session.keyName
	stopLogin(req.State)
	storage, _ := json.Marshal(credential{
		Type: providerID, APIKey: key, Label: firstNonEmpty(userName, "Command Code Go"),
		UserID: userID, UserName: userName, KeyName: keyName,
	})
	return pluginapi.AuthLoginPollResponse{
		Status: pluginapi.AuthLoginStatusSuccess,
		Auth: pluginapi.AuthData{
			Provider: providerID, ID: authID(key), FileName: "command-" + authID(key)[:12] + ".json",
			Label: firstNonEmpty(userName, "Command Code Go"), StorageJSON: storage,
			Metadata:   map[string]any{"type": providerID, "api_key": key, "user_name": userName, "key_name": keyName},
			Attributes: map[string]string{"api_key": key},
		},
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
