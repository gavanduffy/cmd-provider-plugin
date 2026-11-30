package main

import (
	_ "embed"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const resourcePrefix = "/v0/resource/plugins/" + pluginID

func resourceAssetURL(name string) string { return resourcePrefix + "/" + name }

//go:embed assets/logo.svg
var logoSVG []byte

//go:embed assets/icon.svg
var iconSVG []byte

func handleManagementResource(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	var body []byte
	switch req.Path {
	case resourcePrefix + "/logo.svg":
		body = logoSVG
	case resourcePrefix + "/icon.svg":
		body = iconSVG
	default:
		return pluginapi.ManagementResponse{StatusCode: http.StatusNotFound, Body: []byte("not found")}, nil
	}
	if req.Method != http.MethodGet {
		return pluginapi.ManagementResponse{StatusCode: http.StatusMethodNotAllowed, Headers: http.Header{"Allow": {http.MethodGet}}, Body: []byte("method not allowed")}, nil
	}
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers: http.Header{
			"Content-Type":            {"image/svg+xml"},
			"Cache-Control":           {"public, max-age=86400"},
			"X-Content-Type-Options":  {"nosniff"},
			"Content-Security-Policy": {"default-src 'none'; style-src 'unsafe-inline'"},
		},
		Body: append([]byte(nil), body...),
	}, nil
}
