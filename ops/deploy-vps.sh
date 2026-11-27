#!/usr/bin/env bash
# horus v2 — one-time VPS install (run as root on 188.245.8.157).
# Idempotent: safe to re-run; only creates what is missing.
#
# Expects, before this runs:
#   /opt/horus2/src/          engine source tree (tar from the local repo)
#   /etc/horus2/horus.env     env file incl. HORUS_TELEGRAM_BOT_TOKEN (exists)
#   /root/horus-ops/          this ops bundle: horus2.service, nginx conf, web site tarball
#
# Never prints secrets. All state under /var/lib/horus2 (owned by horus).
set -euo pipefail

FAIL() { echo "horus-deploy: $*" >&2; exit 2; }

# 0. system user + directories
id horus &>/dev/null || useradd --system --home-dir /var/lib/horus2 --shell /usr/sbin/nologin horus
install -d -o horus -g horus -m 755 /var/lib/horus2 /var/lib/horus2/evidence
install -d -o root -g root -m 755 /opt/horus2 /opt/horus2/bin

# 1. env file: readable by the horus user, still root-owned
[[ -f /etc/horus2/horus.env ]] || FAIL "missing /etc/horus2/horus.env"
chown root:horus /etc/horus2/horus.env
chmod 640 /etc/horus2/horus.env

# 1b. secrets: replace dev placeholders with real random values (once)
if grep -q "horus-dev-placeholder" /etc/horus2/horus.env; then
  SESSION=$(openssl rand -hex 32)
  WEBHOOK=$(openssl rand -hex 32)
  sed -i "s|^HORUS_SESSION_SECRET=.*|HORUS_SESSION_SECRET='${SESSION}'|" /etc/horus2/horus.env
  if grep -q "^HORUS_WEBHOOK_SECRET=" /etc/horus2/horus.env; then
    sed -i "s|^HORUS_WEBHOOK_SECRET=.*|HORUS_WEBHOOK_SECRET='${WEBHOOK}'|" /etc/horus2/horus.env
  else
    echo "HORUS_WEBHOOK_SECRET='${WEBHOOK}'" >> /etc/horus2/horus.env
  fi
  echo "session + webhook secrets generated (values not shown)"
fi
# 1c. behind TLS -> always set the Secure cookie flag
if ! grep -q "^HORUS_COOKIE_SECURE=" /etc/horus2/horus.env; then
  echo "HORUS_COOKIE_SECURE='true'" >> /etc/horus2/horus.env
else
  sed -i "s|^HORUS_COOKIE_SECURE=.*|HORUS_COOKIE_SECURE='true'|" /etc/horus2/horus.env
fi

# 2. build the engine (source expected at /opt/horus2/src)
[[ -d /opt/horus2/src ]] || FAIL "missing engine source at /opt/horus2/src (upload it first)"
command -v go >/dev/null || FAIL "go toolchain not found on this VPS"
cd /opt/horus2/src
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /tmp/horusd-build ./cmd/horusd \
  || FAIL "go build failed"
install -o root -g root -m 755 /tmp/horusd-build /opt/horus2/bin/horusd
rm -f /tmp/horusd-build
echo "engine built: $(/opt/horus2/bin/horusd --help 2>&1 | head -1 || true)"

# 3. schema + systemd
sudo -u horus env $(grep -v '^#' /etc/horus2/horus.env | tr -d "'" | xargs) \
  /opt/horus2/bin/horusd migrate || FAIL "migrate failed (check env vars)"
install -m 644 /root/horus-ops/horus2.service /etc/systemd/system/horus2.service
systemctl daemon-reload
systemctl enable horus2 >/dev/null 2>&1 || true
systemctl restart horus2
sleep 2
systemctl is-active horus2 || { journalctl -u horus2 -n 20 --no-pager; FAIL "horus2 not active"; }

# 4. engine sanity (local only)
curl -fsS -m 5 http://127.0.0.1:8095/api/public/stats >/dev/null \
  || FAIL "engine not answering on 127.0.0.1:8095"
echo "engine answering: 127.0.0.1:8095/api/public/stats"

# 5. nginx site
# 5a. first remove the temporary alias that f3nri-ops added to f3nri.conf
#     (conflicting server_name would silently shadow our dedicated vhost)
if grep -q "horus.f3nri.com" /etc/nginx/sites-enabled/f3nri.conf; then
  cp /etc/nginx/sites-enabled/f3nri.conf "/root/f3nri.conf.bak-before-horus-$(date -u +%Y%m%d-%H%M%S)"
  sed -i 's/\bhorus\.f3nri\.com\b//g; s/  \+/ /g' /etc/nginx/sites-enabled/f3nri.conf
  nginx -t 2>/dev/null || { cp "$(ls -t /root/f3nri.conf.bak-before-horus-* | head -1)" /etc/nginx/sites-enabled/f3nri.conf; FAIL "could not clean f3nri.conf alias"; }
  echo "temporary alias removed from f3nri.conf"
fi
install -m 644 /root/horus-ops/nginx-horus-f3nri.conf /etc/nginx/sites-available/horus2.conf
ln -sfn /etc/nginx/sites-available/horus2.conf /etc/nginx/sites-enabled/horus2.conf
nginx -t || FAIL "nginx config invalid"
systemctl reload nginx
# 5b. after reload, horus.f3nri.com must answer as its own vhost (via Cloudflare)
sleep 1
CODE=$(curl -s -o /dev/null -w '%{http_code}' -m 10 https://horus.f3nri.com/ || true)
echo "https://horus.f3nri.com -> HTTP ${CODE} (200 expected once the site tarball is deployed)"

# 6. static site via the standard f3nri-deploy pipeline
install -d -o deploy -g deploy -m 755 /srv/f3nri/horus/releases
if [[ -f /root/horus-ops/web.tar.gz ]]; then
  sudo -u deploy env SSH_ORIGINAL_COMMAND="deploy horus manual-$(date -u +%Y%m%d%H%M)" \
    /usr/local/bin/f3nri-deploy < /root/horus-ops/web.tar.gz
else
  echo "no web.tar.gz — site will be deployed via GitHub Actions"
fi

echo
echo "== install complete =="
echo "engine:  systemctl status horus2"
echo "api:     http://127.0.0.1:8095/api/public/stats"
echo "site:    https://horus.f3nri.com (needs the Cloudflare DNS record: CNAME horus -> f3nri.com, proxied)"
