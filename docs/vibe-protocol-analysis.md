# Vibe CLI protocol analysis

This document is the complete wire-level record of the Mistral Vibe CLI as observed through the `vibe/` package in this repository. The package was written to mirror the Vibe harness adapter, so it is the best available specification of the official client behavior. The Go struct tags, header construction and endpoint paths are the primary evidence; the compiled `.so` confirms them.

## 1. Two origins, distinct roles

The client uses two separate HTTP origins. Mixing them produces broken requests.

- `https://api.mistral.ai` is the inference origin. It serves `/v1/chat/completions`, `/v1/models` and `/v1/billing/budget`.
- `https://console.mistral.ai/api` is the account origin. It serves `/vibe/sign-in`, `/vibe/sign-in/{process_id}/exchange` and `/vibe/whoami`.
Because the configured account origin already ends in `/api`, the whoami call is exactly `https://console.mistral.ai/api/vibe/whoami`. Doubling the `api` path segment is a known implementation bug that the tests explicitly guard against.

## 2. Authentication and credential provenance

The Vibe credential does not come from the generic Mistral API-key console. It is minted by a browser sign-in flow that is specific to Vibe. The flow is PKCE-based and has four steps.

### Step 1: Start the sign-in

```http
POST https://console.mistral.ai/api/vibe/sign-in
Accept: application/json
Content-Type: application/json
User-Agent: mistral-client-python/Mistral-Vibe/3.1.5

{"code_challenge":"<base64url(SHA256(verifier))>","code_challenge_method":"S256"}
```

The verifier is 32 random bytes encoded as unpadded base64url. The challenge is the SHA-256 digest of that verifier, also unpadded base64url. The challenge method is the literal string `S256`.

### Step 2: Follow the returned URL and poll

The start response carries `process_id`, `sign_in_url`, `poll_url` and an expiry field that may be named `expires_at` or `expiresAt`. The client opens `sign_in_url` in a browser and polls `poll_url` with `GET` and the same `User-Agent`.

The poll URL is validated: it must share the configured scheme and host and its path must start with the configured base path plus `/vibe/sign-in`. This prevents a console response from redirecting the credential exchange to another origin.

Poll statuses: `pending` or empty means keep waiting; `completed` supplies an `exchange_token`; `expired`, `denied` and `error` are terminal. `HTTP 410` also means expired. The default flow lifetime is 10 minutes.

### Step 3: Exchange the one-time token

```http
POST https://console.mistral.ai/api/vibe/sign-in/{process_id}/exchange
Accept: application/json
Content-Type: application/json
User-Agent: mistral-client-python/Mistral-Vibe/3.1.5

{"exchange_token":"<frompoll>","code_verifier":"<originalverifier>"}
```

The response is `{"api_key":"..."}`. This key is the Vibe credential. Every later request uses it as `Authorization: Bearer <key>`.

### Step 4: Persist the credential

The stored record is `{"type":"vibe","api_key":"...","label":"...","email":"...","base_url":"..."}`. The auth parser also accepts `"mistral-vibe"` as the `type`. The local ID is the first 8 bytes of the SHA-256 of the key, hex-encoded; the file name uses the first 12 characters of that ID.

A headless host can skip the browser flow and import a key that was already minted by it, through `POST /v0/management/plugins/vibe-cli-provider-plugin/accounts` with `{"api_key":"..."}`. The key must still be a genuine Vibe credential. The plugin never checks or manufactures entitlement; it only stores and sends the key.

## 3. Inference request

The completion call is an OpenAI-to-Mistral translation. It goes to the inference origin with the Vibe identity header.

```http
POST https://api.mistral.ai/v1/chat/completions
Authorization: Bearer <vibe api key>
Content-Type: application/json
User-Agent: mistral-client-python/Mistral-Vibe/3.1.5
Accept: text/event-stream
Cache-Control: no-cache
```

For a non-streaming call the `Accept` header is `application/json` and `Cache-Control` is omitted. The streaming call adds both `Accept: text/event-stream` and `Cache-Control: no-cache`.

### Body schema

```json
{
"model":"mistral-large-4-0",
  "messages": [],
  "temperature":1.0,
  "top_p":null,
"max_tokens": 32000,
  "stream": true,
"tools": [],
  "parallel_tool_calls": true,
  "reasoning_effort": "high",
"metadata": {}
}
```

Fields with `omitempty` in the Go struct are absent when empty: `top_p`, `max_tokens` when zero, `tools`, `parallel_tool_calls` when false, `reasoning_effort` when empty, and `metadata` when nil. `model`, `messages`, `temperature` and `stream` are always present.

Defaults: `temperature` is `1.0`, `max_tokens` is `32000`. A client-supplied `max_tokens` or `max_completion_tokens` wins; a client-supplied `temperature` wins. `reasoning_effort` is mapped from OpenAI vocabulary: `low`/`minimal` to `low`, `medium` to `medium`, `high`/`xhigh`/`max` to `high`.

### Message mapping

- `system` and `developer` roles collapse to `role: "system"` with text blocks joined by two newlines.
- `user` content is a plain string when it contains no images. With images, it becomes an array of `{"type":"text","text":...}` and `{"type":"image_url","image_url":{"url":...}}` parts.
- `assistant` content with reasoning becomes an array whose first element is `{"type":"thinking","thinking":[{"type":"text","text":...}]}`, followed by a `text` chunk. Tool calls are emitted as `tool_calls` with nested `function.name` and `function.arguments`.
- `tool` results use `role: "tool"`, `tool_call_id` and `name`.
- Tools are `{"type":"function","function":{"name":...,"description":...,"parameters":...}}`. When at least one tool exists, `parallel_tool_calls` is set to `true`.

## 4. Streaming responses

The stream is server-sent events. The decoder normalizes CRLF to LF, splits on blank lines, and joins all `data:` lines in a frame. A literal `[DONE]` terminates the stream.

Each frame is a chat-completion chunk. `delta.content` is either a plain string or an array of `text` and `thinking` chunks. Tool-call deltas carry `index`, `id` and `function.name`/`arguments`. Usage can arrive as `prompt_tokens`, `completion_tokens`, `total_tokens`, `prompt_tokens_details.cached_tokens`, `completion_tokens_details.reasoning_tokens` or the legacy `num_cached_tokens`.

Finish reasons are normalized: `length`, `model_length` and `max_tokens` become `length`; `tool_calls`/`tool-calls` become `tool_calls`; `content_filter` is preserved; anything else becomes `stop`. A reason of `error` aborts the stream.

## 5. Non-streaming responses

The normalizer reads `choices[0].message.content` through the same string-or-chunks parser, falls back to `reasoning_content` for reasoning, and replays `tool_calls`. Tool arguments that are a JSON-encoded string are unquoted. The upstream `id` and `created` are preserved when present; otherwise fresh ones are generated.

## 6. Model discovery

```http
GET https://api.mistral.ai/v1/models
Accept: application/json
Authorization: Bearer <vibe api key>
User-Agent: mistral-client-python/Mistral-Vibe/3.1.5
```

The catalogue is filtered to chat models. IDs containing `embed`, `ocr`, `moderation`, `transcribe`, `tts`, `audio` or `voxtral` are dropped. Context length comes from `max_context_length` or `context_length`. Vision is inferred from `capabilities.vision` or the names `pixtral`/`vision`. Reasoning levels are assigned to `magistral`, `large-4`, `medium-3` and `vibe-cli` models.

The built-in fallback catalogue is what the Vibe client ships: `mistral-large-4-0`, `mistral-vibe-cli-latest`, `mistral-medium-latest`, `mistral-small-latest`, `ministral-3b-latest`, `ministral-8b-latest`, `magistral-medium-latest`, `magistral-small-latest`, `codestral-latest`, `devstral-medium-latest`, `devstral-small-latest`, `pixtral-large-latest` and `open-mistral-nemo`.

## 7. Identity, entitlement and budgets

These two calls are where the Vibe subscription is visible. Both send the same `Authorization` and Vibe `User-Agent`.

```http
GET https://console.mistral.ai/api/vibe/whoami
Accept: application/json
Authorization: Bearer <vibe api key>
User-Agent: mistral-client-python/Mistral-Vibe/3.1.5

GET https://api.mistral.ai/v1/billing/budget
Accept: application/json
Authorization: Bearer <vibe api key>
User-Agent: mistral-client-python/Mistral-Vibe/3.1.5
```

`whoami` returns `plan_type`, `plan_name`, `has_paid_vibe_entitlement` and `organization_kind`. The budget endpoint returns two independent objects, `vibe_budget` and `api_budget`, each with `usage_percentage`, `initial_budget`, `currency` and `reset_at`. The plugin labels them `Vibe Code budget` and `API budget`. A failed budget call does not discard the plan information.

## 8. Configuration and limits

`api_base` defaults to `https://api.mistral.ai`; `browser_auth_api_base` to `https://console.mistral.ai/api`; `client_version` to `3.1.5`; `max_tokens` to `32000`; `temperature` to `1.0`; `max_concurrency` to `3`. Concurrency is gated per credential. Token counting is reported as `not_supported` because no verified public token-count endpoint exists for these credentials.

## 9. Upstream error mapping

`401` becomes `invalid_auth`, `403` becomes `forbidden`, `429` becomes `rate_limit`, `404` becomes `unknown_model`, `413` becomes `invalid_request`, other 4xx becomes `invalid_request` and 5xx becomes `upstream_error`. Error messages are read from `error.message`, `message` or `detail`.
