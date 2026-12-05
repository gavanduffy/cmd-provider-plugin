# How Mistral differentiates a Vibe subscription

This document answers the core question: what exactly makes a request a Vibe subscription request rather than a normal Mistral API request. The answer is a stack of five signals. Only one of them is a single header; the others are credential provenance, dedicated account endpoints, split billing and a distinct request dialect.

## Signal 1: credential provenance (strongest)

The API key itself is the primary server-side distinguisher. A Vibe key is created by the `/vibe/sign-in` browser flow on the console origin, not by the generic API-key console. The exchange endpoint returns the key in `api_key`. Because the key is bound to the account entitlement, Mistral can decide server-side which budget and rate policy apply regardless of what the client claims.

This is the limit of spoofing: a client can reproduce every observable header and payload byte, but it cannot turn a non-entitled key into an entitled one. A custom interface must use a key that was legitimately issued to an account with the Vibe entitlement.

## Signal 2: the User-Agent fingerprint

Every Vibe request carries the header `User-Agent: mistral-client-python/Mistral-Vibe/<version>`. The default version is `3.1.5`. The same header is sent on sign-in, poll, exchange, whoami, models, budget and chat-completions.

This is the clear client-identification signal. It appears on all seven endpoints, which means a custom interface must set it globally rather than only on inference. The string is constructed in one function, `vibeUserAgent()`, so changing the `client_version` config changes it everywhere.

The other headers are ordinary: `Authorization: Bearer <key>`, `Content-Type: application/json`, `Accept: application/json` or `text/event-stream`, and `Cache-Control: no-cache` for streams. No custom `X-Mistral-*` or device header appears in the source or the compiled binary.

## Signal 3: dedicated account and identity endpoints

Mistral gives Vibe its own namespace on the console origin: `/vibe/sign-in`, `/vibe/sign-in/{process_id}/exchange` and `/vibe/whoami`. The `/vibe/` path is the server-side marker for the CLI product. The whoami response fields are the explicit entitlement record:

- `plan_type` and `plan_name` identify the subscription tier.
- `has_paid_vibe_entitlement` is a boolean that directly answers whether the account has a paid Vibe subscription.
- `organization_kind` describes the account type.

A custom interface that wants to present the same identity must call this endpoint with the Vibe `User-Agent` and the Vibe key, and must interpret those fields.

## Signal 4: split budgets

`GET /v1/billing/budget` returns two separate objects: `vibe_budget` and `api_budget`. Each has `usage_percentage`, `initial_budget`, `currency` and `reset_at`. The existence of a distinct `vibe_budget` is direct proof that Mistral accounts for Vibe CLI usage separately from general API usage. The plugin labels them `Vibe Code budget` and `API budget` and computes separate reset windows.

## Signal 5: request and response dialect

The Vibe client does not send plain OpenAI chat-completions JSON. It sends Mistral extensions: `reasoning_effort`, `parallel_tool_calls`, nested function tool definitions, Mistral tool-call `id`/`function` shapes, mixed text/image content arrays, and assistant reasoning as `{"type":"thinking","thinking":[...]}`. Responses mirror that with `text` and `thinking` chunks and Mistral-specific usage fields such as `num_cached_tokens`.

This dialect is the second most spoofable signal after the User-Agent. It is fully specified by the Go struct tags and the normalizers in `payload.go` and `sse.go`.

## What is not used

The compiled plugin was searched for additional fingerprinting. There is no custom device ID, no `X-Mistral-*` header, no telemetry endpoint, no client certificate and no second authentication token. The only client identity is the User-Agent plus the credential. This is what makes full protocol replication feasible.

## Differentiation summary table

| Signal | Where | Spoofable |
| Credential provenance | `/vibe/sign-in` issued key | No, must be a real Vibe key |
| User-Agent | all 7 endpoints | Yes, one constant |
| Vibe account namespace | `/vibe/whoami` | Yes, path and headers |
| Split budgets | `/v1/billing/budget` | Yes, response parsing only |
| Request dialect | `/v1/chat/completions` | Yes, fully specified |
