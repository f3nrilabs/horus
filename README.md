# horus_

**Horus sees lookalike domains before your customers do.**

Horus is a brand-impersonation monitor by [f3nri](https://f3nri.com):
it watches certificate transparency logs and newly-registered-domain
feeds for typosquats, homoglyphs and lookalikes of your brand,
verifies every candidate live (DNS → HTTP → rendered evidence),
classifies it against a single deterministic evidence matrix, and
pushes alerts with proof — to Telegram or a webhook you own.

- Product: <https://horus.f3nri.com>
- Platform: <https://f3nri.com> — `research · tools · intel`
- License: AGPL-3.0 (see `LICENSE`)

## Why another brand monitor

The market splits in two: enterprise DRP platforms that start around
$20,000/year behind a sales call, and open-source parts — dnstwist,
phishing_catcher, openSquat — that are research PoCs, not running
products. Horus turns the ideas those tools proved into one
production-grade, self-hostable monitor that a two-person team can run
for near-zero cost.

Every number Horus shows you comes from a real scan. There is no demo
mode, no simulated output, no fabricated findings — anywhere, ever.

## How it works

```
watch            certificate transparency (crt.sh polling) +
                 newly registered domains (daily NRD feed, ~400k/day)
   ↓
verify           DNS resolve → HTTP fetch (SSRF-guarded, no JS,
                 honest user agent) → screenshot via Cloudflare
                 URL Scanner for high-scoring candidates
   ↓
classify         deterministic 0-100 score with a full breakdown:
                 permutation type, keyword hits, TLD risk, TLS
                 issuance recency, content similarity, live signals
   ↓
alert            Telegram or signed webhook — domain, score, the top
                 reasons, and an evidence link. One alert per domain
                 per 24h; re-alert only when the score band changes.
```

False positives are a first-class concern: mark a finding benign and
it is allowlisted per brand, never re-alerted. Evidence (screenshots,
HTTP metadata, IOC export) is retained for 90 days.

## What it is not

- Not an enterprise DRP suite: no takedown team, no dark-web monitoring,
  no social-media impersonation detection (yet).
- Not a black box: the score is a documented rule set you can read,
  not an opaque model.
- Not a surveillance tool: it fetches public pages with an honest
  user agent, executes no JavaScript, submits no forms, and never
  contacts the sites it finds.

## Running it

The engine is one static Go binary with SQLite — no runtime
dependencies, no external database.

```
engine/
  cmd/horusd            serve (API + scheduler) | scan --once | migrate
  internal/…            collect, verify, score, store, alert, api
web/                    buildless landing + dashboard SPA
ops/                    nginx site config + systemd unit
docs/PRD.md             the product contract
```

Build and run:

```
cd engine
CGO_ENABLED=0 go build -o horusd ./cmd/horusd
./horusd migrate && ./horusd serve        # binds 127.0.0.1:8095
```

All configuration is environment variables (`engine/README.md` lists
every one and its default). Secrets — the Telegram bot token, the
session secret — live in one env file; they are never committed,
logged, or printed.

### Self-hosting

Horus is AGPL-3.0: you can run it for yourself or your company, and if
you run a modified version as a public service, you share your
changes. Single VPS, ~40 MB RSS, one systemd unit.

## Source of truth

This repository follows the f3nri brand canon (colors, typography,
voice) — the `f3nrilabs/brand` repository is the source of truth for
all of it.

---

an f3nri product · research · tools · intel
