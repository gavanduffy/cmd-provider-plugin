# CPA provider plugins for Mistral Vibe and Command Code Go

Two native CLIProxyAPI v8 plugins that translate CPA's OpenAI chat-completions requests into the wire format each upstream CLI uses.

| Plugin | Provider key | Upstream |
| --- | --- | --- |
| `vibe-cli-provider-plugin` | `vibe` | `https://api.mistral.ai/v1/chat/completions` |
| `cmdgo-provider-plugin` | `commandcode-go` | `https://api.commandcode.ai/alpha/generate` |

Both plugins are built from this directory. No separate GitHub repositories were created, per the workspace instruction.

## Build

```sh
make build
```

The shared libraries land in `build/`:

- `vibe-cli-provider-plugin.so` (`.dylib` on macOS, `.dll` on Windows)
- `cmdgo-provider-plugin.so`

Copy them into CPA's plugin directory and enable the plugin ids in CPA's `config.yaml`:

```yaml
plugins:
  enabled: true
  dir: /path/to/plugins
  configs:
    vibe-cli-provider-plugin:
      enabled: true
    cmdgo-provider-plugin:
      enabled: true
```

## Authentication

### Vibe

The plugin reproduces the Vibe CLI browser sign-in. CPA's OAuth entry starts `POST {browser_auth_api_base}/vibe/sign-in` with a PKCE challenge, returns the Mistral sign-in URL, polls for completion, and exchanges the one-time token for an API key.

For a headless CPA host, import an existing Mistral API key instead:

```sh
curl -X POST http://127.0.0.1:8317/v0/management/plugins/vibe-cli-provider-plugin/accounts \
  -H 'Content-Type: application/json' \
  -d '{"api_key":"...","label":"work"}'
```

An auth file can also be placed in CPA's auth directory:

```json
{"type":"vibe","api_key":"...","label":"work"}
```

### Command Code Go

The plugin sends inference to the Command Code CLI gateway, `POST /alpha/generate`, and imports CLI credentials. The [Go plan page](https://commandcode.ai/docs/plans/go) lists 61 models, which the plugin intersects with the public catalog. The official [Command Code Pi provider](https://github.com/CommandCodeAI/pi-commandcode-provider) states that Go credentials are not authorized for external tools and requires GOAT or higher. The documented Provider API bills usage against credits, which the Go subscription allowance does not cover. This CLI-gateway implementation is unsupported, so its access and billing are not guaranteed.

The OAuth entry opens:

```
https://commandcode.ai/studio/auth/cli?callback=http://localhost:5959/callback&state=...
```

The Studio page posts `{apiKey, state, userId, userName, keyName}` back to a loopback listener on ports 5959 through 5968. The listener must be reachable from the browser. If CPA runs in a container or on a remote host, forward those ports or import the key directly:

```sh
curl -X POST http://127.0.0.1:8317/v0/management/plugins/cmdgo-provider-plugin/accounts \
  -H 'Content-Type: application/json' \
  -d '{"api_key":"user_...","label":"work"}'
```

An auth file can also be placed in CPA's auth directory:

```json
{"type":"commandcode-go","api_key":"user_...","user_name":"Euan"}
```

## Configuration

### Vibe fields

| Field | Default | Meaning |
| --- | --- | --- |
| `api_base` | `https://api.mistral.ai` | Mistral API origin |
| `allow_api_billing` | `false` | Explicitly allow third-party inference billed against the API allowance |
| `browser_auth_api_base` | `https://console.mistral.ai/api` | Sign-in and key-exchange origin |
| `browser_base_url` | `https://console.mistral.ai` | Browser sign-in page origin |
| `client_version` | `3.2.0` | Vibe release in the User-Agent |
| `max_tokens` | `32000` | Output budget when the client names none |
| `temperature` | `1.0` | Sampling temperature when the client names none |
| `max_concurrency` | `3` | Simultaneous requests per credential |

### Mistral billing

As of December 1, 2026, Mistral separates the included Vibe and Studio allowance from the API allowance, and classifies third-party tools under API usage. CPA sends Vibe inference directly to Mistral's public chat-completions API, so those requests use the API allowance. A Vibe sign-in key and Vibe User-Agent do not make requests sent by CPA eligible for the Vibe CLI allowance.

Inference is disabled by default to avoid unexpected API charges. Set `allow_api_billing: true` in the Vibe plugin configuration to enable API-billed inference through CPA. For a third-party client that should run the official Vibe agent, Mistral documents vibe-acp for ACP-compatible clients. That uses a different integration from this CPA provider.

### Command Code fields

| Field | Default | Meaning |
| --- | --- | --- |
| `api_base` | `https://api.commandcode.ai` | Gateway origin |
| `studio_base` | `https://commandcode.ai` | Authorization page origin |
| `client_version` | `1.31.0` | `x-command-code-version` value |
| `max_tokens` | `64000` | Output budget when the client names none |
| `max_concurrency` | `3` | Simultaneous requests per credential |
| `working_dir` | plugin process cwd | Workspace in the CLI envelope |
| `project_slug` | derived from `working_dir` | `x-project-slug` value |
| `permission_mode` | `standard` | `standard`, `auto-accept`, `plan` |
| `mode` | empty | Optional CLI `mode` field |
| `collect_git` | `true` | Include branch and commit context |
| `memory_file` | empty | Optional text sent as the envelope's `memory` |

## Wire fidelity

### Vibe

The request mirrors the Vibe harness adapter:

- `POST {api_base}/v1/chat/completions`
- `Authorization: Bearer <key>`, `Content-Type: application/json`
- `Accept: application/json` for non-streaming and `text/event-stream` for streaming
- `User-Agent: mistral-client-python/Mistral-Vibe/<client_version>`
- `model`, `messages`, `temperature`, optional `top_p`, `max_tokens`, `metadata`, `tools`, `parallel_tool_calls`, `reasoning_effort`, `stream`
- user content is a string or a text and `image_url` array
- assistant reasoning is replayed as `{type:"thinking",thinking:[{type:"text",text}]}`
- tool results use `role: "tool"` with `tool_call_id` and `name`
- OpenAI tool definitions are nested as `{type:"function",function:{name,description,parameters}}`

Streaming and non-streaming responses are normalized into OpenAI chunks and completions, including reasoning content, tool calls, finish reasons and usage.

### Command Code Go

The request mirrors the bundled `command-code` CLI:

- `POST {api_base}/alpha/generate`
- `Content-Type: application/json`
- `User-Agent: cli`
- `x-command-code-version: <client_version>`
- `x-cli-environment: production`
- `x-project-slug: <slug>`
- `x-taste-learning: false`
- `x-session-id: sess_<16 hex>`, stable per conversation
- `Authorization: Bearer <key>`
- envelope `config` carries `workingDir`, `date`, `environment`, `structure`, `isGitRepo`, `currentBranch`, `mainBranch`, `gitStatus`, `recentCommits`
- `memory: null`, `taste: null`, `skills: null`
- `permissionMode` is `standard`, `auto-accept` or `plan`
- optional `threadId` when the client supplies a UUID and optional `mode`
- `params` carries `model`, `messages`, `tools`, `system`, `max_tokens`, `stream: true`, optional `temperature`, `top_p`, `reasoning_effort`
- user content is always an array of `{type:"text"}` and `{type:"image",image,mimeType}` parts
- assistant content is an array of `text`, `reasoning` and `tool-call` parts
- tool results are `{type:"tool-result",toolCallId,toolName,output:{type:"text",value}}`
- tools are `{name,description,input_schema}` with no extra `type` field

The gateway's line-delimited JSON events are translated into OpenAI chunks, including `text-delta`, `reasoning-delta`, `tool-call`, `tool-input-*` and `finish-step` usage.

## Behaviour notes

- Model discovery reads the live catalogs. The Vibe plugin falls back to the catalogue the Vibe client ships, and the Command Code plugin falls back to a small Go-plan list.
- Command Code model IDs keep their provider slash, for example `deepseek/deepseek-v4-pro`. Only `commandcode-go/`, `cmdgo/` and `commandcode/` routing prefixes are removed.
- Command Code image parts use the CLI's `{type:"image",image,mimeType}` shape. The gateway decides whether the selected model accepts them.
- Vibe tool-result images are flattened to text because CPA's OpenAI tool messages carry text content.
- Login flow state lives in memory. If CPA restarts during a browser flow, start the login again.
- Neither upstream exposes a stable public token-count endpoint for these credentials, so `count_tokens` reports `not_supported`.
- Both plugins register quota providers. Vibe reports its plan and available Vibe and API budgets with reset times. It keeps budget data when the Vibe identity endpoint rejects the imported key. Command Code reports credit balances, 5-hour and weekly windows, and billing-period reset information from its CLI billing endpoints.

## Tests

```sh
make test
make vet
```

The tests cover request-envelope shapes, header fingerprints, streaming parsers, model filtering, auth parsing and plugin registration.

## Releases

`make package` builds Linux x86-64 store archives in `dist/`:

- `vibe-cli-provider-plugin_0.2.2_linux_amd64.zip`
- `cmdgo-provider-plugin_0.2.2_linux_amd64.zip`
- `checksums.txt`

The registry lists both plugins for GitHub-release installation. Each archive contains only its plugin shared library at the zip root. The release packaging script produces Linux x86-64 artifacts only.
