package main

import (
	"encoding/json"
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

// fallbackModels is what the Vibe client ships. Live discovery replaces it as
// soon as the account's catalogue can be read.
var fallbackModels = []modelSeed{
	{ID: "mistral-large-4-0", Name: "Mistral Large 4", Context: 1_048_576, Images: true, Levels: []string{"low", "medium", "high"}},
	{ID: "mistral-vibe-cli-latest", Name: "Mistral Medium 3.5", Context: 262_144, Images: true, Levels: []string{"off", "high"}},
	{ID: "mistral-medium-latest", Name: "Mistral Medium", Context: 262_144, Images: true, Levels: []string{"off", "high"}},
	{ID: "mistral-small-latest", Name: "Mistral Small", Context: 131_072, Images: true, Levels: []string{"off", "high"}},
	{ID: "ministral-3b-latest", Name: "Ministral 3B", Context: 131_072, Images: true},
	{ID: "ministral-8b-latest", Name: "Ministral 8B", Context: 131_072, Images: true},
	{ID: "magistral-medium-latest", Name: "Magistral Medium", Context: 131_072, Levels: []string{"low", "medium", "high"}},
	{ID: "magistral-small-latest", Name: "Magistral Small", Context: 131_072, Levels: []string{"low", "medium", "high"}},
	{ID: "codestral-latest", Name: "Codestral", Context: 262_144},
	{ID: "devstral-medium-latest", Name: "Devstral Medium", Context: 262_144},
	{ID: "devstral-small-latest", Name: "Devstral Small", Context: 131_072},
	{ID: "pixtral-large-latest", Name: "Pixtral Large", Context: 131_072, Images: true},
	{ID: "open-mistral-nemo", Name: "Mistral Nemo", Context: 131_072},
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
		URL:    c.apiBase() + "/v1/models",
		Headers: http.Header{
			"Accept":        {"application/json"},
			"Authorization": {"Bearer " + c.APIKey},
			"User-Agent":    {vibeUserAgent()},
		},
	})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return staticModels(), nil
	}
	var listing struct {
		Data []struct {
			ID               string `json:"id"`
			Name             string `json:"name"`
			MaxContextLength int64  `json:"max_context_length"`
			ContextLength    int64  `json:"context_length"`
			Capabilities     struct {
				Vision bool `json:"vision"`
			} `json:"capabilities"`
		} `json:"data"`
	}
	if json.Unmarshal(resp.Body, &listing) != nil || len(listing.Data) == 0 {
		return staticModels(), nil
	}
	seen := map[string]bool{}
	models := make([]pluginapi.ModelInfo, 0, len(listing.Data))
	for _, item := range listing.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] || !isChatModel(id) {
			continue
		}
		seen[id] = true
		context := item.MaxContextLength
		if context == 0 {
			context = item.ContextLength
		}
		levels := reasoningLevels(id)
		models = append(models, modelInfo(id, item.Name, context, item.Capabilities.Vision || hasVisionName(id), levels))
	}
	if len(models) == 0 {
		return staticModels(), nil
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return pluginapi.ModelResponse{Provider: providerID, Models: models}, nil
}

// isChatModel filters out embedding, OCR and audio endpoints the catalogue also lists.
func isChatModel(id string) bool {
	lower := strings.ToLower(id)
	for _, marker := range []string{"embed", "ocr", "moderation", "transcribe", "tts", "audio", "voxtral"} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}

func hasVisionName(id string) bool {
	lower := strings.ToLower(id)
	return strings.Contains(lower, "pixtral") || strings.Contains(lower, "vision")
}

func reasoningLevels(id string) []string {
	lower := strings.ToLower(id)
	switch {
	case strings.Contains(lower, "magistral"):
		return []string{"low", "medium", "high"}
	case strings.Contains(lower, "large-4"), strings.Contains(lower, "medium-3"), strings.Contains(lower, "vibe-cli"):
		return []string{"low", "medium", "high"}
	default:
		return nil
	}
}
