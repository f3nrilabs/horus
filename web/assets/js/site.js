/* Horus public landing — mobile menu controls & optional live telemetry */
(function () {
  'use strict';

  function initMenu() {
    var menu = document.querySelector('.menu');
    if (!menu) return;

    var summary = menu.querySelector('summary');
    function syncExpanded() {
      if (summary) {
        summary.setAttribute('aria-expanded', menu.hasAttribute('open') ? 'true' : 'false');
      }
    }

    syncExpanded();
    menu.addEventListener('toggle', syncExpanded);

    menu.addEventListener('click', function (event) {
      if (event.target.closest('a')) {
        menu.removeAttribute('open');
      }
    });

    document.addEventListener('click', function (event) {
      if (menu.hasAttribute('open') && !menu.contains(event.target)) {
        menu.removeAttribute('open');
      }
    });

    document.addEventListener('keydown', function (event) {
      if (event.key === 'Escape' && menu.hasAttribute('open')) {
        menu.removeAttribute('open');
        if (summary) summary.focus();
      }
    });
  }

  function parseUtcDate(value) {
    if (!value) return null;
    var s = String(value).trim();
    if (!s) return null;
    if (/^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2}(\.\d+)?)?$/.test(s)) {
      s = s.replace(' ', 'T') + 'Z';
    }
    var d = new Date(s);
    return isNaN(d.getTime()) ? null : d;
  }

  function formatUtcTimestamp(value) {
    var d = parseUtcDate(value);
    if (!d) return 'No scans yet';
    try {
      var fmt = new Intl.DateTimeFormat('en-GB', {
        day: '2-digit',
        month: 'short',
        year: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
        timeZone: 'UTC'
      });
      return fmt.format(d) + ' UTC';
    } catch (_err) {
      return d.toISOString().slice(0, 16).replace('T', ' ') + ' UTC';
    }
  }

  function initPublicStats() {
    var root = document.querySelector('[data-public-stats]');
    if (!root || typeof window.fetch !== 'function') return;

    var brandsEl = root.querySelector('[data-stat="monitored_brands"]');
    var candidatesEl = root.querySelector('[data-stat="candidates_seen"]');
    var alertsEl = root.querySelector('[data-stat="alerts_sent"]');
    var lastScanEl = root.querySelector('[data-stat="last_scan_at"]');
    if (!brandsEl || !candidatesEl || !alertsEl || !lastScanEl) return;

    var numFmt = new Intl.NumberFormat('en-US');

    fetch('/api/public/stats', {
      method: 'GET',
      cache: 'default',
      headers: { Accept: 'application/json' }
    })
      .then(function (res) {
        if (!res.ok) return null;
        var ct = res.headers.get('content-type') || '';
        if (ct.indexOf('application/json') === -1) return null;
        return res.json();
      })
      .then(function (data) {
        if (!data || typeof data !== 'object') return;
        if (
          typeof data.monitored_brands !== 'number' ||
          typeof data.candidates_seen !== 'number' ||
          typeof data.alerts_sent !== 'number' ||
          !isFinite(data.monitored_brands) ||
          !isFinite(data.candidates_seen) ||
          !isFinite(data.alerts_sent)
        ) {
          return;
        }

        brandsEl.textContent = numFmt.format(data.monitored_brands);
        candidatesEl.textContent = numFmt.format(data.candidates_seen);
        alertsEl.textContent = numFmt.format(data.alerts_sent);
        lastScanEl.textContent = formatUtcTimestamp(data.last_scan_at);
        root.hidden = false;
      })
      .catch(function () {
        // Keep telemetry hidden when horusd is not serving /api/public/stats.
      });
  }

  initMenu();
  initPublicStats();
})();
