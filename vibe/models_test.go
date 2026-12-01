package main

import (
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type vibeModelListSender struct {
	request  pluginapi.HTTPRequest
	response pluginapi.HTTPResponse
}

func (s *vibeModelListSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	s.request = req
	return s.response, nil
}

func TestStaticModelsContainsRequestedVibeModels(t *testing.T) {
	response := staticModels()
	want := map[string]string{
		"zai-glm-5-3":              "GLM 5.3",
		"zai-glm-5-3-flash":        "GLM 5.3 Flash",
		"deepseek-v4-1-flash-1017": "DeepSeek V4.1 Flash 1017",
		"mistral-large-4-0":        "Mistral Large 4",
		"mistral-medium-3.5":       "Mistral Medium 3.5",
	}
	if len(response.Models) != len(want) {
		t.Fatalf("static catalogue has %d models, want %d", len(response.Models), len(want))
	}
	for _, model := range response.Models {
		if display, ok := want[model.ID]; !ok || model.DisplayName != display {
			t.Errorf("unexpected static model %q with display name %q", model.ID, model.DisplayName)
		}
	}
}

func TestModelsForAuthReadsVibeCatalogAndFiltersUnavailableEntries(t *testing.T) {
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	sender := &vibeModelListSender{response: pluginapi.HTTPResponse{
		StatusCode: http.StatusOK,
		Body: []byte(`{"models":[
			{"id":"zai-glm-5-3","label":"GLM 5.3","provider":"mistral","max_context_length":1048576,"capabilities":{"function_calling":true}},
			{"id":"zai-glm-5-3-flash","label":"GLM 5.3 Flash","provider":"mistral","max_context_length":1048576,"capabilities":{"function_calling":true,"vision":true}},
			{"id":"deepseek-v4-1-flash-1017","label":"DeepSeek V4.1 Flash 1017","provider":"mistral","max_context_length":1048576,"capabilities":{"function_calling":true}},
			{"id":"mistral-large-4-0","label":"Mistral Large 4","provider":"mistral","max_context_length":1048576,"parameters":{"reasoning":["low","medium","high"]},"capabilities":{"function_calling":true,"vision":true}},
			{"id":"mistral-medium-3.5","label":"Mistral Medium 3.5","provider":"mistral","max_context_length":262144,"parameters":{"reasoning":["none","high"]},"capabilities":{"function_calling":true,"vision":true}},
			{"id":"locked-model","label":"Locked model","provider":"mistral","requires":{"kind":"higher_plan"},"capabilities":{"function_calling":true}},
			{"id":"other-provider/model","label":"Other provider model","provider":"other","capabilities":{"function_calling":true}},
			{"id":"no-tools-model","label":"No tools model","provider":"mistral","capabilities":{"function_calling":false}}
		]}`),
	}}
	response, err := modelsForAuth(pluginapi.AuthModelRequest{
		StorageJSON: []byte(`{"type":"vibe","api_key":"test-vibe-key"}`),
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if sender.request.Method != http.MethodGet {
		t.Fatalf("model catalog request method = %q, want GET", sender.request.Method)
	}
	if got, want := sender.request.URL, "https://api.mistral.ai/v1/model-catalog?surface=vibe-code"; got != want {
		t.Fatalf("model catalog URL = %q, want %q", got, want)
	}
	if got := sender.request.Headers.Get("Authorization"); got != "Bearer test-vibe-key" {
		t.Fatalf("Authorization header = %q", got)
	}
	if got := sender.request.Headers.Get("User-Agent"); got != "" {
		t.Fatalf("model catalog should not use the inference User-Agent, got %q", got)
	}
	if len(response.Models) != 5 {
		t.Fatalf("filtered catalog has %d models, want 5", len(response.Models))
	}
	models := make(map[string]pluginapi.ModelInfo, len(response.Models))
	for _, model := range response.Models {
		models[model.ID] = model
	}
	for _, id := range []string{
		"zai-glm-5-3",
		"zai-glm-5-3-flash",
		"deepseek-v4-1-flash-1017",
		"mistral-large-4-0",
		"mistral-medium-3.5",
	} {
		if _, ok := models[id]; !ok {
			t.Errorf("requested Vibe model %q is missing", id)
		}
	}
	if got := models["mistral-medium-3.5"].Thinking.Levels; len(got) != 2 || got[0] != "off" || got[1] != "high" {
		t.Errorf("Mistral Medium 3.5 reasoning levels = %v, want [off high]", got)
	}
}

func TestModelsForAuthRejectsMalformedVibeCatalog(t *testing.T) {
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	sender := &vibeModelListSender{response: pluginapi.HTTPResponse{
		StatusCode: http.StatusOK,
		Body:       []byte(`{"data":[]}`),
	}}
	_, err := modelsForAuth(pluginapi.AuthModelRequest{
		StorageJSON: []byte(`{"type":"vibe","api_key":"test-vibe-key"}`),
	}, sender)
	if err == nil {
		t.Fatal("malformed model catalog was accepted")
	}
}
