# horusd — the Horus engine

Horus is f3nri's public brand-impersonation monitor. `horusd` is its engine: a
single static Go binary that watches certificate-transparency logs and the
newly-registered-domains feed for lookalikes of registered brands, verifies
every candidate live (DNS → HTTP → rendered evidence), scores it against one
evidence matrix, and pushes alerts with proof.

This directory is the Go module `f3nri.com/horus`. The binding contract is
`docs/PRD.md` (architecture, API, pipeline, scoring, safety rules).

## Build

Go 1.22+, no CGO required. Only two external modules are allowed:
`modernc.org/sqlite` (pure-Go SQLite) and `golang.org/x/crypto` (bcrypt only).

```sh
cd engine
go build ./cmd/horusd           # produces ./horusd
go vet ./...
go test ./...
```

The binary runs with zero external services: `migrate` creates the schema, and
`serve` works on an empty database. Brands are created only through the API;
nothing is seeded or fabricated on boot.

## Run

```sh
horusd migrate                          # create the SQLite schema
horusd serve                            # API on 127.0.0.1:8095 + scheduler
horusd scan --once                      # one full pipeline pass, then exit
horusd scan -kind ct                    # one CT-only pass (handy for testing)
```

`serve` runs two schedules in-process: a certificate-transparency poll every
15 minutes (immediately on boot, then every `HORUS_CT_INTERVAL`), and a daily
newly-registered-domains pass at `HORUS_NRD_TIME` (default `06:10` UTC) using
`time.Timer` with a recomputed next-run time so missed ticks self-correct.
`scan --once` is the systemd-timer / cron alternative.

## Environment variables

All configuration is environment-based. Every value has a safe default.

| Variable | Default | Meaning |
|---|---|---|
| `HORUS_DB_PATH` | `horus.db` | SQLite database file path. |
| `HORUS_LISTEN` | `127.0.0.1:8095` | HTTP listen address (`host:port`). |
| `HORUS_SESSION_SECRET` | *(random)* | HMAC key for session cookies. If unset, a random key is generated at boot and sessions do not survive restart. Set a fixed ≥32-char value in production. |
| `HORUS_COOKIE_SECURE` | `false` | Add the `Secure` attribute to the session cookie. Set `true` behind TLS. |
| `HORUS_EVIDENCE_DIR` | `evidence` | Directory for screenshots and other evidence files. |
| `HORUS_DNS_SERVER` | `1.1.1.1:53` | Resolver used for verification lookups (plain DNS, no DoH). |
| `HORUS_DNS_QPS` | `10` | Verification DNS queries-per-second cap (1–10). |
| `HORUS_VERIFY_WORKERS` | `8` | Verification worker-pool size (1–8). |
| `HORUS_HTTP_TIMEOUT` | `5s` | Verification HTTP GET timeout. |
| `HORUS_MAX_VERIFY_PER_RUN` | `0` | Cap on candidates verified per scan (`0` = unlimited). |
| `HORUS_CT_INTERVAL` | `15m` | Certificate-transparency poll interval. |
| `HORUS_NRD_TIME` | `06:10` | Daily NRD run time (`HH:MM`, UTC). |
| `HORUS_NRD_URL` | `https://smet.cz/nrd/data/today.txt` | Newly-registered-domains daily list URL. |
| `HORUS_TELEGRAM_BOT_TOKEN` | *(unset)* | Enables Telegram alerting when set. |
| `HORUS_WEBHOOK_SECRET` | *(unset)* | HMAC key for the webhook `X-Horus-Signature` header. |
| `HORUS_LLM_ENDPOINT` | *(unset)* | OpenAI-compatible chat-completions URL. When unset, LLM triage is fully off. |
| `HORUS_LLM_MODEL` | `gpt-4o-mini` | Model used by LLM triage. |
| `HORUS_LLM_API_KEY` | *(unset)* | Bearer token for the LLM endpoint. |
| `HORUS_CF_API_TOKEN` | *(unset)* | Cloudflare URL Scanner token (screenshots). |
| `HORUS_CF_ACCOUNT_ID` | *(unset)* | Cloudflare account id (screenshots). Both CF vars must be set to enable screenshots; otherwise they are skipped silently. |
| `HORUS_ALERT_MIN_SCORE` | `50` | Minimum score to trigger an alert. |
| `HORUS_REGISTRATION_OPEN` | `true` | Set `false` to close public signups (`POST /api/register` → 403). |

## Data sources

- **Certificate transparency** — `crt.sh` `?q=%25brand%25&output=json`, polled
  per brand keyword with a per-`(brand, hour)` result cache and exponential
  backoff on 5xx (max 1 request in flight).
- **Newly-registered domains** — `smet.cz` daily list (CC BY 4.0; credit
  smet.cz in any product UI/README). Streamed line-by-line through every
  brand's keyword/permutation set with `bufio.Scanner` (enlarged buffer),
  processing hundreds of thousands of lines in bounded memory.

## Design notes & deliberate choices

- **No fabricated data.** The permutation engine (insertion, omission,
  repetition, transposition, vowel-swap, homoglyph, subdomain, TLD, bitsquat)
  is a *match filter and classifier*, never a candidate source on its own. A
  domain becomes a finding only when it is actually observed in the CT log or
  the NRD feed. This is the core v1 lesson.
- **CSRF token omitted by design.** The API is JSON-only and the session cookie
  is `SameSite=Strict` + `HttpOnly`, so a CSRF token would be dead weight (see
  `internal/api/auth.go`).
- **TLS issuance recency** is read from the live HTTPS certificate's
  `NotBefore` during verification (rather than parsing crt.sh's `not_before`).
- **Alert rate limit** (1 alert per domain per 24h, re-alert only on band or
  status change) is tracked in the `candidates` table (`last_alerted_at`,
  `last_alert_band`) — the PRD schema has no separate alerts table.
- **LLM triage** lives in `internal/score/llm.go` (a small addition to the §9
  layout) and only runs for the 40–69 "watch" band, and only when
  `HORUS_LLM_ENDPOINT` is set.

## Tests

```
internal/collect/permute_test.go   table-driven permutation + classifier tests
internal/collect/nrd_test.go       1000-domain fixture with planted typosquats
internal/verify/ssrf_test.go       RFC1918/loopback/link-local/ULA/metadata + redirect hop
internal/score/score_test.go       table-driven scoring with breakdown assertions
internal/api/auth_test.go          session sign/verify/tamper/expiry
internal/api/handlers_test.go      httptest register→login→brand CRUD→review→allowlist
```

## Known TODOs

- Screenshot pixel-hashing and HTML-hash retention are out of scope (post-MVP).
- The whois evidence kind is reserved but not populated in MVP.
- No IOC export endpoint yet (CSV/JSON export is listed as IN for the UI).
