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
    // Retired 2026-11-28: the hero no longer carries a live-telemetry panel.
  }

  initMenu();
  initPublicStats();
})();
