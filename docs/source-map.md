# Source map and constants

Every claim in the documents is anchored to a specific file. The line numbers below are from the current `main` checkout.

## Client identity

- `vibe/auth.go:221-222` defines `vibeUserAgent()` and the literal `mistral-client-python/Mistral-Vibe/` prefix.
- `vibe/payload.go:174-186` defines `vibeHeaders()`, including Authorization, Content-Type, User-Agent, Accept and Cache-Control.
- `vibe/config.go:37-42` defines the defaults: `api.mistral.ai`, `console.mistral.ai/api`, `3.1.5`, `32000`, `1.0` and `3`.
- `vibe/payload_test.go:65` asserts the exact default User-Agent string.

## Browser sign-in

- `vibe/auth.go:80-108` starts the sign-in, builds the PKCE challenge and calls POST `/vibe/sign-in`.
- `vibe/auth.go:110-180` polls `poll_url` and handles all status values.
- `vibe/auth.go:184-219` exchanges the one-time token at `/vibe/sign-in/{process_id}/exchange`.
- `vibe/auth.go:232-240` validates that the poll URL stays on the console origin.

## Inference

- `vibe/executor.go:45-84` builds the POST request to `/v1/chat/completions` with `vibeHeaders`.
- `vibe/executor.go:86-121` handles non-streaming responses and SSE fallback.
- `vibe/executor.go:200-260` implements the streaming pump.
- `vibe/payload.go:41-57` defines the JSON schema of the request body.
- `vibe/payload.go:59-93` applies defaults and mapping.
- `vibe/payload.go:96-171` maps user, assistant, tool and thinking content.

## Models and quota

- `vibe/models.go:12-40` lists the fallback catalogue the Vibe client ships.
- `vibe/models.go:74-135` calls `/v1/models` and filters results.
- `vibe/quota.go:29-100` calls `/vibe/whoami` and reads `plan_type`, `plan_name`, `has_paid_vibe_entitlement` and `organization_kind`.
- `vibe/quota.go:111-131` calls `/v1/billing/budget` and reads `vibe_budget` and `api_budget`.
- `vibe/quota_test.go:25-33` gives the exact whoami and budget JSON shapes.

## Response parsing

- `vibe/sse.go:13-62` implements the SSE decoder.
- `vibe/sse.go:64-100` defines the chunk and usage schemas.
- `vibe/sse.go:103-170` folds server deltas into OpenAI events.
- `vibe/sse.go:180-240` normalizes non-streaming responses.

## Config fields and registration

- `vibe/registration.go:9-75` registers all config fields and their defaults.
- `vibe/registration.go:80-190` lists the RPC methods.
- `vibe/accounts.go:11-60` implements the admin key-import endpoint.

## Artifact corroboration

`strings` on `build/vibe-cli-provider-plugin.so` confirms the literals `mistral-client-python/Mistral-Vibe/`, `/vibe/sign-in`, `/vibe/whoami`, `/v1/billing/budget`, `has_paid_vibe_entitlement`, `vibe_budget`, `api_budget`, `plan_type`, `plan_name`, `organization_kind`, `no-cache` and `thinking`. No additional fingerprinting header, device token or telemetry endpoint is present.
