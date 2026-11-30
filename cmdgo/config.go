package main

import (
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	providerID = "commandcode-go"
	pluginID   = "cmdgo-provider-plugin"
	pluginName = "Command Code Go"
)

type config struct {
	// APIBase is the Command Code gateway origin.
	APIBase string `yaml:"api_base"`
	// StudioBase renders the CLI authorization page.
	StudioBase string `yaml:"studio_base"`
	// ClientVersion is the CLI release the request fingerprint claims.
	ClientVersion string `yaml:"client_version"`
	// MaxTokens is used when the client names no output budget.
	MaxTokens int `yaml:"max_tokens"`
	// MaxConcurrency bounds simultaneous requests per credential.
	MaxConcurrency int `yaml:"max_concurrency"`
	// WorkingDir is the workspace the envelope reports; empty means the plugin's cwd.
	WorkingDir string `yaml:"working_dir"`
	// ProjectSlug is the x-project-slug header value; empty is derived from working_dir.
	ProjectSlug string `yaml:"project_slug"`
	// PermissionMode is the CLI permission mode in the envelope.
	PermissionMode string `yaml:"permission_mode"`
	// Mode is the optional run mode the CLI envelope carries; empty omits it.
	Mode string `yaml:"mode"`
	// CollectGit includes repository context in the envelope when available.
	CollectGit bool `yaml:"collect_git"`
	// MemoryFile is read into the envelope's memory field when present.
	MemoryFile string `yaml:"memory_file"`
}

var configMu sync.RWMutex
var currentConfig = defaults()

func defaults() config {
	return config{
		APIBase:        "https://api.commandcode.ai",
		StudioBase:     "https://commandcode.ai",
		ClientVersion:  "1.31.0",
		MaxTokens:      64000,
		MaxConcurrency: 3,
		PermissionMode: "standard",
		CollectGit:     true,
	}
}

func getConfig() config { configMu.RLock(); defer configMu.RUnlock(); return currentConfig }

func configure(raw []byte) error {
	c := defaults()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &c); err != nil {
			return fmt.Errorf("invalid plugin configuration")
		}
	}
	c.APIBase = strings.TrimRight(strings.TrimSpace(c.APIBase), "/")
	if !strings.HasPrefix(c.APIBase, "https://") && !strings.HasPrefix(c.APIBase, "http://") {
		return fmt.Errorf("invalid Command Code plugin configuration: api_base must be an http(s) URL")
	}
	c.StudioBase = strings.TrimRight(strings.TrimSpace(c.StudioBase), "/")
	if !strings.HasPrefix(c.StudioBase, "https://") && !strings.HasPrefix(c.StudioBase, "http://") {
		return fmt.Errorf("invalid Command Code plugin configuration: studio_base must be an http(s) URL")
	}
	c.ClientVersion = strings.TrimSpace(c.ClientVersion)
	if c.ClientVersion == "" || len(c.ClientVersion) > 32 || strings.ContainsAny(c.ClientVersion, "\r\n\t ") {
		return fmt.Errorf("invalid Command Code plugin configuration: client_version must be a short version string")
	}
	if c.MaxTokens < 1 || c.MaxTokens > 1_000_000 {
		return fmt.Errorf("invalid Command Code plugin configuration: max_tokens must be 1-1000000")
	}
	if c.MaxConcurrency < 1 || c.MaxConcurrency > 100 {
		return fmt.Errorf("invalid Command Code plugin configuration: max_concurrency must be 1-100")
	}
	c.PermissionMode = strings.TrimSpace(c.PermissionMode)
	if c.PermissionMode == "" {
		c.PermissionMode = "standard"
	}
	switch c.PermissionMode {
	case "standard", "auto-accept", "plan":
	case "bypass":
		c.PermissionMode = "auto-accept"
	case "accept-edits", "default":
		c.PermissionMode = "standard"
	default:
		return fmt.Errorf("invalid Command Code plugin configuration: permission_mode must be standard, auto-accept, plan or bypass")
	}
	c.Mode = strings.TrimSpace(c.Mode)
	if strings.ContainsAny(c.Mode, "\r\n\t ") {
		return fmt.Errorf("invalid Command Code plugin configuration: mode must not contain whitespace")
	}
	configMu.Lock()
	currentConfig = c
	configMu.Unlock()
	return nil
}
