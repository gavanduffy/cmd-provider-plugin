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
	{ID: "MiniMaxAI/MiniMax-M3", Name: "MiniMax M3", Context: 200_000},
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

// goPlanModelIDs is the 61-model set published for Command Code Go, verified
// against the plan page on December 1, 2026. The public provider catalog also
// includes higher-plan models, so discovery intersects it with this set.
var goPlanModelIDs = map[string]struct{}{
	"minimaxai/minimax-m2.5":                {},
	"minimaxai/minimax-m2.7":                {},
	"minimaxai/minimax-m3":                  {},
	"qwen/qwen3.6-max-preview":              {},
	"qwen/qwen3.6-plus":                     {},
	"qwen/qwen3.7-flash":                    {},
	"qwen/qwen3.7-max":                      {},
	"qwen/qwen3.7-plus":                     {},
	"qwen/qwen3.8-27b":                      {},
	"qwen/qwen3.8-flash":                    {},
	"qwen/qwen3.8-max":                      {},
	"qwen/qwen3.8-max-0902":                 {},
	"qwen/qwen3.8-omni-flash":               {},
	"qwen/qwen4-max":                        {},
	"deepseek/deepseek-v4-flash":            {},
	"deepseek/deepseek-v4-flash-fast":       {},
	"deepseek/deepseek-v4-flash-vision-exp": {},
	"deepseek/deepseek-v4-pro":              {},
	"deepseek/deepseek-v4.1-flash":          {},
	"deepseek/deepseek-v4.1-flash-fast":     {},
	"gpt-5.6-luna":                          {},
	"gpt-6-luna":                            {},
	"inclusionai/ling-3.1-flash":            {},
	"inclusionai/ling-3.1-flash-1019":       {},
	"meituan/longcat-2.0":                   {},
	"meta/muse-ember":                       {},
	"meta/muse-spark-1.2-contributor":       {},
	"meta/muse-spark-1.3-contributor":       {},
	"meta/muse-spark-open":                  {},
	"minimax/minimax-m3.1-flash":            {},
	"mistral/mistral-large-4":               {},
	"moonshotai/kimi-k2.5":                  {},
	"moonshotai/kimi-k2.6":                  {},
	"moonshotai/kimi-k2.7-code":             {},
	"moonshotai/kimi-k2.7-code-highspeed":   {},
	"moonshotai/kimi-k3":                    {},
	"moonshotai/kimi-k3.1-pro":              {},
	"nvidia/nemotron-3-ultra-550b-a55b":     {},
	"nvidia/nemotron-3.5-super-vl":          {},
	"ornith/ornith-1.5-122b":                {},
	"recursive/flint-v1.0:free":             {},
	"stealth/glyph-cluster:free":            {},
	"stepfun/step-3.5-flash":                {},
	"stepfun/step-3.7-flash":                {},
	"tencent/hy3-paid":                      {},
	"tencent/hy4":                           {},
	"tencent/hy4-flash":                     {},
	"tencent/hy4-preview":                   {},
	"thinkingmachines/inkling":              {},
	"thinkingmachines/inkling-2-mini":       {},
	"thinkingmachines/inkling-small":        {},
	"xai/grok-4.5":                          {},
	"xiaomi/mimo-v2.6-flash":                {},
	"xiaomi/mimo-v2.6-pro":                  {},
	"z-ai/glm-5.3-flash":                    {},
	"z-ai/glm-5.3-flashx":                   {},
	"zai-org/glm-5":                         {},
	"zai-org/glm-5.1":                       {},
	"zai-org/glm-5.2":                       {},
	"zai-org/glm-5.2-fast":                  {},
	"zai-org/glm-5.3":                       {},
}

func isGoModel(id string) bool {
	_, ok := goPlanModelIDs[strings.ToLower(strings.TrimSpace(id))]
	return ok
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
