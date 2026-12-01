package main

import (
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type modelListSender struct {
	request  pluginapi.HTTPRequest
	response pluginapi.HTTPResponse
}

func (s *modelListSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	s.request = req
	return s.response, nil
}

func TestGoPlanAllowlistContainsPublishedModels(t *testing.T) {
	if len(goPlanModelIDs) != 61 {
		t.Fatalf("Go model allowlist has %d models, want 61", len(goPlanModelIDs))
	}
	if !isGoModel("xiaomi/mimo-v2.6-pro") {
		t.Fatal("Xiaomi MiMo V2.6 Pro is missing from the Go plan allowlist")
	}
	for _, model := range fallbackModels {
		if !isGoModel(model.ID) {
			t.Errorf("fallback model %q is outside the Go plan allowlist", model.ID)
		}
	}
}

func TestModelsForAuthFiltersProviderCatalogToGoPlan(t *testing.T) {
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	sender := &modelListSender{response: pluginapi.HTTPResponse{
		StatusCode: http.StatusOK,
		Body: []byte(`{"data":[
			{"id":"tencent/hy4-flash","name":"Tencent Hy4 Flash","context_length":262144},
			{"id":"claude-sonnet-5-5","name":"Claude Sonnet 5.5","context_length":1000000},
			{"id":"deepseek/deepseek-v4.1-flash-ultrafast","name":"DeepSeek V4.1 Flash Ultrafast"},
			{"id":"Qwen/Qwen3.8-Max","name":"Qwen 3.8 Max","context_length":1000000},
			{"id":"MiniMaxAI/MiniMax-M3","name":"MiniMax M3","context_length":200000},
			{"id":"xiaomi/mimo-v2.6-pro","name":"Xiaomi MiMo V2.6 Pro","context_length":1000000}
		]}`),
	}}
	response, err := modelsForAuth(pluginapi.AuthModelRequest{
		StorageJSON: []byte(`{"type":"commandcode-go","api_key":"user_test"}`),
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if sender.request.URL != "https://api.commandcode.ai/provider/v1/models" {
		t.Fatalf("unexpected model catalog request URL: %s", sender.request.URL)
	}
	got := map[string]bool{}
	for _, model := range response.Models {
		got[model.ID] = true
	}
	for _, id := range []string{"tencent/hy4-flash", "Qwen/Qwen3.8-Max", "MiniMaxAI/MiniMax-M3", "xiaomi/mimo-v2.6-pro"} {
		if !got[id] {
			t.Errorf("Go model %q was not returned", id)
		}
	}
	if len(got) != 4 {
		t.Fatalf("higher-plan models leaked into Go results: %v", got)
	}
}
