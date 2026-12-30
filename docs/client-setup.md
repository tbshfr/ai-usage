# Client setup

Start `ai-usage` with the OTLP/HTTP receiver before configuring a client:

```sh
ai-usage --otlp-http 127.0.0.1:4318
```

The dashboard's **Setup** page (`/settings/setup`) shows the same configuration for
each client, with the receiver URL and bearer-token lines filled in.

The examples use a local receiver. For a remote receiver, use an HTTPS endpoint
and configure the bearer token in the same client section. Create one token
per machine or client on the dashboard's **OTLP tokens** page (`/settings/tokens`), and
group them (for example `work` and `private`) to compare usage per group; see
[OTLP tokens](configuration.md#otlp-tokens).

## Antigravity CLI

Install the Python hook on the machine running `agy`. It uses Python 3.8+
with SQLite and needs no additional packages or local ai-usage installation.
The hook was tested with Antigravity CLI 1.6.6 on Linux.

1. Create a private directory with `mkdir -p -m 700 ~/.config/ai-usage`.
   Download [antigravity.py](../web/public/integrations/antigravity.py) from
   **Client setup → Antigravity CLI** on your dashboard and save it there.
2. Save the following as `~/.config/ai-usage/antigravity.json` and run
   `chmod 600 ~/.config/ai-usage/antigravity.json`. Use the OTLP/HTTP URL
   including `/v1/logs`. Remote receivers require HTTPS. For an unauthenticated
   loopback receiver, omit the token property.

   ```json
   {
     "endpoint": "https://usage.example.com/v1/logs",
     "token": "<token>"
   }
   ```

3. Merge this entry into `~/.gemini/config/hooks.json` and start a new session.

   ```json
   {
     "ai-usage": {
       "Stop": [{
         "type": "command",
         "command": "python3 -I ~/.config/ai-usage/antigravity.py",
         "timeout": 8
       }]
     }
   }
   ```

After a turn, check **Sessions → Requests**. Each stop reads new
`gen_metadata` rows from the current conversation's SQLite database in
read-only mode. The hook locates the profile's `conversations/` directory
from `transcriptPath` without reading the transcript. If the path is missing
or unrecognized, it uses `~/.gemini/antigravity-cli/conversations/`.

For hosts that launch `agy acp` with a separate `--gemini-dir`, check whether
they load your global hooks. If they don't, merge the same Stop hook into
`<gemini-dir>/config/hooks.json` on the machine running the agent.

The first stop in a resumed conversation includes its existing calls. Timestamps
reflect collection time, so earlier calls count toward the day of collection.
The database format is undocumented and may change with CLI updates.

The hook sends model and token counts, session and response IDs, collection
time and event labels. It also reports generation duration and reasoning
effort when available. Agent shows `main` or `subagent` based on the root
conversation ID. The hook does not send prompts or response text.

To include Git details, add `"include_git": true` to `antigravity.json`.
This requires Git on the CLI machine. The hook sends the local repository
name and current branch from the agent's working directory at stop time.
It omits remote URLs, absolute paths and the branch for a detached HEAD.
Earlier calls collected on a resumed conversation share that snapshot.

After upgrading the server, download the updated script again to collect
these fields on new calls. The hook keeps its position and unsent usage in
`~/.config/ai-usage/antigravity.sqlite`. Failed deliveries retry on the next
stop. To retry manually, run `python3 -I ~/.config/ai-usage/antigravity.py --flush`.
Remove the hook entry to stop collection.

## OpenCode

OpenCode 2.x exports OpenTelemetry natively; no plugin is needed. OpenCode 1.x
and the `@devtheops/opencode-plugin-otel` plugin are no longer supported.

Model calls run in OpenCode's background service, not in the terminal UI, so
set the exporter environment on the service and restart it:

```sh
opencode service set env OTEL_EXPORTER_OTLP_ENDPOINT http://127.0.0.1:4318
opencode service restart
```

OpenCode stores these values in `~/.config/opencode/service.json` and passes
them only to the service, so other OpenTelemetry clients on the machine do not
pick them up. Variables exported in your shell, or set as a prefix on the
`opencode` command, do not reach a service that is already running. For
`opencode run --standalone`, set them in that process's environment instead.

For an authenticated remote receiver, use its HTTPS origin and add the header:

```sh
opencode service set env OTEL_EXPORTER_OTLP_ENDPOINT https://usage.example.com
opencode service set env OTEL_EXPORTER_OTLP_HEADERS 'Authorization=Bearer <token>'
opencode service restart
```

OpenCode always sends OTLP/HTTP JSON and ignores
`OTEL_EXPORTER_OTLP_PROTOCOL`, so gRPC is not available. It also exports traces
and logs for all of its internal work; neither `OTEL_LOGS_EXPORTER=none` nor
per-signal endpoints turn that off. `ai-usage` stores one row per model call
and counts the rest (a few hundred spans per session) as ignored on the Stats
page. The log records include the
CLI arguments, which can contain prompt text, and filesystem paths; `ai-usage`
never stores them.

Reported costs take priority; missing costs can use the local pricing
fallback.

Verify after an OpenCode request:

```sh
curl -s 'http://127.0.0.1:8080/api/generations?source=opencode&limit=1' | jq '.[0]'
```

## Codex CLI

Codex has a native OTLP log exporter. Add this block to the user-level
`~/.codex/config.toml`. Project-level `.codex/config.toml` files cannot set
`otel`.

```toml
[otel]
environment = "production"
log_user_prompt = false
exporter = { otlp-http = {
  endpoint = "http://127.0.0.1:4318/v1/logs",
  protocol = "json"
} }
```

For an authenticated remote receiver, use its HTTPS URL ending in `/v1/logs`
and add a header inside the `otlp-http` object:

```toml
headers = { "authorization" = "Bearer ${AI_USAGE_OTLP_TOKEN}" }
```

Export `AI_USAGE_OTLP_TOKEN` before starting Codex. Keep
`log_user_prompt = false`. Other Codex events can still contain tool data or
identity metadata, but `ai-usage` reads only the terminal token event fields.

Verify after completing a prompt and allowing Codex to flush its asynchronous
export batch, which may happen at shutdown:

```sh
curl -s 'http://127.0.0.1:8080/api/generations?source=codex&limit=1' \
  | jq '.[0] | {model,inputTokens,outputTokens,reasoningTokens}'
```

## Claude Code

Claude Code has built-in OpenTelemetry support, configured with environment
variables. Add them to the `env` block of `~/.claude/settings.json` so every
session exports:

```jsonc
{
  "env": {
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_METRICS_EXPORTER": "none",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318",
  },
}
```

For an authenticated remote receiver, change the endpoint to its HTTPS origin
and add:

```jsonc
"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer <token>"
```

Leave `OTEL_LOG_USER_PROMPTS`, `OTEL_LOG_ASSISTANT_RESPONSES`,
`OTEL_LOG_TOOL_DETAILS`, and `OTEL_LOG_RAW_API_BODIES` unset. `ai-usage`
stores one generation for each `claude_code.api_request` event, including
helper calls such as session-title generation, and ignores metrics and other
events. Claude Code's reported `cost_usd` is used when positive; a zero
estimate is left for the local pricing fallback. The reasoning-effort setting
(`effort`) is shown on each request. The `api_request` event has no
reasoning-token count, so reasoning appears as unknown.

Claude Code batches logs and exports every 5 seconds by default
(`OTEL_LOGS_EXPORT_INTERVAL`, in milliseconds). Verify after a prompt:

```sh
curl -s 'http://127.0.0.1:8080/api/generations?source=claude-code&limit=1' \
  | jq '.[0] | {model,inputTokens,cacheReadTokens,outputTokens,cost}'
```

## VS Code GitHub Copilot

Copilot Chat has native OpenTelemetry support. Open the VS Code user
`settings.json` and add:

```jsonc
{
  "github.copilot.chat.otel.enabled": true,
  "github.copilot.chat.otel.otlpEndpoint": "http://127.0.0.1:4318",
}
```

The endpoint default is `http://localhost:4318`, so a local receiver only needs
`enabled`. Keep `captureContent` at its `false` default. Reload the window after
changing these settings. `exporterType` selects `otlp-http` (the default) or
`otlp-grpc`; the `file` and `console` exporters do not send data to `ai-usage`.

For an authenticated remote receiver, set `otlpEndpoint` to its HTTPS origin
and add the bearer token:

```jsonc
"github.copilot.chat.otel.headers": { "Authorization": "Bearer <token>" },
```

Alternatively, keep the token out of `settings.json` and provide it through the
environment VS Code starts from. Older Copilot Chat versions, which have no
`headers` setting, need this:

```sh
OTEL_EXPORTER_OTLP_HEADERS='Authorization=Bearer <token>' code
```

On Windows, store the header in the user environment before starting VS Code:

```powershell
[Environment]::SetEnvironmentVariable(
  "OTEL_EXPORTER_OTLP_HEADERS",
  "Authorization=Bearer <token>",
  "User"
)
```

Environment variables such as `OTEL_EXPORTER_OTLP_ENDPOINT` and
`COPILOT_OTEL_ENDPOINT` take precedence over these settings. Copilot's
[agent monitoring guide](https://code.visualstudio.com/docs/agents/guides/monitoring-agents)
documents the integration.

Copilot does not report a cost. `ai-usage` estimates one when the model and
token fields match available pricing.

For BYOK calls, `ai-usage` uses Copilot's reported `gen_ai.provider.name` when
it names a provider other than `github`. If the reported provider is `github`
or absent, loopback endpoints such as `localhost` and `127.0.0.1` are labeled
`local`. Copilot's shared
OpenAI-compatible fetcher reports `github` even for BYOK calls, so `ai-usage`
identifies Anthropic, Gemini (Google), OpenAI, OpenRouter, xAI, and standard
Azure endpoints by their `server.address` when necessary. Copilot inference
hosts in the [GitHub allowlist](https://docs.github.com/en/copilot/reference/copilot-allowlist-reference)
remain `github`. Other endpoints are grouped as `custom` when their hostname
does not identify the BYOK provider. When `server.address` is absent, Copilot's
reported provider is kept.

Verify after a Copilot Chat request:

```sh
curl -s 'http://127.0.0.1:8080/api/generations?source=copilot&limit=1' | jq '.[0]'
```

## Troubleshooting

Check the ingestion counters when a client does not appear:

```sh
curl -s http://127.0.0.1:8080/api/stats | jq
```

- `received` should increase when a client exports.
- `stored` increases for new generation records.
- `deduplicated` increases when a client retries a batch already stored.
- `ignoredNotUsed` includes aggregate metrics and non-terminal logs.
- `normalizationErrors` indicates malformed generation telemetry.

An authenticated receiver returns `401` when the bearer token is missing,
incorrect or revoked. These failures appear as `request rejected` in the server log and
do not enter the normalization pipeline.
