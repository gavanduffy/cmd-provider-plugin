package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"github.com/gavanduffy/cmd-provider-plugin/internal/oa"
)

type credentialGate struct {
	cond   *sync.Cond
	active int
}

var gateMu sync.Mutex
var gates = map[string]*credentialGate{}

func acquire(id string) func() {
	gateMu.Lock()
	g := gates[id]
	if g == nil {
		g = &credentialGate{cond: sync.NewCond(&gateMu)}
		gates[id] = g
	}
	limit := getConfig().MaxConcurrency
	for g.active >= limit {
		g.cond.Wait()
	}
	g.active++
	gateMu.Unlock()
	return func() {
		gateMu.Lock()
		g.active--
		g.cond.Broadcast()
		gateMu.Unlock()
	}
}

type requestPlan struct {
	HTTP  pluginapi.HTTPRequest
	Model string
	Cred  credential
}

func prepareRequest(req pluginapi.ExecutorRequest, stream bool) (requestPlan, error) {
	var plan requestPlan
	if !getConfig().AllowAPIBilling {
		return plan, pluginabi.NewError(
			"billing_policy",
			"Mistral bills inference from third-party tools against the API allowance. Set allow_api_billing: true to permit these API-billed requests through CPA.",
			403,
		)
	}
	c, err := readCredential(req.StorageJSON, req.AuthAttributes)
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid Vibe credential", 401)
	}
	model := oa.StripModelPrefix(req.Model)
	if model == "" {
		return plan, pluginabi.NewError("invalid_request", "model is required", 400)
	}
	chat, err := oa.Parse(req.Payload)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), 400)
	}
	body, err := buildVibeRequest(chat, model, stream)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), 400)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", "cannot encode Mistral request", 400)
	}
	return requestPlan{
		HTTP: pluginapi.HTTPRequest{
			Method:  http.MethodPost,
			URL:     c.apiBase() + "/v1/chat/completions",
			Headers: vibeHeaders(c.APIKey, stream),
			Body:    raw,
		},
		Model: model,
		Cred:  c,
	}, nil
}

// execute answers one non-streaming completion with Mistral's own
// non-streaming call, exactly as Vibe's complete_async does.
func execute(req pluginapi.ExecutorRequest, sender httpSender) (pluginapi.ExecutorResponse, error) {
	plan, err := prepareRequest(req, false)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	release := acquire(req.AuthID)
	defer release()
	resp, err := sender.Do(plan.HTTP)
	if err != nil {
		return pluginapi.ExecutorResponse{}, pluginabi.NewError("transport_error", "Mistral upstream transport failed", 503)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.ExecutorResponse{}, upstreamError(resp.StatusCode, resp.Body)
	}
	contentType := strings.ToLower(resp.Headers.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") || bytes.Contains(resp.Body, []byte("data:")) {
		payload, err := assembleStream(resp.Body, plan.Model)
		if err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
		return pluginapi.ExecutorResponse{Payload: payload, Headers: http.Header{"Content-Type": {"application/json"}}, Metadata: map[string]any{"upstream_host": "mistral", "upstream_model": plan.Model}}, nil
	}
	payload, err := normalizeCompletion(resp.Body, plan.Model)
	if err != nil {
		return pluginapi.ExecutorResponse{}, upstreamError(http.StatusBadGateway, resp.Body)
	}
	return pluginapi.ExecutorResponse{Payload: payload, Headers: http.Header{"Content-Type": {"application/json"}}, Metadata: map[string]any{"upstream_host": "mistral", "upstream_model": plan.Model}}, nil
}

func assembleStream(body []byte, model string) ([]byte, error) {
	decoder := &sseDecoder{}
	acc := newAccumulator()
	var events []oa.Event
	for _, data := range append(decoder.feed(body), decoder.flush()...) {
		got, err := acc.events([]byte(data), model)
		if err != nil {
			return nil, pluginabi.NewError("upstream_error", err.Error(), 502)
		}
		events = append(events, got...)
	}
	payload, err := oa.Assemble(model, events)
	if err != nil {
		return nil, pluginabi.NewError("upstream_error", "Mistral ended without an answer", 502)
	}
	return payload, nil
}

type hostStreamResponse struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	StreamID   string      `json:"stream_id"`
}

type hostReadResponse struct {
	Payload []byte `json:"payload"`
	Error   string `json:"error"`
	Done    bool   `json:"done"`
}

func readHostStream(id string) (hostReadResponse, error) {
	var r hostReadResponse
	if err := hostRPC("host.http.stream_read", map[string]any{"stream_id": id}, &r); err != nil {
		return r, errors.New("upstream stream read failed")
	}
	if r.Error != "" {
		return r, errors.New("upstream stream failed")
	}
	return r, nil
}

func closeHostStream(id string) {
	_ = hostRPC("host.http.stream_close", map[string]any{"stream_id": id}, nil)
}

func emitStreamChunk(id string, payload []byte) error {
	return hostRPC("host.stream.emit", map[string]any{"stream_id": id, "payload": payload}, nil)
}

func closeStream(id, message string) {
	_ = hostRPC("host.stream.close", map[string]any{"stream_id": id, "error": message}, nil)
}

func closeStreamWithError(id, message string, err error) {
	var detail *pluginabi.Error
	_ = errors.As(err, &detail)
	if detail == nil {
		closeStream(id, message)
		return
	}
	_ = hostRPC("host.stream.close", map[string]any{"stream_id": id, "error": message, "error_detail": detail}, nil)
}

func readWholeStream(id string) ([]byte, error) {
	defer closeHostStream(id)
	var out []byte
	for {
		r, err := readHostStream(id)
		if err != nil {
			return nil, err
		}
		out = append(out, r.Payload...)
		if len(out) > 4<<20 {
			return nil, errors.New("upstream error body too large")
		}
		if r.Done {
			return out, nil
		}
	}
}

func openUpstreamStream(plan requestPlan, callbackID string) (hostStreamResponse, error) {
	var response hostStreamResponse
	err := hostRPC("host.http.do_stream", map[string]any{"host_callback_id": callbackID, "request": plan.HTTP}, &response)
	return response, err
}

func executeStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender httpSender) (map[string]any, error) {
	if streamID == "" {
		return nil, pluginabi.NewError("invalid_request", "stream ID required", 400)
	}
	plan, err := prepareRequest(req, true)
	if err != nil {
		return nil, err
	}
	release := acquire(req.AuthID)
	response, err := openUpstreamStream(plan, callbackID)
	if err != nil {
		release()
		return nil, pluginabi.NewError("transport_error", "Mistral upstream stream failed", 503)
	}
	if response.StreamID == "" {
		release()
		return nil, pluginabi.NewError("transport_error", "Mistral upstream stream unavailable", 503)
	}
	contentType := strings.ToLower(response.Headers.Get("Content-Type"))
	if response.StatusCode < 200 || response.StatusCode >= 300 || strings.Contains(contentType, "application/json") {
		raw, readErr := readWholeStream(response.StreamID)
		release()
		if readErr != nil {
			return nil, pluginabi.NewError("transport_error", "Mistral upstream stream failed", 503)
		}
		return nil, upstreamError(response.StatusCode, raw)
	}
	pump := &streamPump{source: response.StreamID, target: streamID, decoder: &sseDecoder{}, acc: newAccumulator(), writer: oa.NewWriter(plan.Model), model: plan.Model}
	go func() {
		defer release()
		defer closeHostStream(pump.source)
		pump.run()
	}()
	return map[string]any{"headers": response.Headers}, nil
}

type streamPump struct {
	source  string
	target  string
	decoder *sseDecoder
	acc     *streamAccumulator
	writer  *oa.Writer
	model   string
	stop    bool
}

func (p *streamPump) deliver(data string) bool {
	events, err := p.acc.events([]byte(data), p.model)
	if err != nil {
		closeStreamWithError(p.target, err.Error(), pluginabi.NewError("upstream_error", err.Error(), 502))
		return false
	}
	for _, event := range events {
		if event.Stop != "" {
			p.stop = true
		}
		for _, frame := range p.writer.Frames(event) {
			if emitStreamChunk(p.target, frame) != nil {
				closeStream(p.target, "client stream closed")
				return false
			}
		}
	}
	return true
}

func (p *streamPump) run() {
	for {
		r, err := readHostStream(p.source)
		if err != nil {
			closeStream(p.target, "Mistral stream failed")
			return
		}
		for _, data := range p.decoder.feed(r.Payload) {
			if !p.deliver(data) {
				return
			}
		}
		if r.Done {
			for _, data := range p.decoder.flush() {
				if !p.deliver(data) {
					return
				}
			}
			if !p.writer.Content {
				closeStream(p.target, "Mistral ended without an answer")
				return
			}
			if !p.stop {
				for _, frame := range p.writer.Frames(oa.Event{Stop: "stop"}) {
					_ = emitStreamChunk(p.target, frame)
				}
			}
			if frame := p.writer.Done(); len(frame) > 0 {
				_ = emitStreamChunk(p.target, frame)
			}
			closeStream(p.target, "")
			return
		}
	}
}

// upstreamError maps a Mistral refusal onto the status and code CPA's routing
// and cooldown pipeline reads.
func upstreamError(status int, body []byte) error {
	if status == 0 {
		status = http.StatusBadGateway
	}
	message := upstreamMessage(body)
	switch {
	case status == http.StatusUnauthorized:
		return pluginabi.NewError("invalid_auth", "Mistral rejected the API key", 401)
	case status == http.StatusForbidden:
		return pluginabi.NewError("forbidden", firstNonEmpty(message, "Mistral refused the request"), 403)
	case status == http.StatusTooManyRequests:
		return pluginabi.NewError("rate_limit", firstNonEmpty(message, "Mistral rate limit reached"), 429)
	case status == http.StatusNotFound:
		return pluginabi.NewError("unknown_model", firstNonEmpty(message, "Mistral model not found"), 400)
	case status == http.StatusRequestEntityTooLarge:
		return pluginabi.NewError("invalid_request", firstNonEmpty(message, "Mistral request is too large"), 413)
	case status >= 400 && status < 500:
		return pluginabi.NewError("invalid_request", firstNonEmpty(message, "Mistral rejected the request"), status)
	default:
		return pluginabi.NewError("upstream_error", firstNonEmpty(message, fmt.Sprintf("Mistral upstream error HTTP %d", status)), 502)
	}
}

func upstreamMessage(body []byte) string {
	var doc struct {
		Message string `json:"message"`
		Detail  any    `json:"detail"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	return firstNonEmpty(doc.Error.Message, doc.Message, detailText(doc.Detail))
}

func detailText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		if len(v) > 0 {
			return detailText(v[0])
		}
	case map[string]any:
		if s, ok := v["msg"].(string); ok {
			return s
		}
		if s, ok := v["message"].(string); ok {
			return s
		}
	}
	return ""
}

var _ = time.Now
