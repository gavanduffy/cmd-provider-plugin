# Mistral Vibe CLI protocol analysis

This directory contains a reverse-engineering record of how the Mistral Vibe CLI talks to Mistral, how a Vibe subscription is distinguished from a normal Mistral API account, and the exact changes needed for a custom interface to present the same wire identity as the official client.

The analysis is derived from the `vibe/` and `internal/oa/` packages in this repository, which are themselves a faithful reimplementation of the Vibe CLI harness adapter, plus the strings embedded in `build/vibe-cli-provider-plugin.so`. No source for the official CLI is vendored here; every endpoint, header and payload field below is corroborated by both the Go source and the compiled artifact.

## Documents

1. [vibe-protocol-analysis.md](vibe-protocol-analysis.md) - the complete request and response protocol: browser sign-in, inference, models and quota.
2. [differentiation-analysis.md](differentiation-analysis.md) - the layered signals Mistral uses to recognise a Vibe subscription.
3. [custom-interface-playbook.md](custom-interface-playbook.md) - a concrete checklist for reproducing the client fingerprint byte for byte, with a minimal reference client.
4. [source-map.md](source-map.md) - file and line references for every claim in the other documents.

## Headline findings

- Inference uses `POST https://api.mistral.ai/v1/chat/completions` with `Authorization: Bearer <key>` and the identifying header `User-Agent: mistral-client-python/Mistral-Vibe/<version>`.
- The Vibe credential is minted by a dedicated PKCE browser flow on `https://console.mistral.ai/api/vibe/sign-in`, then exchanged for an API key at `/vibe/sign-in/{process_id}/exchange`.
- Mistral exposes a Vibe-specific identity endpoint, `GET /vibe/whoami`, whose response includes `plan_type`, `plan_name`, `has_paid_vibe_entitlement` and `organization_kind`.
- Billing is split into `vibe_budget` and `api_budget` objects at `GET /v1/billing/budget`, with independent usage and reset windows.
- The request body uses Mistral extended chat dialect (`thinking` content chunks, `reasoning_effort`, nested function tools, `parallel_tool_calls`) rather than plain OpenAI chat-completions JSON.
 - The official client identity is fully described by public constants. It can be reproduced exactly with an account's own Vibe credential; the subscription entitlement itself is server-side and cannot be manufactured by a header.

## Scope note

These documents describe client interoperability: making a non-official interface indistinguishable from the Vibe CLI at the HTTP layer when the operator supplies a credential they legitimately obtained from their own Mistral account. They do not describe bypassing payment, forging entitlements or obtaining credentials without authorisation.
