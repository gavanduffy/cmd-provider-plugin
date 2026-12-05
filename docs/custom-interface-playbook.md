# Custom interface playbook: reproducing the Vibe CLI identity

This document turns the protocol analysis into an implementation checklist. The goal is to make a non-official interface indistinguishable from the official Vibe CLI at the HTTP layer, using a credential the operator legitimately obtained from their own Mistral account.

## Step 1: fix the identity constant

Set one global constant and use it on every request. The exact string is `mistral-client-python/Mistral-Vibe/<version>`. The default version is `3.1.5`, but it should be configurable because Mistral may release new CLI versions.

```python
USER_AGENT=f"mistral-client-python/Mistral-Vibe/{CLIENT_VERSION}"
```

Common mistake: setting the header only on the chat-completions call. The sign-in, poll, exchange, whoami, models and budget calls all carry it. Use one helper that builds all headers.

## Step 2: get a real Vibe key

Either implement the four-step browser PKCE flow or import a key that was already issued by that flow. In both cases the key must be bound to an account with the Vibe entitlement. The plugin cannot manufacture entitlement; it only stores and forwards the key.

For a new flow: generate 32 random bytes, base64url-encode them without padding as the verifier, SHA-256 and base64url-encode it as the challenge, POST `code_challenge` and `code_challenge_method=S256` to `/vibe/sign-in`, open the returned URL in a browser, poll the trusted `poll_url` until `status=completed`, then POST `exchange_token` and `code_verifier` to the exchange URL. Store the resulting `api_key`.

## Step 3: build the header set

```python
def headers(api_key, stream=False):
h={"Authorization":f"Bearer {api_key}",
"Content-Type":"application/json",
"User-Agent":USER_AGENT}
if stream:
h["Accept"]="text/event-stream"
h["Cache-Control"]="no-cache"
else:
h["Accept"]="application/json"
return h
```

Note that the streaming variant adds `Cache-Control`. The plugin sets `Accept` to `application/json` for non-streaming calls, and the compiled string `no-cache` confirms the streaming variant.

## Step 4: send the exact body dialect

Translate OpenAI-style input to Mistral shape. Where OpenAI uses `max_completion_tokens`, prefer `max_tokens`. Map reasoning effort to `low`, `medium` or `high`. Nest tool details under `function`. Set `parallel_tool_calls` to true whenever tools are present. Convert assistant reasoning to a `thinking` chunk. Use string content when there are no images; use an array of `text` and `image_url` parts when there are.

Defaults when the client omits values: temperature `1.0` and `max_tokens` `32000`. Always emit `model`, `messages`, `temperature` and `stream`; emit the other fields only when they are non-empty.

## Step 5: use the same endpoints

- `POST https://api.mistral.ai/v1/chat/completions` for inference.
- `GET https://api.mistral.ai/v1/models` for the catalogue.
- `GET https://console.mistral.ai/api/vibe/whoami` for plan and entitlement.
- `GET https://api.mistral.ai/v1/billing/budget` for the Vibe Code and API budgets.
Keep `api_base` and `browser_auth_api_base` separate, and do not append an extra `/api` to the latter.

## Step 6: parse the responses exactly

For streams, split on blank lines, normalize CRLF, collect all `data:` lines per frame, treat `[DONE]` as finish, and read `delta.content` as either a string or an array of `text`/`thinking` chunks. Read tool calls from `delta.tool_calls` using the `index` to merge fragments. Map finish reasons to the normalized set. Read usage from both the new `*_tokens_details` fields and the legacy `num_cached_tokens`.

For non-streaming responses, read `choices[0].message.content` through the same parser, fall back to `reasoning_content`, and unquote JSON-string tool arguments.

## Step 7: verify wire fidelity

The fastest check is to use CPA tests as the oracle. `vibe/payload_test.go` asserts the exact User-Agent and header values; `vibe/quota_test.go` asserts the whoami and budget URLs; `vibe/sse_test.go` asserts the streaming parser. Run `make test` after any modification.

For an end-to-end check, point a local capture proxy at the configured origins and compare your request against the reference plugin request. They must match in method, path, header set, header order and body field order if the goal is byte-for-byte identity.

## Checklist

- [ ] Global User-Agent constant with configurable version
- [ ] User-Agent sent on all seven endpoints
- [ ] Bearer authorization on all authenticated endpoints
- [ ] Accept and Cache-Control vary correctly for streaming
- [ ] Body field names, defaults and omissions match
- [ ] Thinking chunks and nested tool shapes match
- [ ] Parallel tool calls flag set with tools
- [ ] Inference and account origins not mixed
- [ ] whoami and budget responses parsed
- [ ] SSE frames and [DONE] handled
- [ ] Uses a genuine Vibe-issued credential
