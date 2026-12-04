# Telemetry mapping

This reference records the payloads used to implement and test the source
normalizers. Copilot was captured on 2026-08-30. Codex was captured on
2026-09-07 with CLI v0.153.4. Claude Code was captured on 2026-09-24.
OpenCode 2.4.2 was captured on 2026-11-29.
The sanitized fixtures under `testdata` come from those captures.

## Captured source versions

| Source | Version evidence | Encoding observed | Endpoint paths |
|---|---|---|---|
| OpenCode 2.4.2 (native, `@effect/opentelemetry` 4.1.0) | resource `service.name=opencode`, `service.version=2.4.2` | Always JSON (`application/json`); `OTEL_EXPORTER_OTLP_PROTOCOL` is ignored | `/v1/traces`, `/v1/logs` |
| VS Code GitHub Copilot (copilot-chat extension 0.63.0; VS Code version not recorded) | resource `service.name=copilot-chat` | Always JSON (`application/json`) | `/v1/traces`, `/v1/metrics`, `/v1/logs` |
| Codex CLI 0.153.4 (Rust OTel SDK 0.31.0) | resource `service.name=codex_cli_rs` | JSON observed (`application/json`) | `/v1/logs`, `/v1/traces`, `/v1/metrics` |
| Claude Code 2.1.280 | resource `service.name=claude-code`, `service.version=2.1.280` | Protobuf observed (`application/x-protobuf`) | `/v1/logs`, `/v1/metrics` |

Resource attributes:

- opencode: `service.name=opencode`, `service.version=2.4.2`,
  `deployment.environment.name` (release channel, e.g. `latest`),
  `opencode.client` (`cli`), `opencode.run` and `service.instance.id` (one
  random value per process; the CLI and its server export separately)
- copilot-chat: `service.name=copilot-chat`, `service.version=0.63.0`,
  `session.id` (VS Code session; concatenates a GUID and a Unix-ms timestamp)
- Codex: `service.name=codex_cli_rs`, `service.version=0.153.4`, `env`,
  `host.name`, and Rust OTel SDK metadata

## Copilot

### Span tree

One agent turn exports across multiple `traces` batches, all sharing one
`traceID`. Observed tree (fixture `traces-invoke-agent.json` +
`traces-chat-tools.json` came from the same trace):

```
invoke_agent "GitHub Copilot Chat"      (root; the agent turn)
├── chat gpt-5.6-luna                   (main LLM call)
├── execute_tool runSubagent
│   └── invoke_agent "Explore"          (sub-agent)
│       ├── chat claude-haiku-4.5       (sub-agent LLM call ×2)
│       └── execute_tool read_file ×N
```

Title generation exports a standalone root `chat gpt-4o-mini-*` span in its
own batch with its own trace ID. It is a usage record, not an aggregate.

Span types:

| Span | `gen_ai.operation.name` | Role |
|---|---|---|
| `chat <model>` | `chat` | Generation record (one per LLM API call) |
| `invoke_agent <name>` | `invoke_agent` | Session aggregate; not a generation record |
| `execute_tool <name>` | `execute_tool` | Tool call; not a generation record |

### `chat` span attributes

| Attribute | Type | Notes |
|---|---|---|
| `gen_ai.provider.name` | Str | `"github"` |
| `gen_ai.request.model` | Str | e.g. `claude-haiku-4.5` |
| `gen_ai.response.model` | Str | e.g. `claude-haiku-4.5-20251001` |
| `gen_ai.response.id` | Str | |
| `gen_ai.response.finish_reasons` | Slice | e.g. `[stop]` |
| `gen_ai.usage.input_tokens` | Int | |
| `gen_ai.usage.output_tokens` | Int | |
| `gen_ai.usage.cache_read.input_tokens` | Int | present on most models; 0 for non-cached |
| `gen_ai.usage.cache_creation.input_tokens` | Int | present on Claude spans, absent on GPT spans |
| `gen_ai.usage.reasoning.output_tokens` | Int | new convention |
| `gen_ai.usage.reasoning_tokens` | Int | Legacy alias observed simultaneously on the same spans |
| `copilot_chat.request.options` | JSON string | GPT-5.6 chat spans contain `reasoning.effort: "none"`; title generation has only `stream: true`, while `claude-haiku-4-5-20251001` spans contain `thinking.budget_tokens: 16000` |
| `gen_ai.request.stream` | Bool | |
| `gen_ai.request.temperature` / `top_p` / `max_tokens` | Int/Double | |
| `gen_ai.response.time_to_first_chunk` | Double | seconds |
| `copilot_chat.time_to_first_token` | Int | milliseconds |
| `copilot_chat.server_request_id` | Str | |
| `copilot_chat.copilot_usage_nano_aiu` | Int | proprietary usage unit; not a token count |
| `gen_ai.conversation.id` | Str | chat conversation GUID |
| `copilot_chat.session_id` / `.chat_session_id` / `.parent_chat_session_id` | Str | tool-call rounds get their own `chat_session_id` |
| `gen_ai.agent.name` | Str | only on sub-agent spans, e.g. `tool/runSubagent-Explore` |
| `github.copilot.git.branch` | Str | observed; `.repository`/`.commit_sha` not observed in this capture but expected per docs |
| `github.copilot.agent.type` | Str | |
| `error.type`, `exception.*` | | on failed tool-call spans |

Content-bearing attributes were present even though `captureContent` defaults
to false: `gen_ai.input.messages`, `gen_ai.output.messages`,
`gen_ai.system_instructions`, `gen_ai.tool.definitions`,
`gen_ai.tool.call.arguments`, `gen_ai.tool.call.result`,
`copilot_chat.user_request`, `copilot_chat.reasoning_content`, and
`span.status.message` on failed tools. Fixtures carry these keys redacted to
`"[REDACTED]"`. Ingestion must never store them.

No cost attribute exists anywhere in Copilot telemetry. No `server.address`
was observed.
The `reasoning.effort`, `output_config.effort`, or top-level
`reasoning_effort` request setting is stored in the database's
`reasoning_effort` column when present. The
captured Claude Haiku 4.5 spans use `thinking.budget_tokens`, a token budget rather
than an effort setting, so those calls leave the column NULL.

### Metrics (ignore for generation records)

`copilot_chat.session.count` (sum), `gen_ai.client.operation.duration`
(histogram, seconds, dims incl. `gen_ai.provider.name=github`),
`gen_ai.client.token.usage` (histogram, dims `gen_ai.token.type` ∈
`input|output`), plus `copilot_chat.*` counters. Histograms are aggregates, so
ingesting them would double count.

### Logs (ignore for generation records)

Per-call events linked by trace/span ID:
`gen_ai.client.inference.operation.details` (request/response model, finish
reasons, usage ints, temperature/max tokens), `copilot_chat.agent.turn`
(usage + `tool_call_count`), `copilot_chat.tool.call`. Redundant with `chat`
spans; spans win because they carry duration and stable IDs.

## OpenCode

OpenCode 2.x exports telemetry natively when `OTEL_EXPORTER_OTLP_ENDPOINT` is
set in the process that runs the model calls (the background service, or the
`opencode run --standalone` process). Per-signal endpoints alone do not enable
it, `OTEL_LOGS_EXPORTER=none` does not disable logs, and
`OTEL_EXPORTER_OTLP_HEADERS` is honored. OpenCode 1.x used the third-party
`@devtheops/opencode-plugin-otel` plugin (`opencode.llm` spans); that format
is no longer ingested.

### Spans

Traces carry every internal effect as a span (plugin loading, SQL
transactions, HTTP handlers, model resolution; about 200 spans for a two-step
run); the pipeline counts them as ignored (`not_a_generation`). Only one
shape carries usage:

- `SessionStep.attempt`: one per model attempt. Its children are
  `LLM.compile`, `LLM.stream` (the provider call), and `Tool.execute` for tool
  calls the model requested, so the span duration also covers those tools.
  `SessionRunner.runStep` is its parent.

`LLM.stream` repeats `gen_ai.provider.name` and `gen_ai.request.model` but has
no usage. `SessionTitle.attempt` (title generation) makes a model call but
exports neither model nor usage, so title generation is not counted.
`session.id` is set on every span created inside a session.

| Field | `SessionStep.attempt` attribute |
|---|---|
| provider | `gen_ai.provider.name` (e.g. `openrouter`) |
| model | `gen_ai.request.model` (e.g. `~anthropic/claude-haiku-latest`) |
| input tokens, including cache | `gen_ai.usage.input_tokens` |
| output tokens, including reasoning | `gen_ai.usage.output_tokens` |
| cache read | `gen_ai.usage.cache_read.input_tokens` |
| cache write | `gen_ai.usage.cache_creation.input_tokens` |
| reasoning | not reported |
| cost USD | `opencode.usage.cost_usd` (double) |
| agent | `gen_ai.agent.name` (e.g. `build`) |
| session | `session.id` |
| finish reason | `gen_ai.response.finish_reasons` (array, e.g. `tool-calls`, `stop`) |
| time to first output | `opencode.llm.first_output_ms` |

The inclusive counts were checked against opencode's own per-step records:
`input_tokens` 8476 = 284 uncached + 8192 cache read, and `output_tokens`
561 = 230 text + 331 reasoning. Costs matched exactly.

`opencode.usage.cost_usd` is treated as harness-reported cost, including
zero for free models. OpenCode Go (provider `opencode-go`) reports zero for
calls its subscription covers; for it zero leaves cost unknown so the pricing
catalog estimates it at API rates.

### Logs and metrics

Log bodies are arrays of `[message, JSON details]` (watcher events, startup,
shutdown, bus events). The details include CLI arguments, which can contain
the prompt, and filesystem paths. No record carries usage, so all are counted
as ignored. No metrics were exported.

## Codex

### Signals compared

| Field | `codex.sse_event` / `response.completed` log | `handle_responses` span | `session_task.turn` span / metrics |
|---|---|---|---|
| per-LLM-response granularity | yes (12 captured) | transport spans (1009 captured; 10 token-bearing) | per-turn aggregates (5 captured) |
| model + conversation | both present | absent on token-bearing spans | present on turn spans |
| all token buckets | yes | yes on some spans | yes, but aggregated |
| stable trace/span IDs | empty | present | present |
| chosen | yes | no | no |

The selected log has `event.name=codex.sse_event` and
`event.kind=response.completed`. Its mapping is:

| Generation field | Codex attribute / value |
|---|---|
| Timestamp | `event.timestamp` (RFC3339; OTLP record timestamp is zero in captures) |
| Source / ServiceName | `"codex"` / resource `service.name` |
| Model | `model` |
| Provider | absent → empty |
| InputTokens | `input_token_count` (Str observed) |
| OutputTokens | `output_token_count` (Str observed; raw value includes reasoning) |
| CacheReadTokens | `cached_token_count` (Int observed) |
| CacheCreationTokens | `cache_write_token_count` (Int observed) |
| ReasoningTokens | `reasoning_token_count` (Int observed; subset of output) |
| ReasoningEffort | `model_reasoning_effort` (`medium` observed; absent on one captured response) |
| ConversationID | `conversation.id` |
| Cost / Duration / trace IDs | absent → nil / zero / empty |

Numeric parsing accepts compatible int/double/string encodings. Longer
cache/reasoning attribute spellings from an earlier draft are accepted as
fallbacks, but the names above are what CLI 0.153.4 actually emitted.

Codex uses OpenAI-style inclusive buckets. Canonical input is
`input - cached - cache_write`, clamped at zero. Canonical output is
`output - reasoning`, also clamped at zero. The captured row
`input=24276, cached=23296, output=132, reasoning=19` therefore becomes
`input=980, cache=23296, output=113, reasoning=19`; its canonical total is
24408, exactly the captured `tool_token_count`. Turn-span totals likewise
show that reasoning is already included in output. Raw database columns remain
as emitted; SQL aggregates and individual API/UI records apply the mirrors
`UncachedInput` and `NonReasoningOutput`.

No per-response cost exists. A provider name appears on a separate
conversation-start event, but correlating mutable session state would make
ingestion order-dependent, so the response row keeps provider empty. Metrics
are aggregate histograms and Codex spans are ignored as non-generation spans.

Other Codex log types are privacy-sensitive even with
`log_user_prompt=false`: tool results can contain `arguments` and `output`, and
identity metadata includes `user.email`, `user.account_id`, and `host.name`.
The normalizer only reads the whitelisted response metadata above. Fixture
Fixture sanitization also removes those fields, along with paths and conversation,
thread, turn, and call identifiers.

## Claude Code

Since Claude Code 2.1.332, desktop Code tab sessions report
`service.name=claude-code-desktop` instead of `claude-code`. Any `service.name`
starting with `claude-code` is ingested as source `claude-code`, and the
original name stays in `service_name`.

Claude Code 2.1.280 was captured on 2026-09-24. Each `claude_code.api_request`
log (attribute `event.name=api_request`) is one successful model call, with
`session.id`, `prompt.id`, `request_id`, `event.sequence`, `model`,
`input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_creation_tokens`,
`cost_usd`, `duration_ms`, `ttft_ms`, `speed`, `effort`, and `query_source`. Numeric
token and duration values arrive as strings; `cost_usd` is a double. The
captured Opus call with 2 input tokens, 26,473 cache-read tokens, and 13,072
cache-creation tokens confirms that input is already the uncached bucket. No
reasoning-token attribute was observed: the Anthropic API folds thinking
tokens into `output_tokens`, so reasoning stays unknown and output includes
it. `effort` (the reasoning-effort setting, `medium` in the capture) is stored
in the `reasoning_effort` column. Calls without it, such as the Haiku title call in the
capture, store NULL.

Positive `cost_usd` is Claude Code's own estimate and is treated as
harness-reported cost. Zero leaves cost unknown so the pricing catalog can
supply one. Provider is always `anthropic`; the events do not say whether the
call went to the Anthropic API, Bedrock, or Vertex.

`query_source` separates main-thread calls (`repl_main_thread`) from helper
calls such as `generate_session_title` (Haiku in the capture). Helper calls are
real spend and are stored like any other call. `prompt.id` groups every event
caused by one user prompt; `session.id` becomes the conversation ID.

The log's trace/span IDs are empty. `request_id` (the Anthropic `req_…` ID) is
unique per response, so dedup uses it alone. Without it, dedup falls back to
the session ID, record timestamp, and `event.sequence`.
`claude_code.assistant_response` repeats the request ID and model but has no
usage, and the prompt, at-mention, plugin, settings, and MCP events describe
the session. None of those become generation rows. The `claude_code.token.usage`
and `claude_code.cost.usage` metrics aggregate the same calls and are ignored.

Resource attributes carry no identity. Log records carry `user.email`,
`user.account_id`, `user.account_uuid`, `user.id`, and `organization.id`;
fixture sanitization redacts them along with `session.id`, `prompt`, and
`tool_parameters`. The request, client-request, prompt, and message IDs in
the fixtures were replaced with consistent random values.

## Normalization decisions

### Authoritative signals

OpenCode uses `SessionStep.attempt` spans because they are the only signal
with usage, and they carry cost and stable trace and span IDs.

Copilot uses `chat` spans for the same reasons. Codex uses its terminal
`response.completed` log because its spans and metrics either aggregate a turn
or lack model and conversation identity. Claude Code uses
`claude_code.api_request` events.
Each source therefore has one authoritative signal.

### Deduplication keys

- Copilot: `sha256("copilot|" + traceID + "|" + spanID)`
- opencode: `sha256("opencode|" + traceID + "|" + spanID)`
- Codex: SHA-256 over length-prefixed source/conversation/full-precision UTC
  event timestamp/model fields plus explicit nil-or-value encodings for the
  five token buckets
- Claude Code: `sha256("claude-code|request|" + request_id)`, falling back to
  `sha256("claude-code|" + session.id + "|" + decimal timeUnixNano + ":" + decimal event.sequence)`

Trace/span IDs are stable across export batches: one Copilot agent turn was
exported in four separate `traces` batches reusing the same traceID and span
IDs. The non-nil merge upsert deduplicates those batches while retaining fields
that arrive later.

Codex log records have empty trace/span IDs. Its content-derived key is stable
across exporter retries and distinguishes missing tokens from explicit zero.
Two genuinely separate responses with the same conversation, timestamp,
model, and all token values remain a residual collision risk because Codex
emits no response ID.

### Generation mapping

For the two span-based sources, `Timestamp` = span start (UTC), `Duration` = end − start,
`TraceID`/`SpanID` = OTLP IDs, missing values stay nil (never coerce to zero).

| Generation field | Copilot `chat` span | opencode `SessionStep.attempt` span |
|---|---|---|
| ID | `sha256("copilot\|" + traceID + "\|" + spanID)` | `sha256("opencode\|" + traceID + "\|" + spanID)` |
| Source | `"copilot"` | `"opencode"` |
| ServiceName | resource `service.name` (`copilot-chat`) | resource `service.name` (`opencode`) |
| Provider | `gen_ai.provider.name` | `gen_ai.provider.name` |
| Model | `gen_ai.response.model`, fallback `gen_ai.request.model` | `gen_ai.request.model` |
| InputTokens | `gen_ai.usage.input_tokens` | `gen_ai.usage.input_tokens` |
| OutputTokens | `gen_ai.usage.output_tokens` | `gen_ai.usage.output_tokens` |
| CacheReadTokens | `gen_ai.usage.cache_read.input_tokens` | `gen_ai.usage.cache_read.input_tokens` |
| CacheCreationTokens | `gen_ai.usage.cache_creation.input_tokens` | `gen_ai.usage.cache_creation.input_tokens` |
| ReasoningTokens | `gen_ai.usage.reasoning.output_tokens`, fallback legacy `gen_ai.usage.reasoning_tokens` | always nil; not reported |
| Cost | Always nil; no attribute exists | `opencode.usage.cost_usd`, except zero from `opencode-go` |
| ConversationID | `gen_ai.conversation.id` | `session.id` |
| AgentName | `gen_ai.agent.name` (absent on top-level chats) | `gen_ai.agent.name` |
| GitRepo | `github.copilot.git.repository` (not observed in capture) | absent |
| GitBranch | `github.copilot.git.branch` | absent |

Filter rules: ingest only spans with `gen_ai.operation.name=chat` (Copilot)
or span name `SessionStep.attempt` with input or output tokens (opencode;
failed attempts without usage are skipped). Everything else (`invoke_agent`,
`execute_tool`, opencode's internal spans, metrics, and non-authoritative
logs) is dropped before normalization. Codex and
Claude Code use the log events described above; Codex spans are ignored.

## Accounting decisions

1. Copilot, Codex, and OpenCode 2.x report the prompt count including cached
   tokens (OpenAI-style); Claude Code reports it without. All are stored as
   reported, and the ingest path does not reconcile them. Every aggregate
   sums `storage.uncachedInputSQL`: Copilot/Codex/OpenCode input minus cache
   tokens (clamped at 0), and Claude Code as stored. Migration 0012 rewrote
   OpenCode 1.x plugin rows, which excluded cache from input and reasoning
   from output, into the inclusive form so their canonical values did not
   change. `InputTokens` is the
   uncached prompt under one convention everywhere, `TotalTokens` no longer
   double-counts Copilot cache, and the cache hit rate
   (`storage.CacheHitRate`) is a single formula
   (`cache_read / (input + cache_read + cache_creation)`) that is exact for
   mixed aggregates too. Single records expose the same value via
   `normalize.Generation.UncachedInput`.
2. Legacy and new reasoning attributes appeared simultaneously with equal
   values in the capture. Prefer `gen_ai.usage.reasoning.output_tokens`,
   fall back to the legacy alias; if both present they are equal, so either
   order is safe.
3. Copilot `cache_creation` is absent for GPT models. Store nil, not 0.
4. Title-generation `chat` spans (`gpt-4o-mini`) are root spans with no
   `invoke_agent` parent. They are real usage, so they are ingested.
5. `copilot_chat.copilot_usage_nano_aiu` is a proprietary usage unit with
   no `Generation` field and is ignored.
6. `github.copilot.git.repository` and `.commit_sha` were not observed
   despite the client documentation. Map them when present, otherwise store nil.
7. Content attributes are present in captured Copilot spans; OpenCode 2.x
   spans carry none, but its log details can contain the prompt. Normalizers
   whitelist attributes; content keys are never read or stored.
8. Copilot uses milliseconds for `copilot_chat.time_to_first_token` and seconds
   for `gen_ai.response.time_to_first_chunk`. Span start/end is the
   only duration source for `Generation`.
9. Copilot, Codex, and OpenCode reasoning are subsets of output. Display
   logic subtracts reported reasoning from their output in every aggregate and
   single-record response, while preserving raw storage. OpenCode 2.x does not
   report reasoning, so its output stays whole and its reasoning bucket is
   empty; totals are still correct. Claude Code remains passthrough because
   its output and reasoning fields are separate buckets.

## Fixture provenance

| Fixture | Source batch |
|---|---|
| `testdata/copilot/traces-chat-simple.json` | title-gen + first main `chat` (gpt-4o-mini root, gpt-5.6-luna) |
| `testdata/copilot/traces-chat-tools.json` | sub-agent `chat` ×2 + `execute_tool read_file` ×4 (Claude spans with legacy + new reasoning attrs) |
| `testdata/copilot/traces-legacy-reasoning.json` | `chat` + `execute_tool` with both reasoning variants and `cache_creation` |
| `testdata/copilot/traces-invoke-agent.json` | `invoke_agent` ×2 + root `chat` + `execute_tool runSubagent` + `github.copilot.git.branch` |
| `testdata/copilot/metrics.json` | one metrics batch (`copilot_chat` histograms/sums) |
| `testdata/copilot/logs.json` | events incl. `gen_ai.client.inference.operation.details` |
| `testdata/opencode/traces-steps.json` + `.pb` | Claude Haiku via OpenRouter: tool call then answer (2 `SessionStep.attempt`, cache read + write), title generation; trimmed to session-step spans; `.pb` is the same payload re-encoded as protobuf |
| `testdata/opencode/traces-nocache.json` | GPT mini via OpenRouter: first attempt with zero cache, follow-up with `cache_read=8192`; trimmed like above |
| `testdata/opencode/traces-reasoning.json` | Claude Haiku `#high` via OpenRouter: one attempt whose output includes 331 reasoning tokens; trimmed like above |
| `testdata/opencode/logs.json` | CLI `cli starting` log record, details redacted |
| `testdata/codex/logs-sse-events.json` | two real terminal response logs, including nonzero cache + reasoning |
| `testdata/codex/logs-other.json` | one `codex.user_prompt` and one `codex.tool_result`, sensitive values redacted |
| `testdata/codex/traces-codex.json` | one token-bearing `handle_responses` and one aggregate `session_task.turn` span |
| `testdata/codex/metrics-codex.json` | one `codex.turn.token_usage` metric |
| `testdata/claude/logs-startup.json` | settings, plugin, and MCP startup events, first `user_prompt`, one Opus `api_request` + `assistant_response` |
| `testdata/claude/logs-at-mention.json` | `at_mention` + `user_prompt`, Haiku `generate_session_title` `api_request` + `assistant_response` |
| `testdata/claude/logs-api-request.json` | Opus `api_request` + `assistant_response` for the at-mention prompt (nonzero cache creation) |
| `testdata/claude/logs-user-prompt.json` | a lone `user_prompt` |
| `testdata/claude/logs-api-request-followup.json` | Opus `api_request` + `assistant_response` for that follow-up prompt |
| `testdata/claude/metrics.json` | one metrics batch (`claude_code.*` token, cost, session, active-time) |

Privacy audit: all fixtures redact content-bearing attributes and span status
messages to `"[REDACTED]"` (`cmd/sanitize`); the `.pb` fixture is a re-marshal
of the sanitized JSON. Decode tests (`internal/ingest/decode_test.go`) assert
both structure and redaction. Raw dumps were not committed.

## Implementation notes

- pdata v1.65.0 API: unmarshalers/marshalers are structs
  (`&ptrace.JSONUnmarshaler{}`, `ptrace.ProtoUnmarshaler{}`) with pointer
  receivers; there are no `New*Unmarshaler()` constructors. pdata's protobuf and JSON
  unmarshalers were sufficient; no fallback to raw
  `go.opentelemetry.io/proto/otlp` needed.
- Helper commands committed: `cmd/inspect` (pretty-print any OTLP file), 
  `cmd/sanitize` (redact content → OTLP/JSON to stdout).
