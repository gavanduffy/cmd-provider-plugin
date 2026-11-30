// Package oa holds the OpenAI chat-completions wire shapes both provider
// plugins accept from CLIProxyAPI and return to their clients.
package oa

import (
	"encoding/json"
	"errors"
	"strings"
)

// Request is one OpenAI chat-completions request as CPA hands it to an executor.
type Request struct {
	Model               string            `json:"model"`
	Stream              bool              `json:"stream,omitempty"`
	Messages            []Message         `json:"messages"`
	Tools               []Tool            `json:"tools,omitempty"`
	ToolChoice          json.RawMessage   `json:"tool_choice,omitempty"`
	MaxTokens           int               `json:"max_tokens,omitempty"`
	MaxCompletionTokens int               `json:"max_completion_tokens,omitempty"`
	Temperature         *float64          `json:"temperature,omitempty"`
	TopP                *float64          `json:"top_p,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	Metadata            map[string]string `json:"metadata,omitempty"`
	PromptCacheKey      string            `json:"prompt_cache_key,omitempty"`
	User                string            `json:"user,omitempty"`
	ResponseFormat      json.RawMessage   `json:"response_format,omitempty"`
}

// Message is one chat message. Content is kept raw because OpenAI accepts both
// a plain string and an array of content parts.
type Message struct {
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content,omitempty"`
	Name             string          `json:"name,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ToolCalls        []ToolCall      `json:"tool_calls,omitempty"`
	ReasoningContent string          `json:"reasoning_content,omitempty"`
	Reasoning        string          `json:"reasoning,omitempty"`
}

// ToolCall is an assistant tool invocation.
type ToolCall struct {
	ID       string   `json:"id,omitempty"`
	Type     string   `json:"type,omitempty"`
	Function Function `json:"function"`
}

// Function is a tool definition or tool invocation body.
type Function struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Arguments   json.RawMessage `json:"arguments,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// Tool is one entry of the request's tools array.
type Tool struct {
	Type     string   `json:"type,omitempty"`
	Function Function `json:"function"`
}

// Block is one normalized content part.
type Block struct {
	Type     string
	Text     string
	ImageURL string
}

// Parse decodes and validates a chat-completions request body.
func Parse(raw []byte) (Request, error) {
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return req, errors.New("invalid chat completion request")
	}
	if len(req.Messages) == 0 {
		return req, errors.New("messages array required")
	}
	return req, nil
}

// MaxOutput is the request's output budget, preferring max_tokens and falling
// back to max_completion_tokens.
func (r Request) MaxOutput() int {
	if r.MaxTokens > 0 {
		return r.MaxTokens
	}
	return r.MaxCompletionTokens
}

// Blocks normalizes one message's content into text and image parts.
func Blocks(raw json.RawMessage) []Block {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if text == "" {
			return nil
		}
		return []Block{{Type: "text", Text: text}}
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	out := make([]Block, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case "text", "input_text":
			out = append(out, Block{Type: "text", Text: part.Text})
		case "image_url", "input_image":
			if part.ImageURL.URL != "" {
				out = append(out, Block{Type: "image_url", ImageURL: part.ImageURL.URL})
			}
		}
	}
	return out
}

// Text flattens one message's text blocks, joining them with sep.
func Text(raw json.RawMessage, sep string) string {
	blocks := Blocks(raw)
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, sep)
}

// HasImages reports whether a message carries image parts.
func HasImages(raw json.RawMessage) bool {
	for _, block := range Blocks(raw) {
		if block.Type == "image_url" {
			return true
		}
	}
	return false
}

// StripModelPrefix removes the provider routing prefix a client may send.
func StripModelPrefix(model string) string {
	model = strings.TrimSpace(model)
	if i := strings.LastIndex(model, "/"); i >= 0 {
		return strings.TrimSpace(model[i+1:])
	}
	return model
}
