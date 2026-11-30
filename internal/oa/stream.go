package oa

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Usage is the token accounting of one completion.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
	ReasoningTokens  int
}

// Total is prompt plus completion tokens.
func (u *Usage) Total() int {
	if u == nil {
		return 0
	}
	return u.PromptTokens + u.CompletionTokens
}

// JSON renders usage in the OpenAI response shape.
func (u *Usage) JSON() map[string]any {
	if u == nil {
		return map[string]any{}
	}
	out := map[string]any{
		"prompt_tokens":     u.PromptTokens,
		"completion_tokens": u.CompletionTokens,
		"total_tokens":      u.Total(),
	}
	if u.CachedTokens > 0 {
		out["prompt_tokens_details"] = map[string]any{"cached_tokens": u.CachedTokens}
	}
	if u.ReasoningTokens > 0 {
		out["completion_tokens_details"] = map[string]any{"reasoning_tokens": u.ReasoningTokens}
	}
	return out
}

// Event is one normalized upstream delta.
type Event struct {
	Text      string
	Reasoning string
	Tool      *ToolDelta
	Args      *ArgsDelta
	Stop      string
	Usage     *Usage
	Err       error
}

// ToolDelta starts a tool call.
type ToolDelta struct {
	Index int
	ID    string
	Name  string
	Args  string
}

// ArgsDelta appends to an already started tool call's arguments.
type ArgsDelta struct {
	Index int
	Text  string
}

// Writer turns normalized events into OpenAI chat-completion chunks.
type Writer struct {
	ID       string
	Model    string
	Created  int64
	roleSent bool
	finished bool
	Content  bool
}

// NewWriter starts a stream for model.
func NewWriter(model string) *Writer {
	return &Writer{ID: ChatID(), Model: model, Created: time.Now().Unix()}
}

// ChatID is a random OpenAI completion id.
func ChatID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "chatcmpl-" + hex.EncodeToString(b)
}

func (w *Writer) frame(delta map[string]any, finish any, usage *Usage) []byte {
	chunk := map[string]any{
		"id":      w.ID,
		"object":  "chat.completion.chunk",
		"created": w.Created,
		"model":   w.Model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
	}
	if usage != nil {
		chunk["usage"] = usage.JSON()
	}
	raw, _ := json.Marshal(chunk)
	return append(append([]byte("data: "), raw...), '\n', '\n')
}

func (w *Writer) preamble() [][]byte {
	if w.roleSent {
		return nil
	}
	w.roleSent = true
	return [][]byte{w.frame(map[string]any{"role": "assistant", "content": ""}, nil, nil)}
}

// Frames renders one event, or nothing once the answer is finished.
func (w *Writer) Frames(e Event) [][]byte {
	if e.Err != nil || w.finished {
		return nil
	}
	switch {
	case e.Text != "":
		out := w.preamble()
		w.Content = true
		return append(out, w.frame(map[string]any{"content": e.Text}, nil, nil))
	case e.Reasoning != "":
		out := w.preamble()
		w.Content = true
		return append(out, w.frame(map[string]any{"reasoning_content": e.Reasoning}, nil, nil))
	case e.Tool != nil:
		out := w.preamble()
		w.Content = true
		call := map[string]any{"index": e.Tool.Index, "id": e.Tool.ID, "type": "function", "function": map[string]any{"name": e.Tool.Name, "arguments": e.Tool.Args}}
		return append(out, w.frame(map[string]any{"tool_calls": []any{call}}, nil, nil))
	case e.Args != nil:
		w.Content = true
		call := map[string]any{"index": e.Args.Index, "function": map[string]any{"arguments": e.Args.Text}}
		return [][]byte{w.frame(map[string]any{"tool_calls": []any{call}}, nil, nil)}
	case e.Stop != "":
		out := w.preamble()
		w.finished = true
		return append(out, w.frame(map[string]any{}, e.Stop, e.Usage))
	}
	return nil
}

// Done is the terminal SSE frame.
func (w *Writer) Done() []byte {
	if !w.roleSent {
		return nil
	}
	return []byte("data: [DONE]\n\n")
}

// CompletionMessage is an assistant message in a non-streaming response.
type CompletionMessage struct {
	Role             string           `json:"role"`
	Content          string           `json:"content"`
	ReasoningContent string           `json:"reasoning_content,omitempty"`
	ToolCalls        []CompletionCall `json:"tool_calls,omitempty"`
}

// CompletionCall is one tool call in a non-streaming response.
type CompletionCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// Completion is a non-streaming chat-completion response.
type Completion struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int               `json:"index"`
		Message CompletionMessage `json:"message"`
		Finish  string            `json:"finish_reason"`
	} `json:"choices"`
	Usage map[string]any `json:"usage,omitempty"`
}

// Assemble folds events into one non-streaming response. The second result is
// non-nil when the upstream produced no usable answer.
func Assemble(model string, events []Event) ([]byte, error) {
	var text, reasoning, stop string
	var usage *Usage
	calls := map[int]*CompletionCall{}
	order := []int{}
	for _, e := range events {
		if e.Err != nil {
			return nil, e.Err
		}
		text += e.Text
		reasoning += e.Reasoning
		if e.Tool != nil {
			call := &CompletionCall{ID: e.Tool.ID, Type: "function"}
			call.Function.Name = e.Tool.Name
			call.Function.Arguments = e.Tool.Args
			calls[e.Tool.Index] = call
			order = append(order, e.Tool.Index)
		}
		if e.Args != nil {
			if call := calls[e.Args.Index]; call != nil {
				call.Function.Arguments += e.Args.Text
			}
		}
		if e.Stop != "" {
			stop = e.Stop
			usage = e.Usage
		}
	}
	if text == "" && reasoning == "" && len(order) == 0 {
		return nil, errEmptyAnswer
	}
	if stop == "" {
		stop = "stop"
	}
	msg := CompletionMessage{Role: "assistant", Content: text, ReasoningContent: reasoning}
	for _, index := range order {
		if call := calls[index]; call != nil {
			msg.ToolCalls = append(msg.ToolCalls, *call)
		}
	}
	resp := Completion{ID: ChatID(), Object: "chat.completion", Created: time.Now().Unix(), Model: model}
	resp.Choices = []struct {
		Index   int               `json:"index"`
		Message CompletionMessage `json:"message"`
		Finish  string            `json:"finish_reason"`
	}{{Index: 0, Message: msg, Finish: stop}}
	resp.Usage = usage.JSON()
	return json.Marshal(resp)
}

var errEmptyAnswer = &emptyAnswerError{}

type emptyAnswerError struct{}

func (*emptyAnswerError) Error() string { return "upstream ended without an answer" }

// IsEmptyAnswer reports whether err is the no-answer sentinel.
func IsEmptyAnswer(err error) bool {
	_, ok := err.(*emptyAnswerError)
	return ok
}
