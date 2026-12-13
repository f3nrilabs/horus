# Horus v2 — Product Requirements & Engineering Contract

Status: approved MVP spec · Nov 2026 · Owner: f3nri

---

## 1. What Horus is

Horus is f3nri's public brand-impersonation monitor: it watches certificate
transparency logs and newly-registered-domain feeds for typosquats,
homoglyphs and lookalikes of a registered brand, verifies every candidate
live (DNS → HTTP → rendered evidence), classifies it against a single
evidence matrix, and pushes alerts with proof.

One-line: **"Horus sees lookalike domains before your customers do."**

## 2. Lessons from v1 (autopsy of /opt/horus, horus.h4x.lat)

| # | v1 flaw | v2 rule |
|---|---|---|
| 1 | No real engine: consumed an external CTI DB, landing ran a *simulated* scan, demo mode generated **fake results** | Every number shown to a user comes from a real scan. No simulated or fabricated findings anywhere, ever. |
| 2 | Heavy stack (FastAPI + PostgreSQL + venv, ~1000 LOC) for a small job; service ended up dead+disabled | One Go static binary + SQLite. systemd. No runtime deps. |
| 3 | Leftover misconfig: nginx `horus` site still proxies to 127.0.0.1:8090, which now belongs to the OAST server | New engine owns port **8095**; old site is decommissioned at deploy time |
| 4 | "Corporate email only" + 30-day trial = friction | Self-serve: email + password, instant. No email gate, no trial theater in MVP |
| 5 | No FP control, no allowlist, opaque scoring | FP control is a first-class feature: allowlists, "benign → never again", thresholds |
| 6 | Lived on h4x.lat, off-brand | f3nri brand: canon colors/fonts/voice, Horus colorway (red/orange/gold) |

## 3. Brand canon (from f3nri brand kit — binding)

- Background Void `#0B0710`, surfaces Obsidian `#16101E`, borders Seam `#2A2135`,
  text Bone `#EDE6F2`, secondary Ash `#9A92AC`, warning Signal `#FF6B8B`.
- **Horus colorway** (accent, used instead of Neon on this product):
  Ember `#FF6A3D` (primary accent), Amber `#FFB25E` (highlight), Gold `#E8A33D` (detail).
  Signal stays for critical findings. All accents must pass WCAG AA on Void.
- Type: Anton (headlines, uppercase), Inter (body), JetBrains Mono
  (wordmark/code/IOC). Wordmark: `horus_` JetBrains Mono ExtraBold, underscore
  in Ember (dark bg).
- Look: dark page, big blurred gradient blocks (red/orange/gold), huge
  uppercase headlines, pill buttons.
- Voice: plain, precise, technical English. No hype, no emoji, no invented
  numbers. Claims are backed by evidence or not made.
- Public-facing files contain **no Turkish**.

## 4. MVP scope (decided with Arda)

Public product, self-serve brand registration. **Domain tracking only.**

IN: brand CRUD, candidate collection (CT + NRD), live verification,
classification with evidence matrix, Telegram + webhook alerts, allowlist /
benign-marking FP control, dashboard UI, IOC export.

OUT (post-MVP): social media impersonation, takedown automation, paid tiers,
email alerts, screenshot pixel-hashing, multi-language UI.

## 5. Architecture

```
VPS (188.245.8.157)
└─ /opt/horus2/            horusd (Go binary) + horus.db (SQLite) + evidence/
     systemd: horus2.service (API on 127.0.0.1:8095) + horus2-scan.timer (CT every 15m)
             horus2-nrd.timer (daily 06:10 UTC)
└─ nginx: horus.f3nri.com (or /products/horus app path) → 127.0.0.1:8095

GitHub (f3nrilabs/horus)  → Actions → build+test → f3nri-deploy → /srv/f3nri/horus/current (static)
```

- Engine: single Go binary `horusd`, pure-Go SQLite (modernc.org/sqlite, no CGO).
- The static marketing site rides the **existing** Actions → f3nri-deploy pipeline.
- The app UI is a buildless static SPA served by nginx; it talks to horusd's
  JSON API on the same origin. No bundler, no node_modules.

## 6. JSON API contract (binding for engine + UI)

Auth: `horus_session` HttpOnly cookie, HMAC-signed, 30-day expiry. All
responses JSON. Errors: `{"error": "message"}` with proper status codes.

| Method/Path | Body / Query | Response |
|---|---|---|
| POST /api/register | {email, password} | {ok:true} — password ≥ 10 chars, bcrypt cost 10 |
| POST /api/login | {email, password} | {ok:true} + session cookie |
| POST /api/logout | — | {ok:true} |
| GET /api/me | — | {email, created_at, brands:[…]} |
| GET /api/brands | — | [{id,name,keywords[],official_domains[],is_active,created_at,stats:{candidates,status_counts}}] |
| POST /api/brands | {name, keywords[], official_domains[]} | {id,…} — max 5 brands/user MVP |
| PATCH /api/brands/:id | {name?, keywords?, official_domains?, is_active?} | {id,…} |
| DELETE /api/brands/:id | — | {ok:true} |
| GET /api/findings | ?brand_id=&status=&page=&per_page= | {total,page,items:[Finding]} |
| GET /api/findings/:id | — | {Finding + evidence:[EvidenceItem] + timeline} |
| POST /api/findings/:id/review | {verdict:"confirmed"\|"benign"} | {ok:true} — benign adds to allowlist (never re-alerted) |
| GET /api/channels | — | [{id,kind,target,created_at,last_test}] |
| POST /api/channels | {kind:"telegram"\|"webhook", target} | {id,…} — telegram target = numeric chat id |
| POST /api/channels/:id/test | — | {ok, detail} |
| DELETE /api/channels/:id | — | {ok:true} |
| GET /api/stats | — | {brands, candidates_24h, confirmed_total, last_scan_at} |
| GET /api/public/stats | — | {monitored_brands, candidates_seen, alerts_sent, last_scan_at} — real counts only, unauthenticated, cacheable 5m |

Finding JSON: `{id, brand_id, domain, status:"new"|"confirmed"|"benign",
score (0-100), score_breakdown:{…}, first_seen, last_seen, dns_resolves,
http_status, title, ip_addresses[], registrar?, tls_issuer?, screenshot_path?}`

EvidenceItem: `{kind:"dns"|"http"|"ct"|"nrd"|"content"|"screenshot"|"whois",
observed_at, summary, detail}`

## 7. Collection & verification pipeline (engine)

1. **Permutation engine** (dnstwist-equivalent, own Go implementation):
   insertion, omission, repetition, transposition, vowel-swap, homoglyph
   (cyrillic/greek), subdomain swap, TLD/bit-squat candidates per brand.
2. **CT watch**: poll `crt.sh/?q=%25brand%25&output=json` every 15 min per
   brand (max 1 req in flight, exponential backoff on 5xx, result cache).
3. **NRD daily**: fetch smet.cz daily file (~300-500k domains, CC-BY-4.0);
   stream-filter through all brand keyword sets (substring + permutation
   match). Must process 500k lines in < 60s, < 200 MB RAM.
4. **Dedupe**: candidates table keyed by (brand_id, domain), first_seen/last_seen.
5. **Verify** (worker pool, ≤ 8 concurrent, ≤ 10 QPS DNS):
   DNS A/AAAA via 1.1.1.1 with QPS cap → HTTP GET (5s timeout, max 3 redirects,
   **SSRF guard: refuse private/loopback/link-local/metadata IPs**, honest UA
   `Horus/2.0 (+https://f3nri.com/products/horus)`, never executes JS,
   never submits forms) → title, status, IP set.
6. **Screenshot**: only for candidates scoring ≥ 50, via Cloudflare URL
   Scanner API (`HORUS_CF_API_TOKEN` + `HORUS_CF_ACCOUNT_ID` env; skip silently
   if unset). Screenshot stored under `evidence/`, path in finding.
7. **Score** (rule-based, deterministic, documented in code):
   permutation type weight + live HTTP weight + brand keyword in title +
   TLD risk list + TLS issuance recency + content similarity (Jaccard over
   word shingles vs. official domain's fetched title/keywords) → 0-100.
   ≥ 70 "high", 40-69 "watch", < 40 "low" (internal; user-facing status is
   new/confirmed/benign).
8. **Alert**: on new candidate with score ≥ 50 → every active channel.
   Telegram: bot token from env `HORUS_TELEGRAM_BOT_TOKEN`, message =
   domain + score + why (top 3 score factors) + evidence links. Webhook:
   POST JSON + HMAC signature header. Rate-limit: max 1 alert per
   domain per 24h (re-alert only on score band change or status change).
9. **Retention**: evidence files 90 days, then deleted; findings kept.
10. **LLM triage** (optional, off by default): if `HORUS_LLM_ENDPOINT` set,
    candidates scoring 40-69 get one cheap flash-model call ("is this page
    impersonating brand X? answer JSON {impersonates, confidence, reason}")
    feeding `content` evidence. Absence of env = feature fully off.

## 8. Safety & legal rules (binding)

Public GET only. No WAF/Cloudflare bypass, no JS rendering in our fetcher,
no form submissions, no credential probing, no port scans, no counter-
measures. Honest UA with contact URL. DNS ≤ 10 QPS. Evidence (screenshots,
HTML hashes) retained 90 days with timestamps. Users get IOC export (CSV/JSON)
for registrar abuse / UDRP filings — Horus itself never files reports or
contacts registrars and hosts. Verification does reach external services:
RDAP, Cloudflare URL Scanner (unlisted scans) and, when enabled, the AI
triage provider (page title + short text excerpt).

## 9. Repo layout (GitHub: f3nrilabs/horus)

```
horus/
├─ engine/            Go module f3nri.com/horus
│  ├─ cmd/horusd/      main: API server + scheduler
│  ├─ internal/collect/   crtsh.go, nrd.go, permute.go
│  ├─ internal/verify/    dns.go, http.go, ssrf.go, urlscanner.go
│  ├─ internal/score/    score.go (deterministic rules)
│  ├─ internal/store/    sqlite schema + queries
│  ├─ internal/alert/    telegram.go, webhook.go
│  ├─ internal/api/      HTTP handlers (section 6 contract)
│  └─ internal/config/   env + defaults
├─ web/               buildless static site (landing + SPA)
│  ├─ index.html      landing (marketing)
│  ├─ app.html        SPA shell
│  └─ assets/{css,js,img}
├─ ops/               systemd units, nginx snippet, horus.example.toml
├─ docs/PRD.md        this file
└─ README.md          brand banner, English, MIT or AGPL?  → AGPL-3.0 (SaaS protection)
```

## 10. Definition of done (MVP)

- [ ] `go vet` + `go test ./...` green on Linux (CI: Actions workflow).
- [ ] Engine boots from a single binary + empty SQLite, serves section-6 API.
- [ ] A brand "f3nri" registered through the API collects ≥ 1 real candidate
      from CT within 30 minutes; NRD pass completes < 60s for the daily file.
- [ ] FP control: marking a finding benign suppresses it forever.
- [ ] Telegram alert arrives with domain, score, reason and evidence link.
- [ ] Landing + dashboard deployed through the existing f3nri pipeline; site
      contains no fake data and no Turkish.
- [ ] Old horus.h4x.lat nginx site decommissioned (its 8090 proxy is a live
      misconfig pointing at OAST).
