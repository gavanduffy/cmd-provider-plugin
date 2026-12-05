package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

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

func prepareRequest(req pluginapi.ExecutorRequest) (requestPlan, error) {
	var plan requestPlan
	c, err := readCredential(req.StorageJSON, req.AuthAttributes)
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid Command Code credential", 401)
	}
	model := cmdgoModel(req.Model)
	if model == "" {
		return plan, pluginabi.NewError("invalid_request", "model is required", 400)
	}
	chat, err := oa.Parse(req.Payload)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), 400)
	}
	body, err := buildEnvelope(chat, model)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), 400)
	}
	body.ThreadID = threadIDFromHeaders(req.Headers)
	raw, err := json.Marshal(body)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", "cannot encode Command Code request", 400)
	}
	seed := conversationSeed(chat, req.Headers)
	return requestPlan{
		HTTP: pluginapi.HTTPRequest{
			Method:  http.MethodPost,
			URL:     c.apiBase() + "/alpha/generate",
			Headers: ccHeaders(c.APIKey, sessionID(seed), projectSlug(body.Config.WorkingDir)),
			Body:    raw,
		},
		Model: model,
		Cred:  c,
	}, nil
}

func ccHeaders(apiKey, session, project string) http.Header {
	version := getConfig().ClientVersion
	return http.Header{
		"Authorization":          {"Bearer " + apiKey},
		"Content-Type":           {"application/json"},
		"Accept":                 {"*/*"},
		"User-Agent":             {"cli"},
		"X-Command-Code-Version": {version},
		"X-Cli-Environment":      {"production"},
		"X-Taste-Learning":       {"false"},
		"X-Session-Id":           {session},
		"X-Project-Slug":         {project},
	}
}

func conversationSeed(chat oa.Request, headers http.Header) string {
	for _, name := range []string{"x-session-id", "x-conversation-id"} {
		if value := strings.TrimSpace(headers.Get(name)); value != "" {
			return "session\x00" + value
		}
	}
	if value := strings.TrimSpace(chat.PromptCacheKey); value != "" {
		return "key\x00" + value
	}
	if value := strings.TrimSpace(chat.User); value != "" {
		return "user\x00" + value
	}
	var systems []string
	first := ""
	for _, message := range chat.Messages {
		if message.Role == "system" || message.Role == "developer" {
			systems = append(systems, oa.Text(message.Content, "\n"))
			continue
		}
		if first == "" && message.Role == "user" {
			first = oa.Text(message.Content, "\n")
		}
	}
	raw, _ := json.Marshal([]any{systems, first})
	sum := sha256.Sum256(raw)
	return "chat\x00" + hex.EncodeToString(sum[:16])
}

func projectSlug(workingDir string) string {
	slug := strings.TrimSpace(getConfig().ProjectSlug)
	if slug == "" && workingDir != "" {
		slug = filepath.Base(workingDir)
	}
	if slug == "" {
		slug = "workspace"
	}
	var b strings.Builder
	for _, r := range strings.ToLower(slug) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
		if b.Len() >= 64 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// execute answers one non-streaming completion. The Go gateway only streams,
// so the whole NDJSON body is folded into a single response.
func execute(req pluginapi.ExecutorRequest, sender httpSender) (pluginapi.ExecutorResponse, error) {
	plan, err := prepareRequest(req)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	release := acquire(req.AuthID)
	defer release()
	resp, err := sender.Do(plan.HTTP)
	if err != nil {
		return pluginapi.ExecutorResponse{}, pluginabi.NewError("transport_error", "Command Code upstream transport failed", 503)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.ExecutorResponse{}, upstreamError(resp.StatusCode, resp.Body)
	}
	payload, err := assembleBody(resp.Body, plan.Model)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	return pluginapi.ExecutorResponse{
		Payload:  payload,
		Headers:  http.Header{"Content-Type": {"application/json"}},
		Metadata: map[string]any{"upstream_host": "commandcode", "upstream_model": plan.Model},
	}, nil
}

func assembleBody(body []byte, model string) ([]byte, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, pluginabi.NewError("upstream_error", "Command Code returned an empty response", 502)
	}
	if trimmed[0] == '{' && bytes.Contains(trimmed, []byte(`"choices"`)) && !bytes.Contains(trimmed, []byte(`"type":"`)) {
		return trimmed, nil
	}
	decoder := &ndjsonDecoder{}
	acc := newCCAccumulator()
	var events []oa.Event
	lines := append(decoder.feed(body), decoder.flush()...)
	for _, line := range lines {
		if line == "[DONE]" {
			break
		}
		got, err := acc.handle([]byte(line))
		if err != nil {
			return nil, pluginabi.NewError("upstream_error", err.Error(), 502)
		}
		events = append(events, got...)
	}
	sawStop := false
	for _, event := range events {
		if event.Stop != "" {
			sawStop = true
		}
	}
	if !sawStop {
		events = append(events, oa.Event{Stop: "stop"})
	}
	payload, err := oa.Assemble(model, events)
	if err != nil {
		return nil, pluginabi.NewError("upstream_error", "Command Code ended without an answer", 502)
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
	plan, err := prepareRequest(req)
	if err != nil {
		return nil, err
	}
	release := acquire(req.AuthID)
	response, err := openUpstreamStream(plan, callbackID)
	if err != nil {
		release()
		return nil, pluginabi.NewError("transport_error", "Command Code upstream stream failed", 503)
	}
	if response.StreamID == "" {
		release()
		return nil, pluginabi.NewError("transport_error", "Command Code upstream stream unavailable", 503)
	}
	contentType := strings.ToLower(response.Headers.Get("Content-Type"))
	if response.StatusCode < 200 || response.StatusCode >= 300 || strings.Contains(contentType, "application/json") {
		raw, readErr := readWholeStream(response.StreamID)
		release()
		if readErr != nil {
			return nil, pluginabi.NewError("transport_error", "Command Code upstream stream failed", 503)
		}
		return nil, upstreamError(response.StatusCode, raw)
	}
	pump := &streamPump{source: response.StreamID, target: streamID, decoder: &ndjsonDecoder{}, acc: newCCAccumulator(), writer: oa.NewWriter(plan.Model), model: plan.Model}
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
	decoder *ndjsonDecoder
	acc     *ccAccumulator
	writer  *oa.Writer
	model   string
	stop    bool
}

func (p *streamPump) deliver(line string) bool {
	if line == "[DONE]" {
		return true
	}
	events, err := p.acc.handle([]byte(line))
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
			closeStream(p.target, "Command Code stream failed")
			return
		}
		for _, line := range p.decoder.feed(r.Payload) {
			if !p.deliver(line) {
				return
			}
		}
		if r.Done {
			for _, line := range p.decoder.flush() {
				if !p.deliver(line) {
					return
				}
			}
			if !p.writer.Content {
				closeStream(p.target, "Command Code ended without an answer")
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

func upstreamError(status int, body []byte) error {
	if status == 0 {
		status = http.StatusBadGateway
	}
	message, code := upstreamFailure(body)
	switch {
	case status == http.StatusUnauthorized:
		return pluginabi.NewError("invalid_auth", "Command Code rejected the API key", 401)
	case status == http.StatusForbidden && strings.Contains(code, "upgrade"):
		return pluginabi.NewError("forbidden", firstNonEmpty(message, "this Command Code plan cannot use the CLI gateway"), 403)
	case status == http.StatusForbidden:
		return pluginabi.NewError("forbidden", firstNonEmpty(message, "Command Code refused the request"), 403)
	case status == http.StatusTooManyRequests:
		return pluginabi.NewError("rate_limit", firstNonEmpty(message, "Command Code rate limit reached"), 429)
	case status == http.StatusNotFound:
		return pluginabi.NewError("unknown_model", firstNonEmpty(message, "Command Code model not found"), 400)
	case status == http.StatusRequestEntityTooLarge:
		return pluginabi.NewError("invalid_request", firstNonEmpty(message, "Command Code request is too large"), 413)
	case status >= 400 && status < 500:
		return pluginabi.NewError("invalid_request", firstNonEmpty(message, "Command Code rejected the request"), status)
	default:
		return pluginabi.NewError("upstream_error", firstNonEmpty(message, fmt.Sprintf("Command Code upstream error HTTP %d", status)), 502)
	}
}

func upstreamFailure(body []byte) (string, string) {
	var doc struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return "", ""
	}
	return firstNonEmpty(doc.Error.Message, doc.Message), firstNonEmpty(doc.Error.Code, doc.Code)
}

// cmdgoModel removes only this plugin's routing prefix. Command Code model ids
// contain a provider slash (deepseek/deepseek-v4-pro), so trimming every prefix
// would corrupt the model the gateway routes on.
func cmdgoModel(model string) string {
	model = strings.TrimSpace(model)
	for _, prefix := range []string{"command/", "commandcode-go/", "cmdgo/", "commandcode/"} {
		if strings.HasPrefix(model, prefix) {
			return strings.TrimPrefix(model, prefix)
		}
	}
	return model
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// threadIDFromHeaders carries a real UUID through; the CLI omits the field for
// its sess_ ids, and so do we.
func threadIDFromHeaders(headers http.Header) string {
	value := strings.TrimSpace(headers.Get("X-Thread-Id"))
	if uuidPattern.MatchString(value) {
		return value
	}
	return ""
}
