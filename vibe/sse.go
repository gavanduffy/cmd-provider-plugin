package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

// sseDecoder turns arbitrary chunks into complete server-sent-event payloads.
type sseDecoder struct{ buf []byte }

func (d *sseDecoder) feed(chunk []byte) []string {
	d.buf = append(d.buf, chunk...)
	d.buf = bytes.ReplaceAll(d.buf, []byte("\r\n"), []byte("\n"))
	var out []string
	for {
		idx := bytes.Index(d.buf, []byte("\n\n"))
		if idx < 0 {
			return out
		}
		frame := strings.TrimRight(string(d.buf[:idx]), "\r")
		d.buf = d.buf[idx+2:]
		if data, ok := sseData(frame); ok {
			out = append(out, data)
		}
	}
}

func (d *sseDecoder) flush() []string {
	if len(bytes.TrimSpace(d.buf)) == 0 {
		d.buf = nil
		return nil
	}
	frame := strings.TrimRight(string(d.buf), "\r\n")
	d.buf = nil
	if data, ok := sseData(frame); ok {
		return []string{data}
	}
	return nil
}

func sseData(frame string) (string, bool) {
	var parts []string
	for _, line := range strings.Split(frame, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "data:") {
			parts = append(parts, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "\n"), true
}

type mistralChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *mistralUsage `json:"usage"`
}

type mistralUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	NumCachedTokens int `json:"num_cached_tokens"`
}

func (u *mistralUsage) usage() *oa.Usage {
	if u == nil {
		return nil
	}
	cached := u.PromptTokensDetails.CachedTokens
	if cached == 0 {
		cached = u.NumCachedTokens
	}
	return &oa.Usage{
		PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens,
		CachedTokens: cached, ReasoningTokens: u.CompletionTokensDetails.ReasoningTokens,
	}
}

// streamAccumulator folds Mistral deltas into OpenAI events.
type streamAccumulator struct {
	tools map[int]*openTool
}

type openTool struct {
	id, name, args string
	started        bool
}

func newAccumulator() *streamAccumulator {
	return &streamAccumulator{tools: map[int]*openTool{}}
}

func (a *streamAccumulator) events(data []byte, model string) ([]oa.Event, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, nil
	}
	if string(data) == "[DONE]" {
		return []oa.Event{{Stop: "stop"}}, nil
	}
	var chunk mistralChunk
	if err := json.Unmarshal(data, &chunk); err != nil {
		return nil, errors.New("invalid Mistral stream frame")
	}
	var out []oa.Event
	for _, choice := range chunk.Choices {
		text, reasoning := contentParts(choice.Delta.Content)
		if text != "" {
			out = append(out, oa.Event{Text: text})
		}
		if reasoning != "" {
			out = append(out, oa.Event{Reasoning: reasoning})
		}
		for _, call := range choice.Delta.ToolCalls {
			index := call.Index
			current := a.tools[index]
			if current == nil {
				current = &openTool{}
				a.tools[index] = current
			}
			starting := call.ID != "" || call.Function.Name != ""
			if call.ID != "" {
				current.id = call.ID
			}
			if call.Function.Name != "" {
				current.name = call.Function.Name
			}
			arguments := call.Function.Arguments
			switch {
			case starting && !current.started:
				current.started = true
				current.args = arguments
				out = append(out, oa.Event{Tool: &oa.ToolDelta{Index: index, ID: current.id, Name: current.name, Args: arguments}})
			case arguments != "" && current.started:
				current.args += arguments
				out = append(out, oa.Event{Args: &oa.ArgsDelta{Index: index, Text: arguments}})
			case arguments != "":
				current.args += arguments
			}
		}
		if choice.FinishReason != nil {
			reason := strings.TrimSpace(*choice.FinishReason)
			if reason == "error" {
				return out, errors.New("Mistral aborted the stream")
			}
			out = append(out, oa.Event{Stop: mapFinish(reason), Usage: chunk.Usage.usage()})
		}
	}
	return out, nil
}

func mapFinish(reason string) string {
	switch strings.ToLower(reason) {
	case "length", "model_length", "max_tokens":
		return "length"
	case "tool_calls", "tool-calls":
		return "tool_calls"
	case "content_filter":
		return "content_filter"
	default:
		return "stop"
	}
}

// contentParts reads Mistral's string arm or its chunked content arm.
func contentParts(raw json.RawMessage) (text, reasoning string) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain, ""
	}
	var chunks []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking []struct {
			Text string `json:"text"`
		} `json:"thinking"`
	}
	if json.Unmarshal(raw, &chunks) != nil {
		return "", ""
	}
	var visible, hidden strings.Builder
	for _, chunk := range chunks {
		switch chunk.Type {
		case "text":
			visible.WriteString(chunk.Text)
		case "thinking":
			for _, item := range chunk.Thinking {
				hidden.WriteString(item.Text)
			}
		}
	}
	return visible.String(), hidden.String()
}

// normalizeCompletion rewrites a non-streaming Mistral response into the
// OpenAI shape CPA expects.
func normalizeCompletion(body []byte, model string) ([]byte, error) {
	var doc struct {
		ID      string `json:"id"`
		Created int64  `json:"created"`
		Model   string `json:"model"`
		Choices []struct {
			Index   int `json:"index"`
			Message struct {
				Role             string          `json:"role"`
				Content          json.RawMessage `json:"content"`
				ReasoningContent string          `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string          `json:"name"`
						Arguments json.RawMessage `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *mistralUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, errors.New("invalid Mistral completion response")
	}
	if len(doc.Choices) == 0 {
		return nil, errors.New("Mistral returned no choices")
	}
	choice := doc.Choices[0]
	text, reasoning := contentParts(choice.Message.Content)
	if reasoning == "" {
		reasoning = choice.Message.ReasoningContent
	}
	msg := oa.CompletionMessage{Role: "assistant", Content: text, ReasoningContent: reasoning}
	for _, call := range choice.Message.ToolCalls {
		arguments := strings.TrimSpace(string(call.Function.Arguments))
		if arguments == "" || arguments == "null" {
			arguments = "{}"
		}
		var unquoted string
		if json.Unmarshal(call.Function.Arguments, &unquoted) == nil {
			arguments = unquoted
		}
		item := oa.CompletionCall{ID: call.ID, Type: "function"}
		item.Function.Name = call.Function.Name
		item.Function.Arguments = arguments
		msg.ToolCalls = append(msg.ToolCalls, item)
	}
	if text == "" && reasoning == "" && len(msg.ToolCalls) == 0 {
		return nil, errors.New("Mistral returned no content")
	}
	resp := oa.Completion{ID: firstNonEmpty(doc.ID, oa.ChatID()), Object: "chat.completion", Created: doc.Created, Model: firstNonEmpty(model, doc.Model)}
	if resp.Created == 0 {
		resp.Created = time.Now().Unix()
	}
	resp.Choices = []struct {
		Index   int                  `json:"index"`
		Message oa.CompletionMessage `json:"message"`
		Finish  string               `json:"finish_reason"`
	}{{Index: 0, Message: msg, Finish: mapFinish(choice.FinishReason)}}
	resp.Usage = doc.Usage.usage().JSON()
	return json.Marshal(resp)
}
