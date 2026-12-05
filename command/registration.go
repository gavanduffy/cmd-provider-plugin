package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var pluginVersion = "0.2.3"

type rpcAuthStart struct {
	pluginapi.AuthLoginStartRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcAuthPoll struct {
	pluginapi.AuthLoginPollRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcAuthRefresh struct {
	pluginapi.AuthRefreshRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcModel struct {
	pluginapi.AuthModelRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcQuota struct {
	pluginapi.QuotaFetchRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcManagement struct {
	pluginapi.ManagementRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcExecution struct {
	pluginapi.ExecutorRequest
	CallbackID string `json:"host_callback_id"`
	StreamID   string `json:"stream_id"`
}

func unmarshal(raw []byte, out any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if json.Unmarshal(raw, out) != nil {
		return pluginabi.NewError("invalid_request", "invalid plugin request", 400)
	}
	return nil
}

func registration() any {
	return map[string]any{
		"schema_version": pluginabi.SchemaVersion,
		"metadata": pluginapi.Metadata{
			Name:             pluginName,
			Version:          pluginVersion,
			Author:           "EGD-corp",
			GitHubRepository: "https://github.com/gavanduffy/cmd-provider-plugin",
			Logo:             "https://commandcode.ai/apple-touch-icon.png",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "api_base", Type: pluginapi.ConfigFieldTypeString, Default: "https://api.commandcode.ai", Description: "Command Code gateway origin; /alpha/generate is appended."},
				{Name: "studio_base", Type: pluginapi.ConfigFieldTypeString, Default: "https://commandcode.ai", Description: "Studio origin that renders the CLI authorization page."},
				{Name: "client_version", Type: pluginapi.ConfigFieldTypeString, Default: "1.31.0", Description: "Command Code CLI release claimed by User-Agent and x-command-code-version."},
				{Name: "max_tokens", Type: pluginapi.ConfigFieldTypeInteger, Default: 64000, Description: "Output token budget used when the client names none."},
				{Name: "max_concurrency", Type: pluginapi.ConfigFieldTypeInteger, Default: 3, Description: "Maximum simultaneous requests per credential."},
				{Name: "working_dir", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "Workspace reported in the CLI envelope; empty uses the host process directory."},
				{Name: "project_slug", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "x-project-slug header value; empty derives it from working_dir."},
				{Name: "permission_mode", Type: pluginapi.ConfigFieldTypeString, Default: "standard", Description: "CLI permission mode carried in the envelope."},
				{Name: "mode", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "Optional CLI run mode; empty omits the field as the CLI does."},
				{Name: "collect_git", Type: pluginapi.ConfigFieldTypeBoolean, Default: true, Description: "Include branch and recent-commit context when the workspace is a repository."},
				{Name: "memory_file", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "Optional file read into the envelope's memory field."},
			},
		},
		"capabilities": map[string]any{
			"auth_provider":           true,
			"model_provider":          true,
			"executor":                true,
			"executor_model_scope":    "oauth",
			"executor_input_formats":  []string{"openai"},
			"executor_output_formats": []string{"openai"},
			"quota_provider":           true,
			"management_api":          true,
		},
	}
}

func handleMethod(method string, raw []byte) (any, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var r struct {
			ConfigYAML []byte `json:"config_yaml"`
		}
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if err := configure(r.ConfigYAML); err != nil {
			return nil, pluginabi.NewError("invalid_config", err.Error(), 400)
		}
		return registration(), nil
	case "plugin.quiesce", "plugin.shutdown":
		stopLoginListener()
		return map[string]any{}, nil
	case "auth.identifier":
		return map[string]any{
			"identifier":           providerID,
			"credential_providers": []string{providerID},
		}, nil
	case "executor.identifier":
		return map[string]string{"identifier": providerID}, nil
	case "quota.identifier":
		return map[string]string{"identifier": providerID}, nil
	case "quota.describe":
		return quotaDescription(), nil
	case "quota.fetch":
		var r rpcQuota
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		v, err := quotaFetch(r.QuotaFetchRequest, cpaSender{callbackID: r.CallbackID})
		if err != nil {
			return nil, pluginabi.NewError("quota_error", err.Error(), 502)
		}
		return v, nil
	case "quota.reset":
		return quotaReset()
	case "auth.parse":
		var r pluginapi.AuthParseRequest
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return parseAuth(r)
	case "auth.login.start":
		var r rpcAuthStart
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if r.CallbackID != "" {
			if r.Metadata == nil {
				r.Metadata = map[string]any{}
			}
			r.Metadata["host_callback_id"] = r.CallbackID
		}
		v, err := startLogin(r.AuthLoginStartRequest)
		if err != nil {
			return nil, pluginabi.NewError("auth_error", err.Error(), 502)
		}
		return v, nil
	case "auth.login.poll":
		var r rpcAuthPoll
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if r.CallbackID != "" {
			if r.Metadata == nil {
				r.Metadata = map[string]any{}
			}
			r.Metadata["host_callback_id"] = r.CallbackID
		}
		return pollLogin(r.AuthLoginPollRequest), nil
	case "auth.refresh":
		var r rpcAuthRefresh
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return refreshAuth(r.AuthRefreshRequest)
	case "management.register":
		return map[string]any{
			"routes": []map[string]string{
				{"method": "GET", "path": accountsPath},
				{"method": "POST", "path": accountsPath},
			},
			"resources": []map[string]any{
				{"path": "/logo.svg", "menu": "", "description": "Command Code plugin mark."},
				{"path": "/icon.svg", "menu": "", "description": "Compact Command Code plugin mark."},
			},
		}, nil
	case "management.handle":
		var r rpcManagement
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if r.Path == accountsPath {
			return handleAccounts(r.ManagementRequest)
		}
		return handleManagementResource(r.ManagementRequest)
	case "model.static":
		return staticModels(), nil
	case "model.for_auth":
		var r rpcModel
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		v, err := modelsForAuth(r.AuthModelRequest, cpaSender{callbackID: r.CallbackID})
		if err != nil {
			return nil, pluginabi.NewError("model_error", err.Error(), 502)
		}
		return v, nil
	case "executor.execute":
		var r rpcExecution
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return execute(r.ExecutorRequest, cpaSender{callbackID: r.CallbackID})
	case "executor.execute_stream":
		var r rpcExecution
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return executeStream(r.ExecutorRequest, r.CallbackID, r.StreamID, cpaSender{callbackID: r.CallbackID})
	case "executor.count_tokens":
		return nil, pluginabi.NewError("not_supported", "Command Code does not provide a verified token-count endpoint", http.StatusNotImplemented)
	case "executor.http_request":
		return nil, pluginabi.NewError("not_supported", "unsupported executor HTTP request", http.StatusNotImplemented)
	default:
		return nil, pluginabi.NewError("unknown_method", "unknown plugin method", http.StatusNotImplemented)
	}
}

type httpSender interface {
	Do(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
}

type cpaSender struct{ callbackID string }

func (s cpaSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	var out pluginapi.HTTPResponse
	if err := hostRPC("host.http.do", map[string]any{"host_callback_id": s.callbackID, "request": req}, &out); err != nil {
		return out, errors.New("upstream transport failed")
	}
	return out, nil
}
