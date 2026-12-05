package main

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestCommandCodeRegistration(t *testing.T) {
	out, err := handleMethod("plugin.register", nil)
	if err != nil {
		t.Fatal(err)
	}
	reg, ok := out.(map[string]any)
	if !ok || reg["schema_version"] != uint32(pluginabi.SchemaVersion) {
		t.Fatalf("unexpected registration: %#v", out)
	}
	caps, ok := reg["capabilities"].(map[string]any)
	if !ok || caps["executor"] != true || caps["management_api"] != true {
		t.Fatalf("unexpected capabilities: %#v", reg["capabilities"])
	}
	ident, err := handleMethod("auth.identifier", []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if ident.(map[string]any)["identifier"] != providerID {
		t.Fatalf("unexpected identifier: %#v", ident)
	}
	if _, err := handleMethod("not.a.method", nil); err == nil {
		t.Fatal("unknown method should fail")
	}
}

func TestCommandCodeParseAuth(t *testing.T) {
	resp, err := parseAuth(pluginapi.AuthParseRequest{RawJSON: []byte(`{"type":"commandcode-go","api_key":"user_key","user_name":"Euan"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Handled || resp.Auth.Attributes["api_key"] != "user_key" || resp.Auth.Provider != providerID {
		t.Fatalf("unexpected parse: %+v", resp)
	}
	resp, err = parseAuth(pluginapi.AuthParseRequest{RawJSON: []byte(`{"type":"commandcode","api_key":"k"}`)})
	if err != nil || resp.Handled {
		t.Fatalf("foreign auth should be ignored: %+v %v", resp, err)
	}
}
