package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type goModel struct {
	ID      string
	Name    string
	Context int64
}

// fallbackModels is a small offline catalogue. Live discovery from the public
// provider listing replaces it whenever the network allows.
var fallbackModels = []goModel{
	{ID: "deepseek/deepseek-v4-pro", Name: "DeepSeek V4 Pro", Context: 1_000_000},
	{ID: "deepseek/deepseek-v4-flash", Name: "DeepSeek V4 Flash", Context: 1_000_000},
	{ID: "moonshotai/kimi-k2.6", Name: "Kimi K2.6", Context: 262_144},
	{ID: "zai-org/glm-5.3", Name: "GLM-5.3", Context: 200_000},
	{ID: "minimax/minimax-m3", Name: "MiniMax M3", Context: 200_000},
	{ID: "qwen/qwen3.7-max", Name: "Qwen3.7 Max", Context: 1_000_000},
	{ID: "xai/grok-4.5", Name: "Grok 4.5", Context: 256_000},
	{ID: "gpt-5.6-luna", Name: "GPT-5.6 Luna", Context: 400_000},
	{ID: "meta/muse-spark-1.2-contributor", Name: "Muse Spark 1.2 Contributor", Context: 200_000},
}

func staticModels() pluginapi.ModelResponse {
	models := make([]pluginapi.ModelInfo, 0, len(fallbackModels))
	for _, m := range fallbackModels {
		models = append(models, modelInfo(m))
	}
	return pluginapi.ModelResponse{Provider: providerID, Models: models}
}

func modelInfo(m goModel) pluginapi.ModelInfo {
	contextLength := m.Context
	if contextLength <= 0 {
		contextLength = 262_144
	}
	return pluginapi.ModelInfo{
		ID:                         m.ID,
		Object:                     "model",
		Created:                    time.Now().Unix(),
		OwnedBy:                    providerID,
		Type:                       "chat",
		DisplayName:                firstNonEmpty(m.Name, m.ID),
		Name:                       m.ID,
		ContextLength:              contextLength,
		InputTokenLimit:            contextLength,
		OutputTokenLimit:           int64(getConfig().MaxTokens),
		MaxCompletionTokens:        int64(getConfig().MaxTokens),
		SupportedInputModalities:   []string{"text"},
		SupportedOutputModalities:  []string{"text"},
		SupportedGenerationMethods: []string{"chat.completions"},
	}
}

func modelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	if _, err := readCredential(req.StorageJSON, req.Attributes); err != nil {
		return pluginapi.ModelResponse{}, err
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     getConfig().APIBase + "/provider/v1/models",
		Headers: http.Header{"Accept": {"application/json"}},
	})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return staticModels(), nil
	}
	var listing struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			ContextLength int64  `json:"context_length"`
			ContextWindow int64  `json:"context_window"`
		} `json:"data"`
	}
	if json.Unmarshal(resp.Body, &listing) != nil || len(listing.Data) == 0 {
		return staticModels(), nil
	}
	seen := map[string]bool{}
	models := make([]pluginapi.ModelInfo, 0, len(listing.Data))
	for _, item := range listing.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] || !isGoModel(id) {
			continue
		}
		seen[id] = true
		contextLength := item.ContextLength
		if contextLength <= 0 {
			contextLength = item.ContextWindow
		}
		models = append(models, modelInfo(goModel{ID: id, Name: item.Name, Context: contextLength}))
	}
	if len(models) == 0 {
		return staticModels(), nil
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return pluginapi.ModelResponse{Provider: providerID, Models: models}, nil
}

// isGoModel applies the Go plan's membership rule: every open model, plus the
// three premium exceptions the plan includes outright.
func isGoModel(id string) bool {
	switch id {
	case "gpt-5.6-luna", "xai/grok-4.5", "meta/muse-spark-1.2-contributor":
		return true
	}
	for _, prefix := range []string{"google/", "sakana/", "anthropic/"} {
		if strings.HasPrefix(id, prefix) {
			return false
		}
	}
	short := id
	if i := strings.Index(id, "/"); i >= 0 {
		short = id[i+1:]
	}
	for _, brand := range []string{"claude-", "gpt-", "gemini-", "grok-", "fugu-", "muse-spark-"} {
		if strings.HasPrefix(short, brand) {
			return false
		}
	}
	return true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
