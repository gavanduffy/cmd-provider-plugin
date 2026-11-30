package main

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const accountsPath = "/plugins/" + pluginID + "/accounts"

// handleAccounts imports a Mistral API key without the browser sign-in, for a
// CPA host that cannot open a browser.
func handleAccounts(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	if req.Method == http.MethodGet {
		return managementJSON(http.StatusOK, map[string]any{
			"provider": providerID,
			"import":   `POST {"api_key":"..."} to this path`,
		}), nil
	}
	if req.Method != http.MethodPost {
		return managementJSON(http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"}), nil
	}
	var body struct {
		APIKey string `json:"api_key"`
		Label  string `json:"label"`
		Email  string `json:"email"`
	}
	if len(req.Body) > 16<<10 || json.Unmarshal(req.Body, &body) != nil {
		return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid JSON body"}), nil
	}
	key := strings.TrimSpace(body.APIKey)
	if key == "" || strings.ContainsAny(key, "\r\n\t ") {
		return managementJSON(http.StatusBadRequest, map[string]any{"error": "api_key is required"}), nil
	}
	storage, _ := json.Marshal(credential{Type: providerID, APIKey: key, Label: body.Label, Email: body.Email})
	var saved pluginapi.HostAuthSaveResponse
	if err := hostRPC("host.auth.save", pluginapi.HostAuthSaveRequest{
		Name: "vibe-" + authID(key)[:12] + ".json",
		JSON: storage,
	}, &saved); err != nil {
		return managementJSON(http.StatusBadGateway, map[string]any{"error": "could not save the credential"}), nil
	}
	return managementJSON(http.StatusCreated, map[string]any{
		"file_name": saved.Name,
		"path":      saved.Path,
		"label":     firstNonEmpty(body.Email, body.Label, "Mistral"),
	}), nil
}

func managementJSON(status int, payload any) pluginapi.ManagementResponse {
	raw, _ := json.Marshal(payload)
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": {"application/json; charset=utf-8"}},
		Body:       raw,
	}
}
