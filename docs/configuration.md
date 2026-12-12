# Configuration and deployment

Command-line flags override environment variables. Environment variables
override defaults.

## Options

| Flag | Environment variable | Default | Purpose |
|---|---|---|---|
| `--http` | `AI_USAGE_HTTP_ADDR` | `127.0.0.1:8080` | Dashboard and JSON API address; an empty value disables it |
| `--otlp-http` | `AI_USAGE_OTLP_HTTP_ADDR` | disabled | OTLP/HTTP address |
| `--otlp-grpc` | `AI_USAGE_OTLP_GRPC_ADDR` | disabled | OTLP/gRPC address |
| `--data-dir` | `AI_USAGE_DATA_DIR` | OS user-data directory plus `ai-usage` | Data directory |
| `--database` | `AI_USAGE_DATABASE` | `<data-dir>/usage.db` | SQLite path |
| `--pricing-file` | `AI_USAGE_PRICING_FILE` | bundled prices only | Additional manual model-price file |
| `--log-level` | `AI_USAGE_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error` |
| `--dashboard-user` | `AI_USAGE_DASHBOARD_USER` | unset | Dashboard username |
| `--dashboard-password` | `AI_USAGE_DASHBOARD_PASSWORD` | unset | Dashboard password |
| `--session-secret` | `AI_USAGE_SESSION_SECRET` | random per process | Dashboard session signing secret; keeps logins valid across restarts (see [Sessions](#sessions)) |
| `--session-ttl` | `AI_USAGE_SESSION_TTL` | `7d` | How long a dashboard login stays valid without use, such as `12h` or `30d` |
| `--otlp-token` | `AI_USAGE_OTLP_TOKEN` | unset | Bearer token imported once as the `default` OTLP token (see [OTLP tokens](#otlp-tokens)) |
| `--backup-s3-bucket` | `AI_USAGE_BACKUP_S3_BUCKET` | disabled | Backup bucket |
| `--backup-s3-region` | `AI_USAGE_BACKUP_S3_REGION` | required with backups | S3 region; use `auto` for R2 |
| `--backup-s3-prefix` | `AI_USAGE_BACKUP_S3_PREFIX` | required with backups | Dedicated object prefix ending in `/` |
| `--backup-s3-endpoint` | `AI_USAGE_BACKUP_S3_ENDPOINT` | AWS S3 | S3-compatible endpoint |
| `--backup-s3-access-key-id` | `AI_USAGE_BACKUP_S3_ACCESS_KEY_ID` | unset | Backup access key ID |
| `--backup-s3-secret-access-key` | `AI_USAGE_BACKUP_S3_SECRET_ACCESS_KEY` | unset | Backup secret access key |
| `--backup-s3-session-token` | `AI_USAGE_BACKUP_S3_SESSION_TOKEN` | unset | Optional backup session token |

Passing an empty listener value disables that listener. For example,
`--http ""` runs without the dashboard and API.

## Local listeners

This command starts the dashboard and OTLP/HTTP on loopback:

```sh
ai-usage --otlp-http 127.0.0.1:4318
```

To receive OTLP/gRPC instead, or alongside HTTP, add:

```sh
ai-usage --otlp-http 127.0.0.1:4318 --otlp-grpc 127.0.0.1:4317
```

The dashboard is available at `http://127.0.0.1:8080`. Each client's exact
endpoint is documented in [client setup](client-setup.md).

## Authentication

An unauthenticated dashboard may bind only to loopback addresses. Startup
fails if `--http` uses `:8080`, `0.0.0.0`, a public IP, or a hostname without
dashboard credentials. OTLP listeners are protected by [OTLP tokens](#otlp-tokens)
instead.

Without dashboard authentication, dashboard pages and JSON API requests must
use `localhost` or a loopback IP address as their host. Other hostnames are
rejected to protect against DNS rebinding. Read-only requests to `/health`,
`/ready` and static assets remain public on any host. Enable dashboard
authentication when accessing it through a custom hostname or reverse proxy.

Dashboard authentication requires both values:

```sh
export AI_USAGE_DASHBOARD_USER=admin
export AI_USAGE_DASHBOARD_PASSWORD='a-long-random-password'
```

Generate credentials with a password manager or a command such as
`openssl rand -hex 32`. Keep them outside the repository and command history.

### Sessions

The dashboard uses an HMAC-signed, `HttpOnly`, `Secure` session cookie that
expires after seven days without use by default. Unless configured, its signing secret is
generated at startup, so restarting the process logs every user out.

To keep logins valid across restarts, set a persistent secret of at least 32
characters:

```sh
export AI_USAGE_SESSION_SECRET="$(openssl rand -hex 32)"  # store it, e.g. in .env
```

The cookie signing key is derived from this secret together with the
dashboard username and password, so changing either credential still logs
everyone out. To revoke all sessions without changing the credentials, change
the secret and restart. Treat the secret like the password: anyone who knows
it, the username and the password can forge a session. Prefer the environment
variable over `--session-secret`, which is visible in the process list.

`AI_USAGE_SESSION_TTL` (or `--session-ttl`) sets how long a login stays valid
without use, from `1m` to `365d`. It accepts Go durations such as `90m` or
`12h`, or whole days such as `30d`. Every authenticated request slides the
expiry forward, so a browser in active use stays signed in; the cookie is
re-signed at most once per hour (or per tenth of the TTL, if shorter). Only
valid, unexpired cookies are refreshed, sign-in and sign-out pages never
refresh one, and lowering the TTL shortens existing cookies on their next
request. Both options require dashboard authentication.

Signing out only clears the cookie in that browser; it does not revoke the
cookie on the server. A copied cookie stays valid until it goes unused for the
TTL, and with a persistent secret that includes across restarts. Because use
keeps extending it, a stolen cookie that is used regularly does not expire on
its own. Keep the TTL short, and change the secret (or the credentials) and
restart to end every session.

### OTLP tokens

OTLP clients authenticate over HTTP and gRPC with a bearer token
(`Authorization: Bearer <token>`). Create tokens on the dashboard's **OTLP tokens**
page (`/settings/tokens`). A new token is shown once and cannot be retrieved later;
only its SHA-256 hash is stored.
These tokens authenticate ingestion only; the dashboard and JSON API use the
dashboard login session when dashboard authentication is enabled.

Each token has a name and an optional group, for example `private / machine1`,
`private / machine2` and `work / laptop`. Names and groups accept up to 64
Unicode characters. Stored usage is attributed to the
token that sent it, so the dashboard, breakdowns and JSON API can be filtered
by group (`group=private`) or by a single token (`token=<id>`). Usage received
without a token is available as `token=none`.
Select **Ungrouped tokens only** or use `ungrouped=true` to filter usage from
tokens without a group. This excludes usage received without a token and
combines with the other filters.

Tokens can be renamed, moved to another group, regenerated or revoked.
Regenerating issues a new secret for the same token: the old secret stops
working immediately, and the token keeps its name, group and usage history.
On a revoked token the same action (**Reactivate**) makes it active again with
a new secret. A revoked token stops authenticating immediately, but keeps its
name and group so past usage stays attributed.

When a token is required:

- A non-loopback OTLP listener always requires a valid token. Until the first
  token exists it rejects every export, and startup logs a warning.
- A loopback OTLP listener accepts unauthenticated exports until the first
  token is created. After that, it requires a token as well, even if every
  token is later revoked.

`--otlp-token` / `AI_USAGE_OTLP_TOKEN` is optional. When set, the value is
imported at startup as an OTLP token named `default` in group `default`, unless
it is already known (including as a revoked or regenerated token, so either
change sticks).
If it is the first token, all previously stored usage is attributed to it. It
is then managed on the OTLP tokens page like any other token.

Client-specific header configuration is included in each section of
[client setup](client-setup.md).

`GET /health` and `GET /ready` remain public for probes. All other dashboard
and API routes require a login when dashboard authentication is enabled.

## Dashboard preferences

Appearance, breakdown order and visibility, the dashboard's calendar or
rolling periods, and client setup receiver options are saved in SQLite and
shared across devices. Pages are rendered with the current preferences
embedded, so they paint correctly without an extra request or a
browser-local cache. Changes apply immediately, are saved in the
background, and reach other open tabs of the same browser; other devices pick
them up on their next page load. Settings require a dashboard login when
authentication is enabled. The login page does not load saved settings.

## Remote deployment

Run the service behind an HTTPS reverse proxy. The binary serves plain HTTP
and trusts the proxy to terminate TLS.

A minimal process configuration is:

```sh
export AI_USAGE_HTTP_ADDR=:8080
export AI_USAGE_OTLP_HTTP_ADDR=:4318
export AI_USAGE_DASHBOARD_USER=admin
export AI_USAGE_DASHBOARD_PASSWORD='a-long-random-password'
exec ./ai-usage
```

The login limiter allows three failed attempts per client IP in 15 minutes and
100 failed attempts globally in the same window. It attributes a request to
the rightmost `X-Forwarded-For` entry, which is safe only behind a proxy that
appends the observed peer address. Caddy and nginx do this by default. Do not
expose the dashboard port directly to untrusted clients, because a direct
client controls that header.

The included Compose example expects:

- a pre-existing external network named `proxy`;
- a reverse proxy on that network;
- a writable `./data` directory;
- dashboard credentials in `.env`. Create OTLP tokens on the OTLP tokens page
  after the first login, or set `AI_USAGE_OTLP_TOKEN` to import one.

The container runs with a read-only root filesystem. It writes the database,
backup state, and temporary backup files below `/data`.
The image runs as UID and GID `65532`, so prepare a bind mount with
`mkdir -p data && sudo chown 65532:65532 data` unless your container runtime
maps ownership for you.

## PWA

Open the dashboard over HTTPS in a Browser on Android or iOS and select **Add to home
screen**, then **Install**. The installed app is named **AI Usage**.

Most Browsers permit installation from localhost for
development; other hosts require HTTPS.

## Cost estimation

The first batch of usage starts a background OpenRouter catalog fetch. The
catalog is cached in SQLite and reused after restarts. Usage normally triggers
a refresh after 24 hours. A request with input and output counts and no
matching catalog or manual price can trigger an earlier refresh. The worker
waits at least five minutes between attempts. Each successful refresh checks
unpriced requests and remembers which models are still missing. Further use
of those models cannot trigger another early refresh until the process
restarts. A different new model can still trigger a refresh.

A refresh failure does not reject telemetry. The last successful catalog
remains usable. If an early refresh fails, the worker retries once after five
minutes, even without new usage. Without a cached catalog, the worker keeps
retrying every five minutes while paid requests are pending.

Cost selection follows this order:

1. A cost reported by the client, including an explicit zero. Zero from Claude
   Code, and from OpenCode Go (`opencode-go`), is treated as unreported.
2. Zero for a trimmed, case-insensitive model name ending in `free`.
3. A matching OpenRouter price.
4. A matching manual price.
5. Unknown cost.

Paid estimates require input and output counts. Missing optional token buckets
count as zero. Calculations can include input, output, reasoning, cache read,
cache write, and fixed per-request rates. Missing cache rates use the normal
input rate. Conditional rates use the full prompt count and request timestamp
in UTC.

Matching uses exact OpenRouter IDs, unique bare IDs, and explicit aliases for
known client model names. Estimates cover reported token use and request
charges. They cannot include image, search, audio, or other billable units that
the client does not report, and they may differ from provider invoices or
subscription charges.

The rate snapshot used for a request is retained. A later catalog refresh does
not reprice saved estimates. Later telemetry can fill missing token fields with
the saved rates, and a later client-reported cost replaces an estimate.

After each successful catalog fetch, the worker retries previously unpriced
requests, including those that triggered an early refresh. These estimates use
the newly available rates, which may differ from rates at the time of use.

### Manual prices

Bundled fallback prices are in
[`internal/pricing/manual-prices.json`](../internal/pricing/manual-prices.json).
Changing that file requires rebuilding the binary. To supplement or replace an
entry at runtime, pass `--pricing-file /path/to/prices.json` or set
`AI_USAGE_PRICING_FILE`, then restart the process.

```json
{
  "models": {
    "mai-code-1.1-flash": {
      "inputPerMillion": 0.20,
      "outputPerMillion": 1.20,
      "cacheReadPerMillion": 0.02,
      "updatedAt": "2026-09-21",
      "sourceURL": "https://docs.github.com/en/copilot/reference/copilot-billing/models-and-pricing"
    }
  }
}
```

Rates are USD per million tokens. Each entry requires `inputPerMillion`,
`outputPerMillion`, and an `updatedAt` date in `YYYY-MM-DD` form. Optional
`cacheReadPerMillion` and `cacheWritePerMillion` default to the input rate;
`reasoningPerMillion` defaults to the output rate. Explicit zero values are
valid. `sourceURL` is an optional maintenance reference.

Configured entries replace bundled entries with the same exact, trimmed model
ID. They apply only when OpenRouter does not match the model. Invalid files stop
startup instead of being ignored.

When bundled or configured rates change, the next pricing run with a fresh
catalog retries unpriced history using the new rates. A catalog fetched within
the last 24 hours can be reused for this check. Existing estimates keep their
saved rates.

## Backups

Backups are disabled unless `AI_USAGE_BACKUP_S3_BUCKET` or its flag is set.
Backups run daily at the time of the first backup; the **Settings** page
changes that time and starts a backup on demand. See [backups and restore](backups.md) for Cloudflare R2
setup, retention, monitoring, and recovery.
