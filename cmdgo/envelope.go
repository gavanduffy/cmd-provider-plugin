package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

type envelopeConfig struct {
	WorkingDir    string   `json:"workingDir"`
	Date          string   `json:"date"`
	Environment   string   `json:"environment"`
	Structure     []any    `json:"structure"`
	IsGitRepo     bool     `json:"isGitRepo"`
	CurrentBranch string   `json:"currentBranch"`
	MainBranch    string   `json:"mainBranch"`
	GitStatus     string   `json:"gitStatus"`
	RecentCommits []string `json:"recentCommits"`
}

type envelopeParams struct {
	Model           string      `json:"model"`
	Messages        []ccMessage `json:"messages"`
	Tools           []ccTool    `json:"tools"`
	System          string      `json:"system,omitempty"`
	MaxTokens       int         `json:"max_tokens"`
	Stream          bool        `json:"stream"`
	Temperature     *float64    `json:"temperature,omitempty"`
	TopP            *float64    `json:"top_p,omitempty"`
	ReasoningEffort string      `json:"reasoning_effort,omitempty"`
}

type envelope struct {
	Config         envelopeConfig `json:"config"`
	Memory         any            `json:"memory"`
	Taste          any            `json:"taste"`
	Skills         any            `json:"skills"`
	PermissionMode string         `json:"permissionMode"`
	ThreadID       string         `json:"threadId,omitempty"`
	Mode           string         `json:"mode,omitempty"`
	Params         envelopeParams `json:"params"`
}

type ccMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type ccTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// buildEnvelope turns one OpenAI request into the CLI's /alpha/generate body.
func buildEnvelope(req oa.Request, model string) (envelope, error) {
	cfg := getConfig()
	params := envelopeParams{
		Model:           model,
		MaxTokens:       req.MaxOutput(),
		Stream:          true,
		Temperature:     req.Temperature,
		TopP:            req.TopP,
		ReasoningEffort: reasoningEffort(req.ReasoningEffort),
	}
	if params.MaxTokens <= 0 {
		params.MaxTokens = cfg.MaxTokens
	}
	var systemParts []string
	toolNames := map[string]string{}
	for _, message := range req.Messages {
		switch message.Role {
		case "system", "developer":
			if text := oa.Text(message.Content, "\n\n"); text != "" {
				systemParts = append(systemParts, text)
			}
		case "user":
			params.Messages = append(params.Messages, ccMessage{Role: "user", Content: userEnvelopeContent(message.Content)})
		case "assistant":
			params.Messages = append(params.Messages, ccMessage{Role: "assistant", Content: assistantEnvelopeContent(message)})
			for _, call := range message.ToolCalls {
				if call.ID != "" && call.Function.Name != "" {
					toolNames[call.ID] = call.Function.Name
				}
			}
		case "tool":
			params.Messages = append(params.Messages, ccMessage{Role: "tool", Content: []map[string]any{{
				"type": "tool-result", "toolCallId": message.ToolCallID,
				"toolName": firstNonEmpty(message.Name, toolNames[message.ToolCallID], "unknown"),
				"output":   map[string]any{"type": "text", "value": oa.Text(message.Content, "\n")},
			}}})
		}
	}
	params.System = strings.Join(systemParts, "\n\n")
	for _, tool := range req.Tools {
		if strings.TrimSpace(tool.Function.Name) == "" {
			continue
		}
		params.Tools = append(params.Tools, ccTool{
			Name: tool.Function.Name, Description: tool.Function.Description, InputSchema: tool.Function.Parameters,
		})
	}
	if params.Tools == nil {
		params.Tools = []ccTool{}
	}
	if params.Messages == nil {
		params.Messages = []ccMessage{}
	}
	workingDir := strings.TrimSpace(cfg.WorkingDir)
	if workingDir == "" {
		if wd, err := os.Getwd(); err == nil {
			workingDir = wd
		}
	}
	envCfg := envelopeConfig{
		WorkingDir:    workingDir,
		Date:          time.Now().UTC().Format("2006-01-02"),
		Environment:   nodeEnvironment(),
		Structure:     readStructure(workingDir),
		RecentCommits: []string{},
	}
	if cfg.CollectGit {
		collectGitContext(workingDir, &envCfg)
	}
	memory := any(nil)
	if strings.TrimSpace(cfg.MemoryFile) != "" {
		if text := readMemoryFile(cfg.MemoryFile); text != "" {
			memory = text
		}
	}
	return envelope{
		Config:         envCfg,
		Memory:         memory,
		Taste:          nil,
		Skills:         nil,
		PermissionMode: cfg.PermissionMode,
		Mode:           cfg.Mode,
		Params:         params,
	}, nil
}

func userEnvelopeContent(raw json.RawMessage) any {
	blocks := oa.Blocks(raw)
	parts := make([]map[string]any, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, map[string]any{"type": "text", "text": block.Text})
			}
		case "image_url":
			image, mime := imagePayload(block.ImageURL)
			item := map[string]any{"type": "image", "image": image}
			if mime != "" {
				item["mimeType"] = mime
			}
			parts = append(parts, item)
		}
	}
	return parts
}

// imagePayload is the CLI's image block: the full data URL plus its media type.
func imagePayload(url string) (string, string) {
	if strings.HasPrefix(url, "data:") {
		rest := strings.TrimPrefix(url, "data:")
		if i := strings.Index(rest, ";base64,"); i >= 0 {
			return url, rest[:i]
		}
	}
	return url, ""
}

func assistantEnvelopeContent(message oa.Message) []map[string]any {
	var parts []map[string]any
	if reasoning := firstNonEmpty(message.ReasoningContent, message.Reasoning); reasoning != "" {
		parts = append(parts, map[string]any{"type": "reasoning", "text": reasoning})
	}
	if text := oa.Text(message.Content, "\n\n"); text != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	for _, call := range message.ToolCalls {
		parts = append(parts, map[string]any{
			"type": "tool-call", "toolCallId": call.ID, "toolName": call.Function.Name,
			"input": parseToolInput(call.Function.Arguments),
		})
	}
	if parts == nil {
		parts = []map[string]any{}
	}
	return parts
}

func parseToolInput(raw json.RawMessage) any {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return map[string]any{}
	}
	var value any
	if json.Unmarshal(raw, &value) == nil {
		return value
	}
	return text
}

func reasoningEffort(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func nodeEnvironment() string {
	platform := runtime.GOOS
	switch platform {
	case "windows":
		platform = "win32"
	}
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x64"
	case "386":
		arch = "ia32"
	}
	return platform + "-" + arch
}

func readMemoryFile(path string) string {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil || len(raw) > 64<<10 {
		return ""
	}
	return string(raw)
}

// readStructure lists the workspace the way the CLI's buildServerConfig does:
// visible entries, sorted, plus scope labels for extra roots (none here).
func readStructure(dir string) []any {
	out := []any{}
	if dir == "" {
		return out
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || structureSkip[name] {
			continue
		}
		names = append(names, name)
		if len(names) >= 200 {
			break
		}
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, name)
	}
	return out
}

var structureSkip = map[string]bool{
	"node_modules": true, "dist": true, "build": true, "target": true,
	"vendor": true, "__pycache__": true, "coverage": true, "out": true,
}

func collectGitContext(dir string, out *envelopeConfig) {
	if dir == "" {
		return
	}
	if value, ok := gitOutput(dir, "rev-parse", "--is-inside-work-tree"); ok && value == "true" {
		out.IsGitRepo = true
	}
	if !out.IsGitRepo {
		return
	}
	if value, ok := gitOutput(dir, "rev-parse", "--abbrev-ref", "HEAD"); ok {
		out.CurrentBranch = value
	}
	if value, ok := gitOutput(dir, "symbolic-ref", "refs/remotes/origin/HEAD"); ok {
		out.MainBranch = strings.TrimPrefix(value, "refs/remotes/origin/")
	} else {
		out.MainBranch = firstNonEmpty(out.CurrentBranch, "main")
	}
	if value, ok := gitOutput(dir, "status", "--porcelain"); ok {
		if len(value) > 2048 {
			value = value[:2048]
		}
		out.GitStatus = value
	}
	if out.GitStatus == "" {
		out.GitStatus = "Working tree clean"
	}
	if value, ok := gitOutput(dir, "log", "--oneline", "-3"); ok && value != "" {
		out.RecentCommits = strings.Split(value, "\n")
	}
}

func gitOutput(dir string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	raw, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(raw)), true
}

// sessionID is the CLI's sess_<16 hex> session id, stable per conversation so
// retries and follow-up turns look like one `cmd` session to the gateway.
func sessionID(seed string) string {
	if strings.TrimSpace(seed) == "" {
		seed = "anonymous"
	}
	sum := sha256.Sum256([]byte(seed))
	return "sess_" + hex.EncodeToString(sum[:8])
}
