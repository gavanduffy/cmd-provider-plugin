package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

type ccUsage struct {
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	InputTokenDetails struct {
		NoCacheTokens   int `json:"noCacheTokens"`
		CacheReadTokens int `json:"cacheReadTokens"`
	} `json:"inputTokenDetails"`
	OutputTokenDetails struct {
		TextTokens      int `json:"textTokens"`
		ReasoningTokens int `json:"reasoningTokens"`
	} `json:"outputTokenDetails"`
}

func (u *ccUsage) usage() *oa.Usage {
	if u == nil {
		return nil
	}
	prompt := u.InputTokens
	if u.InputTokenDetails.NoCacheTokens > 0 {
		prompt = u.InputTokenDetails.NoCacheTokens
	} else if u.InputTokenDetails.CacheReadTokens > 0 && prompt >= u.InputTokenDetails.CacheReadTokens {
		prompt -= u.InputTokenDetails.CacheReadTokens
	}
	completion := u.OutputTokens
	if completion == 0 {
		completion = u.OutputTokenDetails.TextTokens
	}
	return &oa.Usage{
		PromptTokens: prompt, CompletionTokens: completion,
		CachedTokens:    u.InputTokenDetails.CacheReadTokens,
		ReasoningTokens: u.OutputTokenDetails.ReasoningTokens,
	}
}

type ccEvent struct {
	Type            string          `json:"type"`
	Text            string          `json:"text"`
	Delta           string          `json:"delta"`
	ToolCallID      string          `json:"toolCallId"`
	ID              string          `json:"id"`
	ToolName        string          `json:"toolName"`
	Input           json.RawMessage `json:"input"`
	FinishReason    string          `json:"finishReason"`
	RawFinishReason string          `json:"rawFinishReason"`
	Usage           *ccUsage        `json:"usage"`
	ErrorText       string          `json:"errorText"`
	Error           json.RawMessage `json:"error"`
	Message         string          `json:"message"`
}

// ndjsonDecoder splits the gateway's one-object-per-line stream.
type ndjsonDecoder struct{ buf []byte }

func (d *ndjsonDecoder) feed(chunk []byte) []string {
	d.buf = append(d.buf, chunk...)
	var out []string
	for {
		idx := bytes.IndexByte(d.buf, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimSpace(string(d.buf[:idx]))
		d.buf = d.buf[idx+1:]
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		out = append(out, strings.TrimPrefix(line, "data: "))
	}
	return out
}

func (d *ndjsonDecoder) flush() []string {
	line := strings.TrimSpace(string(d.buf))
	d.buf = nil
	if line == "" {
		return nil
	}
	return []string{strings.TrimPrefix(line, "data: ")}
}

// ccAccumulator folds gateway events into OpenAI deltas.
type ccAccumulator struct {
	toolIndex map[string]int
	nextTool  int
	argsSent  map[int]bool
}

func newCCAccumulator() *ccAccumulator {
	return &ccAccumulator{toolIndex: map[string]int{}, argsSent: map[int]bool{}}
}

func (a *ccAccumulator) handle(raw []byte) ([]oa.Event, error) {
	var event ccEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		return nil, errors.New("invalid Command Code stream event")
	}
	switch event.Type {
	case "text-delta":
		text := firstRawString(event.Text, event.Delta)
		if text == "" {
			return nil, nil
		}
		return []oa.Event{{Text: text}}, nil
	case "reasoning-delta":
		text := firstRawString(event.Text, event.Delta)
		if text == "" {
			return nil, nil
		}
		return []oa.Event{{Reasoning: text}}, nil
	case "tool-input-start":
		id := firstNonEmpty(event.ToolCallID, event.ID)
		index := a.indexFor(id)
		return []oa.Event{{Tool: &oa.ToolDelta{Index: index, ID: id, Name: event.ToolName, Args: ""}}}, nil
	case "tool-input-delta":
		id := firstNonEmpty(event.ToolCallID, event.ID)
		index := a.indexFor(id)
		a.argsSent[index] = true
		return []oa.Event{{Args: &oa.ArgsDelta{Index: index, Text: firstRawString(event.Delta, event.Text)}}}, nil
	case "tool-call":
		id := firstNonEmpty(event.ToolCallID, event.ID)
		index := a.indexFor(id)
		if a.argsSent[index] {
			return nil, nil
		}
		arguments := "{}"
		if len(event.Input) > 0 && string(event.Input) != "null" {
			if raw, err := json.Marshal(event.Input); err == nil {
				arguments = string(raw)
			}
			var quoted string
			if json.Unmarshal(event.Input, &quoted) == nil {
				arguments = quoted
			}
		}
		return []oa.Event{{Tool: &oa.ToolDelta{Index: index, ID: id, Name: event.ToolName, Args: arguments}}}, nil
	case "finish-step", "finish":
		return []oa.Event{{Stop: mapCCFinish(firstNonEmpty(event.FinishReason, event.RawFinishReason)), Usage: event.Usage.usage()}}, nil
	case "error":
		message := firstNonEmpty(event.ErrorText, event.Message, ccErrorMessage(event.Error))
		return nil, fmt.Errorf("Command Code returned an error: %s", firstNonEmpty(message, "upstream failure"))
	default:
		return nil, nil
	}
}

// firstRawString selects the first provided delta without trimming it.
// Whitespace is meaningful at chunk boundaries and may be the entire delta.
func firstRawString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (a *ccAccumulator) indexFor(id string) int {
	if id == "" {
		index := a.nextTool
		a.nextTool++
		return index
	}
	if index, ok := a.toolIndex[id]; ok {
		return index
	}
	index := a.nextTool
	a.nextTool++
	a.toolIndex[id] = index
	return index
}

func ccErrorMessage(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var payload struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(raw, &payload) == nil {
		return firstNonEmpty(payload.Message, payload.Code)
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return ""
}

func mapCCFinish(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "tool_calls", "tool-calls":
		return "tool_calls"
	case "length", "max_tokens", "max-output-tokens":
		return "length"
	case "content_filter", "content-filter":
		return "content_filter"
	default:
		return "stop"
	}
}
