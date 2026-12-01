package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type modelSeed struct {
	ID      string
	Name    string
	Context int64
	Images  bool
	Levels  []string
}

// fallbackModels contains the requested Vibe models for hosts that only query
// the static catalogue. Authenticated discovery uses the account's live list.
var fallbackModels = []modelSeed{
	{ID: "zai-glm-5-3", Name: "GLM 5.3", Context: 1_048_576},
	{ID: "zai-glm-5-3-flash", Name: "GLM 5.3 Flash", Context: 1_048_576, Images: true},
	{ID: "deepseek-v4-1-flash-1017", Name: "DeepSeek V4.1 Flash 1017", Context: 1_048_576, Images: true},
	{ID: "mistral-large-4-0", Name: "Mistral Large 4", Context: 1_048_576, Images: true, Levels: []string{"low", "medium", "high"}},
	{ID: "mistral-medium-3.5", Name: "Mistral Medium 3.5", Context: 262_144, Images: true, Levels: []string{"off", "high"}},
}

func staticModels() pluginapi.ModelResponse {
	models := make([]pluginapi.ModelInfo, 0, len(fallbackModels))
	for _, m := range fallbackModels {
		models = append(models, modelInfo(m.ID, m.Name, m.Context, m.Images, m.Levels))
	}
	return pluginapi.ModelResponse{Provider: providerID, Models: models}
}

func modelInfo(id, display string, context int64, images bool, levels []string) pluginapi.ModelInfo {
	info := pluginapi.ModelInfo{
		ID:                         id,
		Object:                     "model",
		Created:                    time.Now().Unix(),
		OwnedBy:                    providerID,
		Type:                       "chat",
		DisplayName:                firstNonEmpty(display, id),
		Name:                       id,
		ContextLength:              context,
		InputTokenLimit:            context,
		SupportedInputModalities:   []string{"text"},
		SupportedOutputModalities:  []string{"text"},
		SupportedGenerationMethods: []string{"chat.completions"},
	}
	if images {
		info.SupportedInputModalities = []string{"text", "image"}
	}
	if len(levels) > 0 {
		info.Thinking = &pluginapi.ThinkingSupport{Levels: append([]string(nil), levels...)}
	}
	return info
}

func modelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	c, err := readCredential(req.StorageJSON, req.Attributes)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodGet,
		URL:    c.apiBase() + "/v1/model-catalog?surface=vibe-code",
		Headers: http.Header{
			"Accept":        {"application/json"},
			"Authorization": {"Bearer " + c.APIKey},
		},
	})
	if err != nil {
		return pluginapi.ModelResponse{}, errors.New("Mistral Vibe model catalog is unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.ModelResponse{}, errors.New("Mistral Vibe model catalog refused the request")
	}
	var listing struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(resp.Body, &listing) != nil || listing.Models == nil {
		return pluginapi.ModelResponse{}, errors.New("Mistral Vibe model catalog response is invalid")
	}
	seen := map[string]bool{}
	models := make([]pluginapi.ModelInfo, 0, len(listing.Models))
	for _, raw := range listing.Models {
		var item vibeCatalogEntry
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		id := strings.TrimSpace(item.ID)
		label := strings.TrimSpace(item.Label)
		if id == "" || label == "" || seen[id] || !vibeCatalogEntryAvailable(item) {
			continue
		}
		seen[id] = true
		models = append(models, modelInfo(
			id,
			label,
			item.MaxContextLength,
			item.Capabilities.Vision,
			vibeReasoningLevels(item.Parameters.Reasoning),
		))
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return pluginapi.ModelResponse{Provider: providerID, Models: models}, nil
}

type vibeCatalogEntry struct {
	ID               string          `json:"id"`
	Label            string          `json:"label"`
	Provider         json.RawMessage `json:"provider"`
	Requires         json.RawMessage `json:"requires"`
	MaxContextLength int64           `json:"max_context_length"`
	Parameters       struct {
		Reasoning []string `json:"reasoning"`
	} `json:"parameters"`
	Capabilities struct {
		FunctionCalling bool `json:"function_calling"`
		Vision          bool `json:"vision"`
	} `json:"capabilities"`
}

func vibeCatalogEntryAvailable(item vibeCatalogEntry) bool {
	if !item.Capabilities.FunctionCalling {
		return false
	}
	if raw := bytes.TrimSpace(item.Requires); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		return false
	}
	if raw := bytes.TrimSpace(item.Provider); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		var provider string
		if json.Unmarshal(raw, &provider) != nil || provider != "mistral" {
			return false
		}
	}
	return true
}

func vibeReasoningLevels(levels []string) []string {
	var out []string
	for _, level := range levels {
		if strings.TrimSpace(level) == "" {
			continue
		}
		if level == "none" {
			level = "off"
		}
		out = append(out, level)
	}
	return out
}
