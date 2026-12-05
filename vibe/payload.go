package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

type vibeFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type vibeTool struct {
	Type     string       `json:"type"`
	Function vibeFunction `json:"function"`
}

type vibeToolCall struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// vibeMessage carries Mistral's content arm: a string, or an array of text,
// image and thinking chunks.
type vibeMessage struct {
	Role       string         `json:"role"`
	Content    any            `json:"content"`
	Name       string         `json:"name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []vibeToolCall `json:"tool_calls,omitempty"`
}

type vibeRequest struct {
	Model             string            `json:"model"`
	Messages          []vibeMessage     `json:"messages"`
	Temperature       float64           `json:"temperature"`
	TopP              *float64          `json:"top_p,omitempty"`
	MaxTokens         int               `json:"max_tokens,omitempty"`
	Stream            bool              `json:"stream"`
	Tools             []vibeTool        `json:"tools,omitempty"`
	ParallelToolCalls bool              `json:"parallel_tool_calls,omitempty"`
	ReasoningEffort   string            `json:"reasoning_effort,omitempty"`
	Metadata          map[string]string `json:"metadata,omitempty"`
}

func buildVibeRequest(req oa.Request, model string, stream bool) (vibeRequest, error) {
	cfg := getConfig()
	out := vibeRequest{
		Model:       model,
		Temperature: cfg.Temperature,
		MaxTokens:   req.MaxOutput(),
		Stream:      stream,
		Metadata:    req.Metadata,
	}
	if cfg.VibeBilling {
		if out.Metadata == nil {
			out.Metadata = map[string]string{}
		}
		if strings.TrimSpace(out.Metadata["call_type"]) == "" {
			out.Metadata["call_type"] = "main_call"
		}
	}
	if out.MaxTokens <= 0 {
		out.MaxTokens = cfg.MaxTokens
	}
	if req.Temperature != nil {
		out.Temperature = *req.Temperature
	}
	out.TopP = req.TopP
	if effort := mistralEffort(req.ReasoningEffort); effort != "" {
		out.ReasoningEffort = effort
	}
	for _, message := range req.Messages {
		switch message.Role {
		case "system", "developer":
			out.Messages = append(out.Messages, vibeMessage{Role: "system", Content: oa.Text(message.Content, "\n\n")})
		case "user":
			out.Messages = append(out.Messages, vibeMessage{Role: "user", Content: userContent(message.Content)})
		case "assistant":
			out.Messages = append(out.Messages, assistantMessage(message))
		case "tool":
			out.Messages = append(out.Messages, vibeMessage{
				Role:       "tool",
				Name:       firstNonEmpty(message.Name, "tool"),
				ToolCallID: message.ToolCallID,
				Content:    oa.Text(message.Content, "\n\n"),
			})
		}
	}
	if len(out.Messages) == 0 {
		return out, errors.New("request has no usable messages")
	}
	for _, tool := range req.Tools {
		if strings.TrimSpace(tool.Function.Name) == "" {
			continue
		}
		out.Tools = append(out.Tools, vibeTool{Type: "function", Function: vibeFunction{
			Name: tool.Function.Name, Description: tool.Function.Description, Parameters: tool.Function.Parameters,
		}})
	}
	if len(out.Tools) > 0 {
		out.ParallelToolCalls = true
	}
	return out, nil
}

// userContent keeps Mistral's mixed text/image content arm when the client
// sent images, and its plain-string arm otherwise.
func userContent(raw json.RawMessage) any {
	blocks := oa.Blocks(raw)
	if !oa.HasImages(raw) {
		return oa.Text(raw, "\n\n")
	}
	parts := make([]map[string]any, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, map[string]any{"type": "text", "text": block.Text})
			}
		case "image_url":
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": block.ImageURL}})
		}
	}
	return parts
}

func assistantMessage(message oa.Message) vibeMessage {
	reasoning := firstNonEmpty(message.ReasoningContent, message.Reasoning)
	text := oa.Text(message.Content, "\n\n")
	out := vibeMessage{Role: "assistant"}
	if reasoning != "" {
		chunks := []map[string]any{{
			"type":     "thinking",
			"thinking": []map[string]any{{"type": "text", "text": reasoning}},
		}}
		if text != "" {
			chunks = append(chunks, map[string]any{"type": "text", "text": text})
		}
		out.Content = chunks
	} else if text != "" {
		out.Content = text
	} else {
		out.Content = nil
	}
	for _, call := range message.ToolCalls {
		arguments := strings.TrimSpace(string(call.Function.Arguments))
		if arguments == "" || arguments == "null" {
			arguments = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, vibeToolCall{ID: call.ID, Type: "function", Function: struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}{Name: call.Function.Name, Arguments: arguments}})
	}
	return out
}

// mistralEffort maps OpenAI's vocabulary onto the levels Vibe sends.
func mistralEffort(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "low", "minimal":
		return "low"
	case "medium":
		return "medium"
	case "high", "xhigh", "max":
		return "high"
	default:
		return ""
	}
}

func vibeHeaders(apiKey string, stream bool) http.Header {
	h := http.Header{
		"Authorization": {"Bearer " + apiKey},
		"Content-Type":  {"application/json"},
		"User-Agent":    {vibeUserAgent()},
	}
	if stream {
		h.Set("Accept", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
	} else {
		h.Set("Accept", "application/json")
	}
	return h
}

// vibeFunction.Function is kept separate so the tool payload matches Mistral's
// nested function shape exactly.
var _ = errors.New
