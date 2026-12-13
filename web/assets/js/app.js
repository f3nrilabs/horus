/* Horus dashboard — vanilla JS, no bundler, no framework.
   API contract: docs/PRD.md section 6. Session is an HttpOnly cookie. */

(function () {
  'use strict';

  var API_BASE = '/api';
  var MAX_BRANDS = 5;
  var DEFAULT_PER_PAGE = 25;
  var PER_PAGE_OPTIONS = [10, 25, 50, 100];
  var STATUSES = ['new', 'confirmed', 'benign'];
  var EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/;
  var KEYWORD_RE = /^[a-z0-9](?:[a-z0-9.-]{0,61}[a-z0-9])?$/;
  var BRAND_NAME_RE = /^[A-Za-z0-9 ._-]+$/;
  var TELEGRAM_RE = /^-?\d+$/;
  var MAX_KEYWORDS = 20;
  var MAX_DOMAINS = 10;

  var NF = new Intl.NumberFormat('en-GB');
  var DATE_FMT = new Intl.DateTimeFormat('en-GB', {
    day: '2-digit', month: 'short', year: 'numeric',
    hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'UTC'
  });
  var SHORT_FMT = new Intl.DateTimeFormat('en-GB', {
    day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit',
    hour12: false, timeZone: 'UTC'
  });

  var state = {
    ready: false,
    me: null,
    bootError: null,
    authNotice: null,
    pendingHash: null,
    brands: null,
    viewParams: null,
    overviewQueue: 'all',
    renderToken: 0,
    lastRouteKey: null,
    lastHash: null
  };

  var els = {};
  var dialogSeq = 0;

  /* ------------------------------------------------------------------ */
  /* Utilities                                                          */
  /* ------------------------------------------------------------------ */

  function esc(value) {
    return String(value == null ? '' : value).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function enc(value) {
    return encodeURIComponent(String(value == null ? '' : value));
  }

  function safeDecode(value) {
    try { return decodeURIComponent(value); } catch (e) { return value; }
  }

  function icon(name, cls) {
    return '<svg class="' + (cls || 'icon') + '" viewBox="0 0 24 24" aria-hidden="true"><use href="#' + name + '"/></svg>';
  }

  function numOrDash(value) {
    if (value === null || value === undefined || value === '') return '&mdash;';
    var n = typeof value === 'number' ? value : Number(value);
    if (Number.isFinite(n)) return NF.format(n);
    return esc(value);
  }

  function toDate(value) {
    if (value === null || value === undefined || value === '') return null;
    if (typeof value === 'number') {
      var ms = value < 1e12 ? value * 1000 : value;
      var nd = new Date(ms);
      return isNaN(nd.getTime()) ? null : nd;
    }
    var s = String(value).trim();
    if (/^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2}(\.\d+)?)?$/.test(s)) {
      s = s.replace(' ', 'T') + 'Z';
    }
    var d = new Date(s);
    return isNaN(d.getTime()) ? null : d;
  }

  function fmtDate(value) {
    var d = toDate(value);
    if (!d) return '\u2014';
    return DATE_FMT.format(d) + ' UTC';
  }

  function fmtShort(value) {
    var d = toDate(value);
    if (!d) return '\u2014';
    return SHORT_FMT.format(d);
  }

  function isoAttr(value) {
    var d = toDate(value);
    return d ? d.toISOString() : '';
  }

  function humanize(key) {
    return String(key == null ? '' : key)
      .replace(/[_-]+/g, ' ')
      .replace(/\s+/g, ' ')
      .trim()
      .replace(/^./, function (c) { return c.toUpperCase(); });
  }

  function clampScore(value) {
    var n = Number(value);
    if (!Number.isFinite(n)) return 0;
    return Math.max(0, Math.min(100, Math.round(n)));
  }

  function detailText(value) {
    if (value === null || value === undefined || value === '') return '';
    if (typeof value === 'string') return value;
    if (typeof value === 'number' || typeof value === 'boolean') return String(value);
    try { return JSON.stringify(value, null, 2); } catch (e) { return String(value); }
  }

  function shortDetail(value, max) {
    var text = detailText(value).replace(/\s+/g, ' ').trim();
    var limit = max || 180;
    return text.length > limit ? text.slice(0, limit - 1) + '\u2026' : text;
  }

  function boolText(value) {
    if (value === true) return 'yes';
    if (value === false) return 'no';
    if (value === null || value === undefined || value === '') return '\u2014';
    return String(value);
  }

  function countFor(counts, key) {
    if (!counts) return null;
    if (Array.isArray(counts)) {
      var row = counts.find(function (item) {
        return item && String(item.status || item.key || item.name || '').toLowerCase() === key;
      });
      if (!row) return null;
      var v = row.count !== undefined ? row.count : (row.value !== undefined ? row.value : row.total);
      return v === null || v === undefined || !Number.isFinite(Number(v)) ? null : Number(v);
    }
    if (typeof counts === 'object') {
      var candidates = [counts[key], counts[key.toUpperCase()], counts[humanize(key).replace(/ /g, '')]];
      for (var i = 0; i < candidates.length; i++) {
        if (candidates[i] !== undefined && candidates[i] !== null) {
          var n = Number(candidates[i]);
          if (Number.isFinite(n)) return n;
        }
      }
    }
    return null;
  }

  function statusPill(status) {
    var s = String(status == null ? '' : status).toLowerCase();
    var cls = s === 'new' ? 'pill-new'
      : s === 'confirmed' ? 'pill-confirmed'
        : s === 'benign' ? 'pill-benign' : 'pill-neutral';
    return '<span class="pill ' + cls + '">' + esc(s || 'unknown') + '</span>';
  }

  function activePill(value) {
    if (value === true) return '<span class="pill pill-active">active</span>';
    if (value === false) return '<span class="pill pill-paused">paused</span>';
    return '<span class="pill pill-neutral">&mdash;</span>';
  }

  function pageHead(kicker, title, subHtml, actionsHtml) {
    var actions = actionsHtml || '';
    return '<div class="page-head"><div>' +
      (kicker ? '<p class="kicker">' + esc(kicker) + '</p>' : '') +
      '<h1>' + esc(title) + '</h1>' +
      (subHtml ? '<p class="page-sub">' + subHtml + '</p>' : '') +
      '</div>' +
      (actions ? '<div class="page-head-actions">' + actions + '</div>' : '') +
      '</div>';
  }

  function stateCard(opts) {
    var compact = opts.compact ? ' state-card-compact' : '';
    return '<div class="state-card' + compact + '">' +
      '<span class="state-icon">' + icon(opts.icon || 'i-eye') + '</span>' +
      '<h2>' + esc(opts.title) + '</h2>' +
      '<p>' + (opts.messageHtml || esc(opts.message || '')) + '</p>' +
      (opts.actions ? '<div class="state-actions">' + opts.actions + '</div>' : '') +
      '</div>';
  }

  function banner(kind, messageHtml, actionHtml) {
    return '<div class="banner banner-' + kind + '" role="' + (kind === 'error' ? 'alert' : 'status') + '">' +
      icon(kind === 'error' ? 'i-alert' : 'i-clock') +
      '<span>' + messageHtml + '</span>' +
      (actionHtml ? '<span class="banner-actions">' + actionHtml + '</span>' : '') +
      '</div>';
  }

  function errorStateHTML(err, opts) {
    var options = opts || {};
    var status = err && err.status;
    var unreachable = status === 0;
    var title = unreachable ? 'Cannot reach the API'
      : status === 404 ? 'Not found'
        : status === 403 ? 'Access denied'
          : 'Could not load this view';
    var message = unreachable
      ? 'The dashboard could not reach the Horus engine. The app and the API must share an origin, served through the engine or nginx. If you opened app.html directly from disk, serve the web folder over HTTP instead.'
      : (err && err.message) || 'The request failed.';
    var actions = '';
    if (options.back) {
      actions += '<a class="btn btn-ghost" href="' + esc(options.back) + '">' + esc(options.backLabel || 'Go back') + '</a>';
    }
    actions += '<button class="btn btn-primary" type="button" data-action="retry-route">' + icon('i-refresh') + 'Try again</button>';
    return stateCard({
      icon: unreachable ? 'i-database' : 'i-alert',
      title: title,
      message: message,
      actions: actions
    });
  }

  /* ------------------------------------------------------------------ */
  /* Routing                                                            */
  /* ------------------------------------------------------------------ */

  function parseRoute() {
    var raw = location.hash.replace(/^#/, '') || '/overview';
    var q = raw.indexOf('?');
    var path = q === -1 ? raw : raw.slice(0, q);
    var params = new URLSearchParams(q === -1 ? '' : raw.slice(q + 1));
    var parts = path.split('/').filter(Boolean);
    if (!parts.length || parts[0] === 'overview') return { name: 'overview', params: params };
    if (parts[0] === 'login') return { name: 'login', params: params };
    if (parts[0] === 'register') return { name: 'register', params: params };
    if (parts[0] === 'findings') {
      return {
        name: parts[1] ? 'finding' : 'findings',
        id: parts[1] ? safeDecode(parts[1]) : null,
        params: params
      };
    }
    if (parts[0] === 'brands') {
      return {
        name: parts[1] ? 'brand' : 'brands',
        id: parts[1] ? safeDecode(parts[1]) : null,
        params: params
      };
    }
    if (parts[0] === 'channels') return { name: 'channels', params: params };
    return { name: 'unknown', params: params };
  }

  function isProtectedHash(hash) {
    return /^#\/(overview|findings|brands|channels)(\/|\?|$)/.test(String(hash || ''));
  }

  function go(hash) {
    if (location.hash === hash) route();
    else location.hash = hash;
  }

  function replaceHash(hash) {
    history.replaceState(null, '', hash);
    route();
  }

  function buildFindingsHash(opts) {
    var o = opts || {};
    var p = new URLSearchParams();
    if (o.brand) p.set('brand', String(o.brand));
    if (o.status) p.set('status', String(o.status));
    if (o.page && Number(o.page) !== 1) p.set('page', String(o.page));
    if (o.perPage && Number(o.perPage) !== DEFAULT_PER_PAGE) p.set('per_page', String(o.perPage));
    if (o.sort && o.sort !== 'first_seen') p.set('sort', String(o.sort));
    if (o.order && o.order !== 'desc') p.set('order', String(o.order));
    var qs = p.toString();
    return '#/findings' + (qs ? '?' + qs : '');
  }

  function readFindingsParams(params) {
    var brand = params.get('brand') || '';
    var rawStatus = String(params.get('status') || '').toLowerCase();
    var status = STATUSES.indexOf(rawStatus) !== -1 ? rawStatus : '';
    var page = parseInt(params.get('page'), 10);
    if (!Number.isFinite(page) || page < 1) page = 1;
    var perPage = parseInt(params.get('per_page'), 10);
    if (PER_PAGE_OPTIONS.indexOf(perPage) === -1) perPage = DEFAULT_PER_PAGE;
    var sort = params.get('sort') === 'score' ? 'score' : 'first_seen';
    var order = params.get('order') === 'asc' ? 'asc' : 'desc';
    return { brand: brand, status: status, page: page, perPage: perPage, sort: sort, order: order };
  }

  /* ------------------------------------------------------------------ */
  /* API                                                                */
  /* ------------------------------------------------------------------ */

  function ApiError(message, status, data) {
    this.name = 'ApiError';
    this.message = message;
    this.status = status;
    this.data = data;
  }
  ApiError.prototype = Object.create(Error.prototype);
  ApiError.prototype.constructor = ApiError;

  function httpMessage(status) {
    var map = {
      400: 'The request was rejected.',
      401: 'Authentication required.',
      403: 'You do not have access to this resource.',
      404: 'The requested resource was not found.',
      409: 'That conflicts with an existing record.',
      429: 'Too many requests. Try again shortly.',
      500: 'The engine hit an internal error.',
      502: 'The engine returned a bad gateway response.',
      503: 'The engine is unavailable.'
    };
    return map[status] || ('Request failed (' + status + ').');
  }

  async function api(path, options) {
    var opts = options || {};
    var method = opts.method || 'GET';
    var controller = new AbortController();
    var timer = setTimeout(function () { controller.abort(); }, 15000);
    var res;
    try {
      res = await fetch(API_BASE + path, {
        method: method,
        credentials: 'same-origin',
        headers: opts.body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
        body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
        cache: 'no-store',
        signal: controller.signal
      });
    } catch (err) {
      clearTimeout(timer);
      if (err && err.name === 'AbortError') {
        throw new ApiError('The API did not respond within 15 seconds.', 0);
      }
      throw new ApiError('Cannot reach the API. Check that the Horus engine is running and served on this origin.', 0);
    }
    clearTimeout(timer);

    var text = '';
    try { text = await res.text(); } catch (err) { text = ''; }
    var data = null;
    if (text) {
      try { data = JSON.parse(text); } catch (err) { data = null; }
    }

    if (!res.ok) {
      var message = data && typeof data.error === 'string' && data.error.trim()
        ? data.error
        : httpMessage(res.status);
      if (res.status === 401 && state.me) handleSessionLost();
      throw new ApiError(message, res.status, data);
    }

    if (data === null) {
      if (!text || !text.trim()) return {};
      throw new ApiError('The API returned a non-JSON response. The dashboard may be served without the engine.', res.status);
    }
    return data;
  }

  async function fetchFindingsPage(filters) {
    var base = new URLSearchParams();
    if (filters.brand) base.set('brand_id', String(filters.brand));
    if (filters.status) base.set('status', String(filters.status));
    base.set('page', String(filters.page || 1));
    base.set('per_page', String(filters.perPage || DEFAULT_PER_PAGE));

    var withSort = new URLSearchParams(base);
    withSort.set('sort', filters.sort || 'first_seen');
    withSort.set('order', filters.order || 'desc');

    try {
      return await api('/findings?' + withSort.toString());
    } catch (err) {
      // Very old engines rejected sort/order before the parameters were final.
      // New engines sort server-side; this retry only prevents a dead table.
      if (err && err.status === 400) {
        return api('/findings?' + base.toString());
      }
      throw err;
    }
  }

  async function loadBrands(force) {
    if (!force && Array.isArray(state.brands)) return state.brands;
    var data = await api('/brands');
    state.brands = Array.isArray(data) ? data : [];
    return state.brands;
  }

  function brandMap() {
    var map = new Map();
    if (state.me && Array.isArray(state.me.brands)) {
      state.me.brands.forEach(function (b) {
        if (b && b.id !== undefined && b.id !== null) map.set(String(b.id), b);
      });
    }
    if (Array.isArray(state.brands)) {
      state.brands.forEach(function (b) {
        if (b && b.id !== undefined && b.id !== null) map.set(String(b.id), b);
      });
    }
    return map;
  }

  function handleSessionLost() {
    state.pendingHash = isProtectedHash(location.hash) ? location.hash : null;
    state.me = null;
    state.brands = null;
    state.authNotice = 'Your session expired. Sign in again.';
    state.renderToken += 1;
    closeAllModals();
    document.body.classList.remove('nav-open');
    els.navBackdrop.hidden = true;
    els.navToggle.setAttribute('aria-expanded', 'false');
    if (location.hash !== '#/login') location.hash = '#/login';
    else route();
  }

  /* ------------------------------------------------------------------ */
  /* Chrome                                                             */
  /* ------------------------------------------------------------------ */

  var NAV_META = {
    overview: { title: 'Overview', crumb: 'Horus', nav: 'overview' },
    findings: { title: 'Findings', crumb: 'Horus', nav: 'findings' },
    finding: { title: 'Finding detail', crumb: 'Findings', nav: 'findings' },
    brands: { title: 'Brands', crumb: 'Horus', nav: 'brands' },
    brand: { title: 'Brand detail', crumb: 'Brands', nav: 'brands' },
    channels: { title: 'Channels', crumb: 'Horus', nav: 'channels' },
    login: { title: 'Sign in', crumb: 'Account', nav: null },
    register: { title: 'Create account', crumb: 'Account', nav: null }
  };

  function setChrome(routeName) {
    var meta = NAV_META[routeName] || NAV_META.overview;
    document.title = meta.title + ' \u2014 Horus';
    if (els.pageTitle) els.pageTitle.textContent = meta.title;
    if (els.crumb) els.crumb.textContent = meta.crumb;
    document.querySelectorAll('.nav-link[data-nav]').forEach(function (link) {
      if (meta.nav && link.getAttribute('data-nav') === meta.nav) link.setAttribute('aria-current', 'page');
      else link.removeAttribute('aria-current');
    });
  }

  function announce(text) {
    if (els.announcer) els.announcer.textContent = text;
  }

  function applyMe() {
    if (!els.accountEmail) return;
    var email = state.me && state.me.email ? state.me.email : '\u2014';
    els.accountEmail.textContent = email;
    els.accountEmail.title = email;
    if (els.accountPlan) {
      var plan = state.me && state.me.plan ? String(state.me.plan).toLowerCase() : '';
      if (plan) {
        els.accountPlan.textContent = plan;
        els.accountPlan.dataset.plan = plan;
        els.accountPlan.hidden = false;
      } else {
        els.accountPlan.hidden = true;
      }
    }
  }

  function openNav() {
    if (window.innerWidth > 1100) return;
    document.body.classList.add('nav-open');
    els.navBackdrop.hidden = false;
    els.navToggle.setAttribute('aria-expanded', 'true');
    if (els.navClose) els.navClose.focus();
  }

  function closeNav(refocus) {
    document.body.classList.remove('nav-open');
    els.navBackdrop.hidden = true;
    els.navToggle.setAttribute('aria-expanded', 'false');
    if (refocus) els.navToggle.focus();
  }

  /* ------------------------------------------------------------------ */
  /* Loading states                                                     */
  /* ------------------------------------------------------------------ */

  function skeletonLine(width, cls) {
    return '<span class="skeleton ' + (cls || 'sk-line') + '" style="width:' + width + ';display:block"></span>';
  }

  function skeletonTable(rows, cols) {
    var r = rows || 5;
    var c = cols || 6;
    var body = '';
    for (var i = 0; i < r; i++) {
      body += '<tr class="sk-row">';
      for (var j = 0; j < c; j++) {
        body += '<td>' + skeletonLine(j === 0 ? '70%' : (j === 3 ? '60px' : '50%')) + '</td>';
      }
      body += '</tr>';
    }
    return '<div class="table-wrap"><div class="table-scroll"><table class="data-table"><tbody>' + body + '</tbody></table></div></div>';
  }

  function skeletonHead(kicker, title) {
    return '<div class="page-head"><div>' +
      '<p class="kicker">' + esc(kicker) + '</p>' +
      '<h1>' + esc(title) + '</h1>' +
      '<div style="margin-top:9px;max-width:420px">' + skeletonLine('92%', 'sk-line-sm') + '</div>' +
      '</div></div>';
  }

  function renderSkeleton(routeName) {
    var html = '';
    if (routeName === 'overview') {
      html = skeletonHead('MONITOR / OVERVIEW', 'Overview') +
        '<div class="stat-grid">' +
        [0, 1, 2, 3].map(function () {
          return '<div class="stat-card"><div class="stat-top"><span class="stat-label">Loading</span></div>' +
            '<div style="margin-top:15px">' + skeletonLine('45%', 'sk-line') + '</div>' +
            '<div style="margin-top:12px">' + skeletonLine('70%', 'sk-line-sm') + '</div></div>';
        }).join('') +
        '</div>' +
        '<div class="panel"><div class="panel-head">' + skeletonLine('130px', 'sk-line') + '</div>' +
        '<div class="panel-body panel-body-flush">' + skeletonTable(5, 8) + '</div></div>';
    } else if (routeName === 'findings') {
      html = skeletonHead('MONITOR / FINDINGS', 'Findings') +
        '<div class="toolbar">' +
        [210, 140, 140, 110].map(function (w) {
          return '<span class="skeleton" style="height:36px;width:' + w + 'px;border-radius:6px"></span>';
        }).join('') +
        '</div>' + skeletonTable(7, 8);
    } else if (routeName === 'finding') {
      html = '<div class="page-head"><div style="width:100%;max-width:560px">' +
        skeletonLine('120px', 'sk-line-sm') +
        '<div style="margin-top:14px">' + skeletonLine('75%', 'sk-line') + '</div>' +
        '<div style="margin-top:16px">' + skeletonLine('55%', 'sk-line-sm') + '</div>' +
        '</div></div>' +
        '<div class="detail-grid">' +
        '<div class="panel"><div class="panel-head">' + skeletonLine('90px') + '</div><div class="panel-body">' + skeletonLine('100%') + '<div style="margin-top:18px">' + skeletonLine('80%') + '</div></div></div>' +
        '<div class="panel"><div class="panel-head">' + skeletonLine('110px') + '</div><div class="panel-body">' + skeletonLine('100%') + '<div style="margin-top:14px">' + skeletonLine('88%') + '</div><div style="margin-top:14px">' + skeletonLine('94%') + '</div></div></div>' +
        '</div>';
    } else if (routeName === 'brands') {
      html = skeletonHead('MONITOR / BRANDS', 'Brands') +
        '<div class="brand-grid">' +
        [0, 1].map(function () {
          return '<div class="brand-card"><div class="brand-card-head"><div style="width:60%">' + skeletonLine('80%') + '<div style="margin-top:8px">' + skeletonLine('45%', 'sk-line-sm') + '</div></div></div>' +
            '<div style="margin-top:16px">' + skeletonLine('90%', 'sk-line-sm') + '</div>' +
            '<div style="margin-top:10px">' + skeletonLine('70%', 'sk-line-sm') + '</div></div>';
        }).join('') + '</div>';
    } else if (routeName === 'brand') {
      html = skeletonHead('MONITOR / BRANDS', 'Brand') +
        '<div class="brand-meta-grid">' +
        [0, 1].map(function () {
          return '<div class="panel"><div class="panel-head">' + skeletonLine('100px') + '</div><div class="panel-body">' + skeletonLine('85%') + '<div style="margin-top:12px">' + skeletonLine('65%') + '</div></div></div>';
        }).join('') + '</div>' + skeletonTable(5, 7);
    } else if (routeName === 'channels') {
      html = skeletonHead('MONITOR / CHANNELS', 'Channels') +
        '<div class="channel-list">' +
        [0, 1].map(function () {
          return '<div class="channel-card"><span class="skeleton" style="width:36px;height:36px;border-radius:9px"></span><div>' +
            skeletonLine('120px') + '<div style="margin-top:8px">' + skeletonLine('180px', 'sk-line-sm') + '</div></div></div>';
        }).join('') + '</div>';
    } else {
      html = '<div class="boot"><span class="spinner" aria-hidden="true"></span><p class="boot-status">Loading</p></div>';
    }
    els.view.setAttribute('aria-busy', 'true');
    els.view.innerHTML = html;
  }

  /* ------------------------------------------------------------------ */
  /* Boot + route                                                       */
  /* ------------------------------------------------------------------ */

  async function boot() {
    bindGlobal();
    try {
      state.me = await api('/me');
    } catch (err) {
      state.me = null;
      if (err && err.status !== 401) {
        if (err.status === 404 || /non-JSON response/i.test(err.message || '')) {
          state.bootError = 'The API was not found at /api. Serve app.html through the Horus engine, or configure the reverse proxy to route /api to it.';
        } else {
          state.bootError = err.message;
        }
      }
    }
    state.ready = true;
    applyMe();
    if (!location.hash) {
      history.replaceState(null, '', state.me ? '#/overview' : '#/login');
    }
    route();
  }

  async function route() {
    if (!state.ready) return;

    var r = parseRoute();
    var key = r.name + ':' + (r.id || '');
    var shouldFocus = key !== state.lastRouteKey;
    var hashChanged = state.lastHash !== location.hash;
    state.lastRouteKey = key;
    state.lastHash = location.hash;
    var token = ++state.renderToken;

    if (!state.me) {
      if (r.name === 'register') {
        setChrome('register');
        renderAuth('register');
      } else {
        if (isProtectedHash(location.hash) || r.name === 'unknown') {
          state.pendingHash = isProtectedHash(location.hash) ? location.hash : null;
        }
        setChrome('login');
        renderAuth('login');
      }
      els.view.setAttribute('aria-busy', 'false');
      if (hashChanged) window.scrollTo(0, 0);
      if (shouldFocus) {
        els.view.focus({ preventScroll: true });
        announce(r.name === 'register' ? 'Create account' : 'Sign in');
      }
      return;
    }

    if (r.name === 'login' || r.name === 'register') {
      replaceHash('#/overview');
      return;
    }

    if (r.name === 'unknown') {
      replaceHash('#/overview');
      return;
    }

    document.body.dataset.mode = 'app';
    closeNav(false);

    var meta = NAV_META[r.name] || NAV_META.overview;
    setChrome(r.name);
    renderSkeleton(r.name);

    try {
      if (r.name === 'overview') {
        await loadOverview(token);
      } else if (r.name === 'findings') {
        await loadFindingsView(token, r.params);
      } else if (r.name === 'finding') {
        await loadFindingView(token, r.id);
      } else if (r.name === 'brands') {
        await loadBrandsView(token);
      } else if (r.name === 'brand') {
        await loadBrandView(token, r.id, r.params);
      } else if (r.name === 'channels') {
        await loadChannelsView(token);
      }
    } catch (err) {
      if (token !== state.renderToken) return;
      if (err && err.status === 401) return;
      els.view.innerHTML = pageHead(meta.crumb, meta.title, '') + errorStateHTML(err);
    }

    if (token !== state.renderToken) return;
    els.view.setAttribute('aria-busy', 'false');
    if (hashChanged) window.scrollTo(0, 0);
    if (shouldFocus) {
      els.view.focus({ preventScroll: true });
      announce(meta.title);
    }
  }

  /* ------------------------------------------------------------------ */
  /* Auth                                                               */
  /* ------------------------------------------------------------------ */

  function renderAuth(mode) {
    document.body.dataset.mode = 'auth';
    var isRegister = mode === 'register';
    var notices = '';
    if (state.bootError) {
      notices += banner('warn',
        '<strong>The dashboard is not connected.</strong> ' + esc(state.bootError),
        '<button class="text-btn" type="button" data-action="retry-boot">Retry</button>');
    }
    if (state.authNotice) {
      notices += banner('warn', esc(state.authNotice), '');
    }

    var header = '<header class="auth-header">' +
      '<div class="auth-bar">' +
      '<a class="brand" href="index.html" aria-label="Horus home">' +
      '<svg class="brand-eye" viewBox="0 0 128 128" aria-hidden="true"><use href="#i-eye"/></svg>' +
      '<span class="wordmark">horus<span class="wordmark-u">_</span></span></a>' +
      '<nav class="auth-bar-nav" aria-label="Horus navigation">' +
      '<a class="auth-nav-cta" href="index.html">Product site</a>' +
      '</nav>' +
      '</div>' +
      '</header>';

    var aside = '<aside class="auth-media" aria-label="About Horus">' +
      '<img class="auth-media-bg" src="assets/img/horus-1920.webp" alt="" width="1920" height="1080" decoding="async">' +
      '<div class="auth-media-top">' +
      '<span class="auth-pill">Brand Impersonation Monitor</span>' +
      '</div>' +
      '<div class="auth-copy">' +
      '<h2 class="auth-headline">Watch the lookalikes.<br>Keep the proof.</h2>' +
      '<p>Certificate transparency polling every 15 minutes, daily new-domain filtering, live DNS/HTTP/RDAP verification, and deterministic triage scoring.</p>' +
      '</div>' +
      '<div class="auth-foot">' +
      '<a href="https://f3nri.com" rel="noopener">an f3nri product</a>' +
      '<span class="auth-foot-meta">CT logs · NRD · Live verification</span>' +
      '</div>' +
      '</aside>';

    var form = '<form id="auth-form" novalidate>' +
      '<div class="field">' +
      '<label class="label" for="auth-email">Email</label>' +
      '<input class="input" id="auth-email" name="email" type="email" autocomplete="email" inputmode="email" spellcheck="false" placeholder="you@company.com" required>' +
      '</div>' +
      '<div class="field">' +
      '<label class="label" for="auth-password">Password</label>' +
      '<div class="input-wrap">' +
      '<input class="input" id="auth-password" name="password" type="password" autocomplete="' + (isRegister ? 'new-password' : 'current-password') + '" minlength="10" required' + (isRegister ? ' aria-describedby="auth-password-hint"' : '') + '>' +
      '<button class="input-toggle" type="button" data-action="toggle-password" aria-label="Show password" aria-pressed="false">Show</button>' +
      '</div>' +
      (isRegister ? '<p class="hint" id="auth-password-hint">At least 10 characters.</p>' : '') +
      '</div>' +
      (isRegister ? '<div class="field">' +
        '<label class="label" for="auth-confirm">Confirm password</label>' +
        '<div class="input-wrap">' +
        '<input class="input" id="auth-confirm" name="confirm" type="password" autocomplete="new-password" minlength="10" required>' +
        '<button class="input-toggle" type="button" data-action="toggle-password" aria-label="Show password confirmation" aria-pressed="false">Show</button>' +
        '</div>' +
        '</div>' : '') +
      '<div class="form-error" id="auth-error" role="alert" hidden></div>' +
      '<button class="btn btn-primary btn-block auth-submit" type="submit" id="auth-submit">' + (isRegister ? 'Create account' : 'Sign in') + '</button>' +
      '</form>';

    var card = '<section class="auth-card" aria-labelledby="auth-heading">' +
      notices +
      '<nav class="auth-tabs" aria-label="Account mode">' +
      '<a class="auth-tab' + (!isRegister ? ' active' : '') + '" href="#/login"' + (!isRegister ? ' aria-current="page"' : '') + '>Sign in</a>' +
      '<a class="auth-tab' + (isRegister ? ' active' : '') + '" href="#/register"' + (isRegister ? ' aria-current="page"' : '') + '>Create account</a>' +
      '</nav>' +
      '<h1 id="auth-heading">' + (isRegister ? 'Create your account' : 'Sign in to Horus') + '</h1>' +
      '<p class="auth-sub">' + (isRegister
        ? 'Monitor up to five brands with CT and new-domain watches.'
        : 'Enter your workspace email and password.') + '</p>' +
      form +
      '<p class="auth-legal">Free during beta · zero analytics · <a href="index.html">Back to horus</a></p>' +
      '</section>';

    els.view.innerHTML = '<div class="auth">' + header + '<div class="auth-shell">' + aside + card + '</div></div>';

    var authForm = document.getElementById('auth-form');
    authForm.addEventListener('submit', function (event) {
      handleAuthSubmit(event, isRegister);
    });
  }

  function setFieldError(input, message) {
    if (!input) return;
    var field = input.closest('.field');
    if (!field) return;
    var el = field.querySelector('.field-error');
    if (!el) {
      el = document.createElement('p');
      el.className = 'field-error';
      el.id = 'field-error-' + (++dialogSeq);
      field.appendChild(el);
    }
    el.textContent = message;
    input.setAttribute('aria-invalid', 'true');
    var described = input.getAttribute('aria-describedby') || '';
    if (described.split(/\s+/).indexOf(el.id) === -1) {
      input.setAttribute('aria-describedby', (described ? described + ' ' : '') + el.id);
    }
  }

  function clearFieldError(input) {
    if (!input) return;
    input.removeAttribute('aria-invalid');
    var field = input.closest('.field');
    var el = field && field.querySelector('.field-error');
    if (el) {
      var described = input.getAttribute('aria-describedby');
      if (described) {
        var remaining = described.split(/\s+/).filter(function (part) {
          return part && part !== el.id;
        }).join(' ');
        if (remaining) input.setAttribute('aria-describedby', remaining);
        else input.removeAttribute('aria-describedby');
      }
      el.remove();
    }
  }

  function clearFormErrors(form) {
    if (!form) return;
    form.querySelectorAll('[aria-invalid="true"]').forEach(clearFieldError);
  }

  function showFormError(id, message) {
    var el = document.getElementById(id);
    if (!el) return;
    el.innerHTML = icon('i-alert') + '<span>' + esc(message) + '</span>';
    el.hidden = false;
  }

  function hideFormError(id) {
    var el = document.getElementById(id);
    if (!el) return;
    el.hidden = true;
    el.textContent = '';
  }

  async function handleAuthSubmit(event, isRegister) {
    event.preventDefault();
    var form = event.currentTarget;
    clearFormErrors(form);
    hideFormError('auth-error');

    var emailInput = form.elements.email;
    var passwordInput = form.elements.password;
    var confirmInput = form.elements.confirm;
    var firstInvalid = null;

    var email = emailInput.value.trim();
    if (!EMAIL_RE.test(email) || email.length > 254) {
      setFieldError(emailInput, 'Enter a valid email address (254 characters or fewer).');
      firstInvalid = firstInvalid || emailInput;
    }
    if (Array.from(passwordInput.value).length < 10) {
      setFieldError(passwordInput, 'Password must be at least 10 characters.');
      firstInvalid = firstInvalid || passwordInput;
    }
    if (isRegister && confirmInput && confirmInput.value !== passwordInput.value) {
      setFieldError(confirmInput, 'The passwords do not match.');
      firstInvalid = firstInvalid || confirmInput;
    }
    if (firstInvalid) {
      firstInvalid.focus();
      return;
    }

    var submit = document.getElementById('auth-submit');
    var original = submit.innerHTML;
    submit.disabled = true;
    submit.classList.add('is-loading');
    submit.innerHTML = '<span class="spinner" aria-hidden="true"></span>' + (isRegister ? 'Creating account' : 'Signing in');

    var registered = false;
    try {
      if (isRegister) {
        await api('/register', { method: 'POST', body: { email: email, password: passwordInput.value } });
        registered = true;
        try {
          state.me = await api('/me');
        } catch (meErr) {
          if (!meErr || meErr.status !== 401) throw meErr;
          await api('/login', { method: 'POST', body: { email: email, password: passwordInput.value } });
          state.me = await api('/me');
        }
      } else {
        await api('/login', { method: 'POST', body: { email: email, password: passwordInput.value } });
        state.me = await api('/me');
      }
      state.bootError = null;
      state.authNotice = null;
      applyMe();
      toast(isRegister ? 'Account created. Signed in.' : 'Signed in.', 'success');
      var target = state.pendingHash && isProtectedHash(state.pendingHash) ? state.pendingHash : '#/overview';
      state.pendingHash = null;
      go(target);
    } catch (err) {
      var message = err && err.message ? err.message : 'Sign-in failed.';
      if (err && err.status === 401) message = 'Email or password is incorrect.';
      if (registered) message = 'Account created, but sign-in failed. ' + message;
      showFormError('auth-error', message);
      if (submit.isConnected) {
        submit.disabled = false;
        submit.classList.remove('is-loading');
        submit.innerHTML = original;
      }
    }
  }

  /* ------------------------------------------------------------------ */
  /* Findings table                                                     */
  /* ------------------------------------------------------------------ */

  function scoreCell(score) {
    var n = Number(score);
    var has = Number.isFinite(n);
    if (!has) {
      return '<div class="score-cell">' +
        '<span class="score-num is-empty">\u2014</span>' +
        '<span class="score-track" aria-hidden="true"><span style="width:0"></span></span>' +
        '</div>';
    }
    var clamped = clampScore(n);
    return '<div class="score-cell">' +
      '<span class="score-num">' + clamped + '</span>' +
      '<span class="score-track" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="' + clamped + '" aria-label="Score ' + clamped + ' of 100">' +
      '<span style="width:' + clamped + '%"></span></span>' +
      '</div>';
  }

  function signalsCell(f, maxTags) {
    var tags = [];
    var bd = f && f.score_breakdown && typeof f.score_breakdown === 'object' ? f.score_breakdown : {};
    var httpStatus = Number(f && f.http_status);
    var hasHttp = Number.isFinite(httpStatus) && httpStatus > 0;
    if (hasHttp) {
      tags.push('<span class="sig-tag sig-http">HTTP ' + httpStatus + '</span>');
    } else if (f && f.dns_resolves === true) {
      tags.push('<span class="sig-tag sig-dns">DNS</span>');
    }
    if ((f && f.has_login_form === true) || bd.has_login_form === true) {
      tags.push('<span class="sig-tag sig-signal" title="Password login form detected">Login</span>');
    }
    if ((f && f.hotlinks_official === true) || bd.hotlinks_official === true) {
      tags.push('<span class="sig-tag sig-signal" title="Hotlinks assets from official brand domain">Hotlink</span>');
    }
    var hasMX = (f && Array.isArray(f.mx_hosts) && f.mx_hosts.length > 0) || bd.has_mx === true;
    if (hasMX) {
      tags.push('<span class="sig-tag sig-mx" title="Mail server (MX) active">MX</span>');
    }
    if ((f && f.is_parked === true) || bd.is_parked === true) {
      tags.push('<span class="sig-tag sig-muted" title="Parked registrar page markers">Parked</span>');
    }
    if (f && f.screenshot_path) {
      tags.push('<span class="sig-tag sig-shot" title="Screenshot captured" aria-label="Screenshot captured">' + icon('i-camera', 'icon icon-12') + '</span>');
    }
    if (!tags.length) return '<span class="muted">&mdash;</span>';
    if (maxTags && tags.length > maxTags) {
      var extra = tags.length - maxTags;
      tags = tags.slice(0, maxTags);
      tags.push('<span class="sig-tag sig-muted" title="' + extra + ' more signals">+' + extra + '</span>');
    }
    return '<div class="signal-list">' + tags.join('') + '</div>';
  }

  function findingsTableHTML(data, opts) {
    var options = opts || {};
    var items = data && Array.isArray(data.items) ? data.items : [];
    var brands = brandMap();
    var sortKey = options.sort || 'first_seen';
    var sortOrder = options.order || 'desc';

    var sortable = options.sortable !== false;
    function sortHeader(key, label) {
      if (!sortable) return '<th scope="col">' + esc(label) + '</th>';
      var active = sortKey === key;
      var ariaSort = active ? (sortOrder === 'asc' ? 'ascending' : 'descending') : 'none';
      var arrow = active ? (sortOrder === 'asc' ? '\u2191' : '\u2193') : '\u2193';
      return '<th scope="col" aria-sort="' + ariaSort + '">' +
        '<button class="th-sort" type="button" data-action="sort" data-key="' + key + '" aria-label="Sort by ' + esc(label) + '">' +
        esc(label) + ' <span class="sort-ind' + (active ? '' : ' is-hidden') + '" aria-hidden="true">' + arrow + '</span>' +
        '</button></th>';
    }

    var hideBrand = !!(options.hideBrand || options.compact);
    var compact = !!options.compact;
    var rows = items.map(function (f) {
      var domain = f && f.domain ? String(f.domain) : 'Unknown domain';
      var href = '#/findings/' + enc(f && f.id);
      var brand = f && f.brand_id !== undefined && f.brand_id !== null ? brands.get(String(f.brand_id)) : null;
      var brandLabel = brand && brand.name ? brand.name : '\u2014';
      var titleText = f && f.title ? String(f.title).trim() : '';
      var date = f && f.first_seen ? f.first_seen : null;
      var fullDate = fmtDate(date);
      var shortDate = fmtShort(date);
      var iso = isoAttr(date);
      var domainHtml = '<a href="' + esc(href) + '" title="' + esc(domain) + '">' + esc(domain) + '</a>' +
        (!compact && titleText ? '<div class="domain-title" title="' + esc(titleText) + '">' + esc(titleText) + '</div>' : '');
      var rowArrow = '<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m9 6 6 6-6 6"/></svg>';
      return '<tr data-href="' + esc(href) + '">' +
        '<td class="td-domain" data-label="Domain">' + domainHtml + '</td>' +
        (hideBrand ? '' : '<td class="td-brand" data-label="Brand">' + esc(brandLabel) + '</td>') +
        '<td class="td-signals" data-label="Signals">' + signalsCell(f, compact ? 2 : 0) + '</td>' +
        '<td data-label="Status">' + statusPill(f && f.status) + '</td>' +
        '<td data-label="Score">' + scoreCell(f && f.score) + '</td>' +
        (compact ? '' : '<td class="td-time" data-label="First seen">' + (iso ? '<time datetime="' + esc(iso) + '" title="' + esc(fullDate) + '">' + esc(shortDate) + '</time>' : esc(shortDate)) + '</td>') +
        '<td class="td-actions" data-label="Open"><a class="row-arrow" href="' + esc(href) + '" aria-label="Open finding for ' + esc(domain) + '">' + rowArrow + '</a></td>' +
        '</tr>';
    }).join('');

    var colCount = 7 - (hideBrand ? 1 : 0) - (compact ? 1 : 0);
    var table = '<div class="table-wrap"><div class="table-scroll">' +
      '<table class="data-table' + (compact ? ' data-table-compact' : '') + '">' +
      '<caption class="sr-only">Findings' + (options.caption ? ', ' + esc(options.caption) : '') + '</caption>' +
      '<thead><tr>' +
      '<th scope="col">Domain</th>' +
      (hideBrand ? '' : '<th scope="col">Brand</th>') +
      '<th scope="col">Signals</th>' +
      '<th scope="col">Status</th>' +
      sortHeader('score', 'Score') +
      (compact ? '' : sortHeader('first_seen', 'First seen')) +
      '<th scope="col"><span class="sr-only">Actions</span></th>' +
      '</tr></thead>' +
      '<tbody>' + (rows || '<tr><td colspan="' + colCount + '"><span class="muted">No items.</span></td></tr>') + '</tbody>' +
      '</table></div>' +
      (options.paginationHtml || '') +
      '</div>';
    return table;
  }

  function paginationHTML(page, pages, total, perPage, hrefForPage) {
    var from = total === 0 ? 0 : (page - 1) * perPage + 1;
    var to = Math.min(total, page * perPage);
    var html = '<div class="pagination">' +
      '<span class="page-info">' + NF.format(from) + '\u2013' + NF.format(to) + ' of ' + NF.format(total) + '</span>' +
      '<nav class="pager" aria-label="Pagination">';
    if (page > 1) {
      html += '<a class="btn btn-ghost" href="' + esc(hrefForPage(page - 1)) + '" rel="prev">' + icon('i-arrow-left') + 'Prev</a>';
    }
    html += '<span class="page-now">Page ' + page + ' / ' + pages + '</span>';
    if (page < pages) {
      html += '<a class="btn btn-ghost" href="' + esc(hrefForPage(page + 1)) + '" rel="next">Next' + icon('i-arrow-right') + '</a>';
    }
    html += '</nav></div>';
    return html;
  }

  function filtersBar(p, brands) {
    var brandOptions = '<option value="">All brands</option>';
    var found = false;
    brands.forEach(function (b) {
      if (String(b.id) === String(p.brand)) found = true;
      brandOptions += '<option value="' + esc(b.id) + '"' + (String(b.id) === String(p.brand) ? ' selected' : '') + '>' + esc(b.name || ('Brand ' + b.id)) + '</option>';
    });
    if (p.brand && !found) {
      brandOptions += '<option value="' + esc(p.brand) + '" selected>Brand ' + esc(p.brand) + '</option>';
    }

    var statusTabs = [
      ['', 'All'],
      ['new', 'New'],
      ['confirmed', 'Confirmed'],
      ['benign', 'Benign']
    ].map(function (pair) {
      var active = p.status === pair[0];
      var href = buildFindingsHash(Object.assign({}, p, { status: pair[0], page: 1 }));
      return '<a class="status-tab' + (active ? ' is-active' : '') + '" href="' + esc(href) + '"' + (active ? ' aria-current="true"' : '') + '>' + pair[1] + '</a>';
    }).join('');

    var sortValue = p.sort + ':' + p.order;
    var sortOptions = [
      ['first_seen:desc', 'Newest first'],
      ['first_seen:asc', 'Oldest first'],
      ['score:desc', 'Score: high to low'],
      ['score:asc', 'Score: low to high']
    ].map(function (pair) {
      return '<option value="' + pair[0] + '"' + (sortValue === pair[0] ? ' selected' : '') + '>' + pair[1] + '</option>';
    }).join('');

    var perPageOptions = PER_PAGE_OPTIONS.map(function (n) {
      return '<option value="' + n + '"' + (n === p.perPage ? ' selected' : '') + '>' + n + ' per page</option>';
    }).join('');

    return '<form class="toolbar" id="findings-filters" aria-label="Filter findings">' +
      '<div class="toolbar-field toolbar-field-status"><span>Status</span><div class="status-tabs" role="group" aria-label="Filter by status">' + statusTabs + '</div></div>' +
      '<label class="toolbar-field"><span>Brand</span><select class="select" name="brand">' + brandOptions + '</select></label>' +
      '<label class="toolbar-field"><span>Sort</span><select class="select" name="sort">' + sortOptions + '</select></label>' +
      '<label class="toolbar-field"><span>Page size</span><select class="select" name="per_page">' + perPageOptions + '</select></label>' +
      '<span class="toolbar-spacer"></span>' +
      '<span class="toolbar-meta" id="findings-count"></span>' +
      '</form>';
  }

  function bindFindingsFilters(p) {
    var form = document.getElementById('findings-filters');
    if (!form) return;
    form.addEventListener('change', function () {
      var fd = new FormData(form);
      var sortPair = String(fd.get('sort') || 'first_seen:desc').split(':');
      go(buildFindingsHash({
        brand: fd.get('brand'),
        status: p.status,
        sort: sortPair[0],
        order: sortPair[1],
        perPage: Number(fd.get('per_page')),
        page: 1
      }));
    });
  }

  /* ------------------------------------------------------------------ */
  /* Overview                                                           */
  /* ------------------------------------------------------------------ */

  function overviewRecentHTML(findingsData, queueMode) {
    if (!findingsData) {
      return stateCard({
        icon: 'i-alert',
        title: 'Findings unavailable',
        message: 'The recent findings request failed. Brands and stats may still be current.',
        compact: true,
        actions: '<button class="btn btn-ghost btn-sm" type="button" data-action="retry-route">Try again</button>'
      });
    }
    if (!Array.isArray(findingsData.items) || findingsData.items.length === 0) {
      if (queueMode === 'new') {
        return stateCard({
          icon: 'i-check',
          title: 'New queue clear',
          message: 'No unreviewed candidates are waiting right now.',
          compact: true,
          actions: '<button class="btn btn-ghost btn-sm" type="button" data-action="overview-queue" data-queue="all">Show all recent</button>'
        });
      }
      return stateCard({
        icon: 'i-eye',
        title: 'No candidates yet',
        message: 'New candidates appear after the next collection pass. CT logs are polled every 15 minutes per brand; the new-domain feed runs daily at 06:10 UTC.',
        compact: true
      });
    }
    return findingsTableHTML(findingsData, { sortable: false, compact: true });
  }

  async function switchOverviewQueue(queueMode) {
    var next = queueMode === 'new' ? 'new' : 'all';
    if (state.overviewQueue === next) return;
    state.overviewQueue = next;

    var panelBody = document.getElementById('overview-recent-body');
    var viewAll = document.getElementById('overview-view-all');
    document.querySelectorAll('[data-action="overview-queue"]').forEach(function (btn) {
      var active = btn.getAttribute('data-queue') === next;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
    if (viewAll) {
      viewAll.setAttribute('href', next === 'new' ? '#/findings?status=new' : '#/findings');
    }
    if (!panelBody) return;

    var token = state.renderToken;
    panelBody.innerHTML = skeletonTable(4, 8);
    try {
      var findingsData = await fetchFindingsPage({
        page: 1,
        perPage: 6,
        sort: 'first_seen',
        order: 'desc',
        status: next === 'new' ? 'new' : ''
      });
      if (token !== state.renderToken || state.overviewQueue !== next) return;
      panelBody.innerHTML = overviewRecentHTML(findingsData, next);
    } catch (err) {
      if (token !== state.renderToken) return;
      if (err && err.status === 401) return;
      panelBody.innerHTML = stateCard({
        icon: 'i-alert',
        title: 'Findings unavailable',
        message: (err && err.message) || 'Could not load findings.',
        compact: true,
        actions: '<button class="btn btn-ghost btn-sm" type="button" data-action="retry-route">Try again</button>'
      });
    }
  }

  async function loadOverview(token) {
    var queueMode = state.overviewQueue === 'new' ? 'new' : 'all';
    var results = await Promise.allSettled([
      api('/stats'),
      fetchFindingsPage({
        page: 1,
        perPage: 6,
        sort: 'first_seen',
        order: 'desc',
        status: queueMode === 'new' ? 'new' : ''
      }),
      loadBrands(true)
    ]);
    if (token !== state.renderToken) return;

    var statsR = results[0];
    var findingsR = results[1];
    var brandsR = results[2];
    var all = [statsR, findingsR, brandsR];
    if (all.some(function (r) { return r.status === 'rejected' && r.reason && r.reason.status === 401; })) return;

    var stats = statsR.status === 'fulfilled' && statsR.value && typeof statsR.value === 'object' ? statsR.value : null;
    var findingsData = findingsR.status === 'fulfilled' ? findingsR.value : null;
    var brandsAvailable = brandsR.status === 'fulfilled' || Array.isArray(state.brands);
    var brands = brandsR.status === 'fulfilled' ? brandsR.value : (Array.isArray(state.brands) ? state.brands : []);
    var failures = all.filter(function (r) { return r.status === 'rejected'; }).map(function (r) { return r.reason; });

    if (!stats && !findingsData && failures.length === 3) {
      els.view.innerHTML = pageHead('MONITOR / OVERVIEW', 'Overview', '', '', { refresh: false }) + errorStateHTML(failures[0]);
      return;
    }

    var active = brands.filter(function (b) { return b && b.is_active === true; }).length;
    var monitored = stats && stats.brands !== undefined && stats.brands !== null
      ? stats.brands
      : (brandsR.status === 'fulfilled' ? brands.length : null);
    var lastScan = stats ? stats.last_scan_at : null;
    var scanValue = lastScan ? esc(fmtShort(lastScan)) : (stats ? 'Not yet' : '\u2014');
    var scanStatus = stats ? stats.last_scan_status : '';
    var SCAN_STATUS_TEXT = {
      ok: 'all sources ok',
      partial: 'a source failed',
      error: 'collection failed',
      idle: 'no active brands'
    };
    var scanSub = lastScan
      ? 'UTC \u00b7 ' + (SCAN_STATUS_TEXT[scanStatus] || 'last recorded scan')
      : (stats ? 'No scan recorded yet' : 'stats unavailable');

    var sub = lastScan
      ? 'Last recorded scan: ' + esc(fmtDate(lastScan)) + '.'
      : (stats
        ? 'Horus has not recorded a scan for this deployment yet.'
        : 'Scan status is unavailable because the stats request failed.');

    var statsHtml = '<div class="stat-grid">' +
      statCard('Monitored brands', numOrDash(monitored), brandsR.status === 'fulfilled' ? NF.format(active) + ' active' : 'in this account', 'ember', '#/brands') +
      statCard('Candidates (24h)', stats ? numOrDash(stats.candidates_24h) : '\u2014', 'collected last 24h', 'amber', '#/findings') +
      statCard('Confirmed', stats ? numOrDash(stats.confirmed_total) : '\u2014', 'marked impersonation', 'signal', '#/findings?status=confirmed') +
      statCard('Last scan', scanValue, scanSub, 'violet', '#/findings') +
      '</div>';

    var warn = '';
    if (scanStatus === 'partial' || scanStatus === 'error') {
      warn = banner('warn', scanStatus === 'error'
        ? 'The last scan collected nothing: every source failed. Findings may be out of date.'
        : 'The last scan was incomplete: one source failed. Some lookalikes may be missing.');
    } else if (scanStatus === 'idle') {
      warn = banner('warn', 'No brand is active, so Horus is not scanning. Activate a brand to start monitoring.');
    }
    if (failures.length) {
      var messages = [];
      failures.forEach(function (e) {
        var m = e && e.message ? e.message : 'A request failed.';
        if (messages.indexOf(m) === -1) messages.push(m);
      });
      warn = banner('warn', esc(messages[0]), '<button class="text-btn" type="button" data-action="retry-route">Retry</button>');
    }

    var body = '';
    if (!brandsAvailable) {
      body = stateCard({
        icon: 'i-alert',
        title: 'Brand list unavailable',
        message: 'The dashboard could not load your brands. Recent findings and stats may still be current. Retry when the API is reachable.',
        actions: '<button class="btn btn-primary" type="button" data-action="retry-route">' + icon('i-refresh') + 'Try again</button>'
      });
    } else if (!brands.length) {
      body = '<div class="state-card">' +
        '<span class="state-icon">' + icon('i-tag') + '</span>' +
        '<h2>No brands yet</h2>' +
        '<p>Horus needs one brand to watch. Add a name, its keywords and its official domains. The first CT poll runs on the scheduler; the new-domain feed runs daily.</p>' +
        '<div class="state-actions">' +
        '<button class="btn btn-primary" type="button" data-action="add-brand">' + icon('i-plus') + 'Add your first brand</button>' +
        '<a class="btn btn-ghost" href="index.html">How the pipeline works</a>' +
        '</div></div>';
    } else {
      var recent = overviewRecentHTML(findingsData, queueMode);

      var mini = brands.slice(0, 5).map(function (b) {
        var counts = brandCounts(b);
        return '<li><a class="mini-brand" href="#/brands/' + enc(b.id) + '">' +
          '<span class="mini-brand-main"><span class="mini-brand-name">' + esc(b.name || ('Brand ' + b.id)) + '</span>' + activePill(b.is_active) + '</span>' +
          '<span class="mini-brand-meta">' + (counts.candidates === null ? '\u2014' : NF.format(counts.candidates)) + ' candidates \u00b7 ' + (counts.confirmed === null ? '\u2014' : NF.format(counts.confirmed)) + ' confirmed</span>' +
          '</a></li>';
      }).join('');

      var queueTabs = '<div class="queue-tabs" role="group" aria-label="Overview findings queue">' +
        '<button class="queue-tab' + (queueMode === 'all' ? ' is-active' : '') + '" type="button" data-action="overview-queue" data-queue="all" aria-pressed="' + (queueMode === 'all' ? 'true' : 'false') + '">All recent</button>' +
        '<button class="queue-tab' + (queueMode === 'new' ? ' is-active' : '') + '" type="button" data-action="overview-queue" data-queue="new" aria-pressed="' + (queueMode === 'new' ? 'true' : 'false') + '">New queue</button>' +
        '</div>';

      body = '<div class="overview-grid">' +
        '<section class="panel" aria-labelledby="recent-findings-title">' +
        '<div class="panel-head"><h2 class="panel-title" id="recent-findings-title">Recent findings</h2>' +
        '<div class="panel-actions">' + queueTabs +
        '<a class="text-btn" id="overview-view-all" href="#/findings' + (queueMode === 'new' ? '?status=new' : '') + '">View all ' + icon('i-arrow-right', 'icon icon-12') + '</a></div></div>' +
        '<div class="panel-body panel-body-flush" id="overview-recent-body">' + recent + '</div>' +
        '</section>' +
        '<aside class="detail-stack">' +
        '<section class="panel" aria-labelledby="brands-mini-title">' +
        '<div class="panel-head"><h2 class="panel-title" id="brands-mini-title">Brands</h2><span class="panel-sub">' + brands.length + ' / ' + MAX_BRANDS + '</span></div>' +
        '<div class="panel-body"><ul class="mini-brand-list">' + mini + '</ul>' +
        (brands.length < MAX_BRANDS
          ? '<button class="btn btn-ghost btn-sm btn-block" type="button" data-action="add-brand" style="margin-top:12px">' + icon('i-plus') + 'Add brand</button>'
          : '<p class="brand-count-note" style="margin-top:12px">Five-brand MVP limit reached.</p>') +
        '</div></section>' +
        '<section class="panel" aria-labelledby="collection-title">' +
        '<div class="panel-head"><h2 class="panel-title" id="collection-title">Collection</h2></div>' +
        '<div class="panel-body"><ul class="source-list">' +
        '<li><span>CT watch</span><b>Every 15 min</b></li>' +
        '<li><span>New-domain feed</span><b>Daily, 06:10 UTC</b></li>' +
        '<li><span>Verification</span><b>After collection</b></li>' +
        '<li><span>Alerts</span><b>Score 50 and above</b></li>' +
        '</ul></div></section>' +
        '</aside></div>';
    }

    els.view.innerHTML = pageHead(
      'MONITOR / OVERVIEW',
      'Overview',
      esc(sub),
      '<a class="btn btn-ghost btn-sm" href="#/findings">' + icon('i-findings') + 'Findings</a>' +
      '<button class="btn btn-primary btn-sm" type="button" data-action="add-brand"' + (brands.length >= MAX_BRANDS ? ' disabled title="Five-brand MVP limit reached"' : '') + '>' + icon('i-plus') + 'Add brand</button>'
    ) + statsHtml + warn + body;
  }

  function statCard(label, value, sub, tone, href) {
    var tag = href ? 'a' : 'article';
    var cls = href ? 'stat-card stat-card-link' : 'stat-card';
    var hrefAttr = href ? ' href="' + esc(href) + '"' : '';
    return '<' + tag + ' class="' + cls + '"' + hrefAttr + (tone ? ' data-tone="' + tone + '"' : '') + '>' +
      '<div class="stat-top"><span class="stat-label">' + esc(label) + '</span></div>' +
      '<p class="stat-value">' + value + '</p>' +
      '<p class="stat-sub">' + esc(sub) + '</p>' +
      '</' + tag + '>';
  }

  /* ------------------------------------------------------------------ */
  /* Findings view                                                      */
  /* ------------------------------------------------------------------ */

  async function loadFindingsView(token, params) {
    var p = readFindingsParams(params);
    state.viewParams = p;

    var results = await Promise.allSettled([
      loadBrands(true),
      fetchFindingsPage(p)
    ]);
    if (token !== state.renderToken) return;
    var brandsR = results[0];
    var findingsR = results[1];
    if ([brandsR, findingsR].some(function (r) { return r.status === 'rejected' && r.reason && r.reason.status === 401; })) return;

    var brandsAvailable = brandsR.status === 'fulfilled' || Array.isArray(state.brands);
    var brands = brandsR.status === 'fulfilled' ? brandsR.value : (Array.isArray(state.brands) ? state.brands : []);
    if (findingsR.status === 'rejected') {
      els.view.innerHTML = pageHead('MONITOR / FINDINGS', 'Findings', '') + errorStateHTML(findingsR.reason);
      return;
    }

    var data = findingsR.value || {};
    var items = Array.isArray(data.items) ? data.items : [];
    var total = Number(data.total);
    if (!Number.isFinite(total)) total = items.length;
    var page = Number(data.page) || p.page;
    var perPage = Number(data.per_page) || p.perPage;
    var pages = Math.max(1, Math.ceil(total / perPage));

    if (total > 0 && page > pages) {
      replaceHash(buildFindingsHash(Object.assign({}, p, { page: pages })));
      return;
    }

    p.page = page;
    p.perPage = perPage;
    state.viewParams = p;

    var warn = '';
    if (brandsR.status === 'rejected') {
      warn = banner('warn', 'The brand list could not load, so brand names and the brand filter may be incomplete.', '');
    }

    var tableHtml = '';
    var countEl = '';
    if (total === 0) {
      if (!brandsAvailable) {
        tableHtml = stateCard({
          icon: 'i-alert',
          title: 'Brand list unavailable',
          message: 'The findings response was empty and the brand list could not be loaded, so this view cannot tell whether a brand exists. Retry when the API is reachable.',
          actions: '<button class="btn btn-primary" type="button" data-action="retry-route">' + icon('i-refresh') + 'Try again</button>'
        });
      } else if (!brands.length) {
        tableHtml = stateCard({
          icon: 'i-tag',
          title: 'No brands registered',
          message: 'Findings are collected per brand. Add a brand first; Horus will then watch CT logs and the new-domain feed for it.',
          actions: '<button class="btn btn-primary" type="button" data-action="add-brand">' + icon('i-plus') + 'Add a brand</button>'
        });
      } else if (p.brand || p.status) {
        tableHtml = stateCard({
          icon: 'i-findings',
          title: 'No findings match these filters',
          message: 'The current brand and status combination returned no candidates.',
          actions: '<button class="btn btn-ghost" type="button" data-action="clear-filters">Clear filters</button>'
        });
      } else {
        tableHtml = stateCard({
          icon: 'i-eye',
          title: 'No candidates yet',
          message: 'Collection is running on the scheduler. CT logs are polled every 15 minutes per brand; the new-domain feed runs daily at 06:10 UTC. Candidates appear here after verification.'
        });
      }
    } else {
      var pagination = paginationHTML(page, pages, total, perPage, function (nextPage) {
        return buildFindingsHash(Object.assign({}, p, { page: nextPage }));
      });
      tableHtml = findingsTableHTML(data, {
        sortable: true,
        sort: p.sort,
        order: p.order,
        paginationHtml: pagination,
        caption: 'sorted by ' + (p.sort === 'score' ? 'score' : 'first seen') + ', ' + p.order
      });
      countEl = NF.format(total) + ' total \u00b7 page ' + page + ' / ' + pages;
    }

    els.view.innerHTML = pageHead(
      'MONITOR / FINDINGS',
      'Findings',
      'Verified certificate-transparency and new-domain candidates.',
      '<a class="btn btn-ghost btn-sm" href="#/brands">' + icon('i-tag') + 'Brands</a>'
    ) + warn + filtersBar(p, brands) + tableHtml;

    var countNode = document.getElementById('findings-count');
    if (countNode) countNode.textContent = countEl || (total === 0 ? '0 total' : '');
    bindFindingsFilters(p);
  }

  /* ------------------------------------------------------------------ */
  /* Finding detail                                                     */
  /* ------------------------------------------------------------------ */

  function factorLabel(key) {
    var known = {
      permutation: 'Permutation type',
      permutation_type: 'Permutation type',
      http: 'Live HTTP response',
      http_live: 'Live HTTP response',
      live_http: 'Live HTTP response',
      keyword_title: 'Brand keyword in title',
      title_keyword: 'Brand keyword in title',
      keyword_in_title: 'Brand keyword in title',
      tld_risk: 'TLD risk',
      tls_recency: 'TLS issuance recency',
      tls_issued: 'TLS issuance recency',
      content_similarity: 'Content similarity',
      content: 'Content similarity',
      ip_risk: 'IP risk',
      registrar: 'Registrar risk'
    };
    return known[key] || humanize(key);
  }

  function breakdownRows(raw, total) {
    if (!raw || typeof raw !== 'object') return [];
    var out = [];
    var has = function (key) { return Object.prototype.hasOwnProperty.call(raw, key); };

    // The Go engine emits a diagnostic map: weights plus the observations that
    // produced them (permutation_type, http_status, tls_days, ...). Render the
    // weights as factors and use the observations as detail, never as a bar.
    if (!Array.isArray(raw) && (has('permutation_weight') || has('http_weight') || has('content_weight'))) {
      var add = function (label, weight, detail) {
        var n = Number(weight);
        if (!Number.isFinite(n)) return;
        out.push({ label: label, value: n, detail: detail || '' });
      };
      var days = Number(raw.tls_days);
      var similarity = Number(raw.content_similarity);
      var httpStatus = Number(raw.http_status);

      add('Permutation type', raw.permutation_weight,
        raw.permutation_type ? humanize(raw.permutation_type) : 'unknown');
      add('Brand keyword in domain', raw.keyword_weight,
        raw.keyword_in_domain === true ? 'match' : 'no match');
      add('DNS resolves', raw.dns_weight,
        raw.dns_resolves === true ? 'resolves' : 'no A/AAAA');
      add('Live HTTP response', raw.http_weight,
        httpStatus > 0 ? 'HTTP ' + httpStatus : 'no response');
      add('Brand keyword in title', raw.title_weight,
        raw.title_keyword === true ? 'match' : 'no match');
      add('TLD risk', raw.tld_weight,
        raw.tld ? '.' + raw.tld + (raw.tld_risk === true ? ' on risk list' : '') : '');
      add('TLS issuance recency', raw.tls_weight,
        Number.isFinite(days) && (days > 0 || Number(raw.tls_weight) > 0) ? days + ' days old' : 'unknown');
      add('Content similarity', raw.content_weight,
        Number.isFinite(similarity) ? Math.round(similarity * 100) + '% word overlap' : '');
      if (has('mx_weight')) {
        add('MX mail infrastructure', raw.mx_weight, raw.has_mx === true ? 'MX active' : 'no MX');
      }
      if (has('login_form_weight')) {
        add('Credential login form', raw.login_form_weight, raw.has_login_form === true ? 'password form' : 'none');
      }
      if (has('hotlink_weight')) {
        add('Hotlinks official assets', raw.hotlink_weight, raw.hotlinks_official === true ? 'direct brand asset reference' : 'none');
      }
      if (has('domain_age_weight')) {
        var ageDays = Number(raw.domain_age_days);
        add('Domain age (RDAP)', raw.domain_age_weight,
          Number.isFinite(ageDays) ? ageDays + ' days old' : 'unknown');
      }
      if (has('visual_weight')) {
        var vs = Number(raw.visual_similarity);
        add('Visual layout similarity', raw.visual_weight,
          Number.isFinite(vs) && vs > 0 ? Math.round(vs * 100) + '% pHash match' : 'not compared');
      }
      if (has('parked_penalty') && Number(raw.parked_penalty) !== 0) {
        add('Registrar parking penalty', raw.parked_penalty, 'parked page markers');
      }

      var engineMax = 1;
      out.forEach(function (row) { engineMax = Math.max(engineMax, Math.abs(row.value)); });
      out.forEach(function (row) {
        row.width = Math.min(100, Math.round((Math.abs(row.value) / engineMax) * 100));
      });
      return out;
    }

    if (Array.isArray(raw)) {
      raw.forEach(function (item, idx) {
        if (!item) return;
        if (typeof item === 'number') {
          out.push({ label: 'Factor ' + (idx + 1), value: item, detail: '' });
          return;
        }
        var v = item.points !== undefined ? item.points : (item.value !== undefined ? item.value : item.weight);
        if (!Number.isFinite(Number(v))) return;
        out.push({
          label: item.label || item.name || factorLabel(item.key || item.factor || ('factor_' + (idx + 1))),
          value: Number(v),
          detail: item.detail || item.reason || ''
        });
      });
    } else {
      Object.keys(raw).forEach(function (key) {
        if (key === 'total' || key === 'band') return;
        var v = raw[key];
        var label = factorLabel(key);
        var value;
        var detail = '';
        if (v !== null && typeof v === 'object') {
          value = v.points !== undefined ? v.points : (v.value !== undefined ? v.value : v.weight);
          label = v.label || label;
          detail = v.detail || v.reason || '';
        } else {
          value = v;
        }
        if (!Number.isFinite(Number(value))) return;
        out.push({ label: label, value: Number(value), detail: detail });
      });
    }

    var max = 1;
    out.forEach(function (row) { max = Math.max(max, Math.abs(row.value)); });
    out.forEach(function (row) {
      row.width = Math.min(100, Math.round((Math.abs(row.value) / max) * 100));
    });
    return out;
  }

  function normalizeTimeline(data) {
    // EvidenceItem is the canonical shape (kind, observed_at, summary, detail).
    // The engine's timeline summary is derived from it and omits detail, so
    // prefer evidence when both are present.
    var raw = data && Array.isArray(data.evidence) ? data.evidence : null;
    if (!raw || raw.length === 0) {
      raw = data && data.timeline;
      if (raw && !Array.isArray(raw) && Array.isArray(raw.items)) raw = raw.items;
    }
    if (!Array.isArray(raw)) raw = [];
    var items = raw.map(function (item) {
      if (typeof item === 'string') {
        return { kind: '', at: null, summary: item, detail: '' };
      }
      if (!item || typeof item !== 'object') {
        return { kind: '', at: null, summary: String(item), detail: '' };
      }
      return {
        kind: String(item.kind || item.type || item.event || item.stage || '').toLowerCase(),
        at: item.observed_at || item.at || item.time || item.timestamp || item.created_at || item.date || null,
        summary: item.summary || item.message || item.title || item.label || '',
        detail: item.detail !== undefined ? item.detail : (item.details !== undefined ? item.details : (item.data !== undefined ? item.data : item.meta))
      };
    }).filter(function (item) {
      return item.summary || item.detail || item.kind;
    });

    var allDated = items.length > 0 && items.every(function (item) { return toDate(item.at); });
    if (allDated) {
      items.sort(function (a, b) { return toDate(a.at) - toDate(b.at); });
    }
    return items;
  }

  async function loadFindingView(token, id) {
    var results = await Promise.allSettled([
      api('/findings/' + enc(id)),
      loadBrands()
    ]);
    if (token !== state.renderToken) return;
    var findingR = results[0];
    if (findingR.status === 'rejected') {
      if (findingR.reason && findingR.reason.status === 401) return;
      els.view.innerHTML = pageHead('HORUS / FINDINGS', 'Finding', '') +
        errorStateHTML(findingR.reason, { back: '#/findings', backLabel: 'Back to findings' });
      return;
    }

    var d = findingR.value;
    if (!d || typeof d !== 'object') {
      els.view.innerHTML = errorStateHTML(new ApiError('The finding payload was empty.', 404), { back: '#/findings', backLabel: 'Back to findings' });
      return;
    }

    var domain = d.domain ? String(d.domain) : 'Unknown domain';
    var status = String(d.status || '').toLowerCase();
    var score = Number(d.score);
    var hasScore = Number.isFinite(score);
    var brand = d.brand_id !== undefined && d.brand_id !== null ? brandMap().get(String(d.brand_id)) : null;
    var brandId = d.brand_id !== undefined && d.brand_id !== null ? String(d.brand_id) : '';
    var rows = breakdownRows(d.score_breakdown, hasScore ? score : 0);
    var timeline = normalizeTimeline(d);

    document.title = domain + ' \u2014 Horus';

    var reviewActions = '';
    if (status === 'new') {
      reviewActions = '<button class="btn btn-primary btn-sm" type="button" data-action="review" data-verdict="confirmed" data-id="' + esc(String(d.id)) + '" data-domain="' + esc(domain) + '">' + icon('i-check') + 'Confirm</button>' +
        '<button class="btn btn-ghost btn-sm" type="button" data-action="review" data-verdict="benign" data-id="' + esc(String(d.id)) + '" data-domain="' + esc(domain) + '">Mark benign</button>';
    } else {
      reviewActions = '<span class="pill ' + (status === 'confirmed' ? 'pill-confirmed' : status === 'benign' ? 'pill-benign' : 'pill-neutral') + '">Reviewed: ' + esc(status || 'unknown') + '</span>';
    }

    var exportActions = brandId
      ? '<button class="btn btn-ghost btn-sm" type="button" data-action="export" data-format="csv" data-brand="' + esc(brandId) + '">' + icon('i-download') + 'CSV</button>' +
      '<button class="btn btn-ghost btn-sm" type="button" data-action="export" data-format="json" data-brand="' + esc(brandId) + '">' + icon('i-download') + 'JSON</button>'
      : '<button class="btn btn-ghost btn-sm" type="button" disabled title="No brand id on this finding">Export</button>';

    var breakdownHtml = rows.length
      ? '<ul class="breakdown">' + rows.map(function (row) {
        var sign = row.value > 0 ? '+' : '';
        var neg = row.value < 0 ? ' is-neg' : '';
        return '<li><span class="bd-label">' + esc(row.label) + (row.detail ? '<span class="factor-note">' + esc(row.detail) + '</span>' : '') + '</span>' +
          '<span class="bd-val' + neg + '">' + sign + esc(row.value) + '</span>' +
          '<span class="bd-bar"><span class="' + (neg ? 'is-neg' : '') + '" style="width:' + row.width + '%"></span></span></li>';
      }).join('') + '</ul>'
      : '<p class="score-note">No rule breakdown recorded for this finding.</p>';

    var timelineHtml = timeline.length
      ? '<ol class="timeline">' + timeline.map(function (item) {
        var kind = item.kind ? String(item.kind).toUpperCase() : 'EVIDENCE';
        var at = item.at ? fmtDate(item.at) : '';
        var iso = item.at ? isoAttr(item.at) : '';
        var detail = detailText(item.detail);
        return '<li class="tl-item">' +
          '<div class="tl-head"><span class="tl-kind">' + esc(kind) + '</span>' +
          (at ? '<time class="tl-time" ' + (iso ? 'datetime="' + esc(iso) + '"' : '') + '>' + esc(at) + '</time>' : '') +
          '</div>' +
          (item.summary ? '<p class="tl-summary">' + esc(item.summary) + '</p>' : '') +
          (detail ? '<div class="tl-detail">' + esc(detail) + '</div>' : '') +
          '</li>';
      }).join('') + '</ol>'
      : stateCard({
        icon: 'i-eye',
        title: 'No evidence items',
        message: 'No evidence items recorded yet.',
        compact: true
      });

    var shotUrl = d.screenshot_path && d.id !== undefined && d.id !== null
      ? '/api/findings/' + enc(d.id) + '/screenshot'
      : null;
    var shotEmpty = d.screenshot_path
      ? 'Screenshot expired or unavailable (90-day retention).'
      : 'No screenshot captured (runs on candidates scoring 50+ when URL Scanner is active).';
    var shotHtml = shotUrl
      ? '<div class="shot-frame"><img data-shot src="' + esc(shotUrl) + '" alt="Verification screenshot of ' + esc(domain) + '" loading="lazy" referrerpolicy="no-referrer"></div>' +
      '<div class="shot-meta"><span>Stored evidence \u00b7 90-day retention</span><a href="' + esc(shotUrl) + '" target="_blank" rel="noopener noreferrer">Open image ' + icon('i-external', 'icon icon-12') + '</a></div>'
      : '<div class="shot-notice">' + icon('i-camera') + '<span>' + esc(shotEmpty) + '</span></div>';

    var httpStatus = Number(d.http_status);
    var hasHttpStatus = Number.isFinite(httpStatus) && httpStatus > 0;
    var domainAge = Number(d.domain_age_days);
    var mxList = Array.isArray(d.mx_hosts) && d.mx_hosts.length ? d.mx_hosts.join(', ') : '';
    var intentTags = [];
    if (d.has_login_form === true) intentTags.push('Login form');
    if (d.hotlinks_official === true) intentTags.push('Hotlinks official');
    if (d.is_parked === true) intentTags.push('Parked');
    var visSim = Number(d.visual_similarity);

    var meta = '<dl class="kv-list">' +
      metaItem('DNS resolves', boolText(d.dns_resolves)) +
      metaItem('HTTP status', hasHttpStatus ? String(httpStatus) : '\u2014') +
      metaItem('Page title', d.title || '\u2014') +
      metaItem('IP addresses', Array.isArray(d.ip_addresses) ? d.ip_addresses.join(', ') : (d.ip_addresses || '\u2014')) +
      metaItem('Registrar (RDAP)', d.registrar || '\u2014') +
      metaItem('Domain age', Number.isFinite(domainAge) && domainAge >= 0 ? domainAge + ' days' : '\u2014') +
      metaItem('Abuse contact', d.abuse_email || '\u2014') +
      metaItem('Mail (MX)', mxList ? mxList + (d.has_spf ? ' · SPF' : '') + (d.has_dmarc ? ' · DMARC' : '') : '\u2014') +
      metaItem('Page intent', intentTags.length ? intentTags.join(' · ') : '\u2014') +
      metaItem('Visual match', Number.isFinite(visSim) && visSim > 0 ? Math.round(visSim * 100) + '%' : '\u2014') +
      metaItem('TLS issuer', d.tls_issuer || '\u2014') +
      metaItem('HTML SHA-256', d.html_hash ? String(d.html_hash).slice(0, 16) + '\u2026' : '\u2014', !!d.html_hash) +
      metaItem('First seen', fmtDate(d.first_seen)) +
      metaItem('Last seen', fmtDate(d.last_seen)) +
      '</dl>';

    var sub = [];
    if (brand) sub.push('Brand: <a href="#/brands/' + enc(brandId) + '">' + esc(brand.name || ('Brand ' + brandId)) + '</a>');
    else if (brandId) sub.push('Brand id: ' + esc(brandId));
    sub.push('#' + esc(d.id));
    sub.push('First seen ' + esc(fmtDate(d.first_seen)));
    if (d.last_seen) sub.push('Last seen ' + esc(fmtDate(d.last_seen)));

    els.view.innerHTML =
      '<a class="back-link" href="#/findings">' + icon('i-arrow-left') + 'Back to findings</a>' +
      '<div class="detail-head">' +
      '<div style="min-width:0">' +
      '<div class="detail-title-row"><h1 class="domain-lg">' + esc(domain) + '</h1>' + statusPill(status) + '</div>' +
      '<div class="detail-sub">' + sub.join('<span aria-hidden="true">\u00b7</span>') + '</div>' +
      '</div>' +
      '<div class="detail-actions">' + reviewActions +
      '<button class="btn btn-ghost btn-sm" type="button" data-action="abuse-report" data-id="' + esc(String(d.id)) + '" data-domain="' + esc(domain) + '">' + icon('i-alert') + 'Abuse report</button>' +
      '<button class="btn btn-ghost btn-sm" type="button" data-action="copy-domain" data-value="' + esc(domain) + '" aria-label="Copy domain">' + icon('i-copy') + 'Copy</button>' +
      exportActions +
      '</div></div>' +
      '<div class="detail-grid">' +
      '<div class="detail-stack">' +
      '<section class="panel" aria-labelledby="score-title">' +
      '<div class="panel-head"><h2 class="panel-title" id="score-title">Score breakdown</h2><span class="panel-sub">0\u2013100</span></div>' +
      '<div class="panel-body">' +
      '<div class="score-hero"><p class="score-big">' + (hasScore ? clampScore(score) : '\u2014') + (hasScore ? '<span>/100</span>' : '') + '</p>' +
      '<span class="score-track" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="' + (hasScore ? clampScore(score) : 0) + '" aria-label="Score"><span style="width:' + (hasScore ? clampScore(score) : 0) + '%"></span></span></div>' +
      breakdownHtml +
      '</div></section>' +
      '<section class="panel" aria-labelledby="shot-title">' +
      '<div class="panel-head"><h2 class="panel-title" id="shot-title">Screenshot</h2><span class="panel-sub">' + (shotUrl ? 'Stored evidence' : 'Not captured') + '</span></div>' +
      '<div class="panel-body">' + shotHtml + '</div>' +
      '</section>' +
      '</div>' +
      '<div class="detail-stack">' +
      '<section class="panel" aria-labelledby="meta-title">' +
      '<div class="panel-head"><h2 class="panel-title" id="meta-title">Observation</h2></div>' +
      '<div class="panel-body">' + meta + '</div>' +
      '</section>' +
      '<section class="panel" aria-labelledby="evidence-title">' +
      '<div class="panel-head"><h2 class="panel-title" id="evidence-title">Evidence chain</h2><span class="panel-sub">' + timeline.length + ' item' + (timeline.length === 1 ? '' : 's') + '</span></div>' +
      '<div class="panel-body">' + timelineHtml + '</div>' +
      '</section>' +
      '</div></div>';

    var img = els.view.querySelector('[data-shot]');
    if (img) {
      img.addEventListener('error', function () {
        var frame = img.closest('.shot-frame');
        if (!frame) return;
        var bodyEl = frame.parentElement;
        frame.outerHTML = '<div class="shot-notice">' + icon('i-camera') +
          '<span>The screenshot is recorded but not available. It may have expired under the 90-day retention window.</span></div>';
        var metaEl = bodyEl ? bodyEl.querySelector('.shot-meta') : null;
        if (metaEl) metaEl.innerHTML = '<span>Screenshot unavailable \u00b7 90-day retention</span>';
      });
    }
  }

  function metaItem(key, value, isMono) {
    var text = value === null || value === undefined || value === '' ? '\u2014' : String(value);
    var cls = (text === '\u2014' ? ' is-empty' : '') + (isMono ? ' is-mono' : '');
    return '<div class="kv-row"><dt class="kv-key">' + esc(key) + '</dt><dd class="kv-val' + cls + '">' + esc(text) + '</dd></div>';
  }

  /* ------------------------------------------------------------------ */
  /* Brands                                                             */
  /* ------------------------------------------------------------------ */

  function brandCounts(brand) {
    var stats = brand && brand.stats && typeof brand.stats === 'object' ? brand.stats : {};
    var rawCandidates = stats.candidates;
    var hasCandidates = rawCandidates !== undefined && rawCandidates !== null && Number.isFinite(Number(rawCandidates));
    var candidates = hasCandidates ? Number(rawCandidates) : null;
    function statusCount(key) {
      var c = countFor(stats.status_counts, key);
      if (c !== null) return c;
      return hasCandidates ? 0 : null;
    }
    return {
      candidates: candidates,
      new: statusCount('new'),
      confirmed: statusCount('confirmed'),
      benign: statusCount('benign')
    };
  }

  function brandCardHTML(brand) {
    var keywords = Array.isArray(brand.keywords) ? brand.keywords : [];
    var domains = Array.isArray(brand.official_domains) ? brand.official_domains : [];
    var counts = brandCounts(brand);
    var shownKeywords = keywords.slice(0, 4);
    var chips = shownKeywords.map(function (k) {
      return '<span class="chip">' + esc(k) + '</span>';
    }).join('');
    if (keywords.length > shownKeywords.length) {
      chips += '<span class="chip chip-more">+' + (keywords.length - shownKeywords.length) + '</span>';
    }
    if (!chips) chips = '<span class="chip chip-empty">No keywords</span>';

    var domainLine = domains.length
      ? '<span>' + esc(domains.join(', ')) + '</span>'
      : 'No official domains';

    var newTone = counts.new && counts.new > 0 ? ' data-tone="amber"' : '';
    var confTone = counts.confirmed && counts.confirmed > 0 ? ' data-tone="signal"' : '';
    var toggleLabel = brand.is_active === true ? 'Pause brand' : 'Resume brand';

    return '<article class="brand-card">' +
      '<div class="brand-card-head">' +
      '<h2 class="brand-name"><a href="#/brands/' + enc(brand.id) + '">' + esc(brand.name || ('Brand ' + brand.id)) + '</a></h2>' +
      activePill(brand.is_active) +
      '</div>' +
      '<p class="brand-domains">' + domainLine + '</p>' +
      '<div class="chips">' + chips + '</div>' +
      '<div class="brand-stats">' +
      '<div class="brand-stat"><b>' + numOrDash(counts.candidates) + '</b><span>Candidates</span></div>' +
      '<div class="brand-stat"' + newTone + '><b>' + numOrDash(counts.new) + '</b><span>New</span></div>' +
      '<div class="brand-stat"' + confTone + '><b>' + numOrDash(counts.confirmed) + '</b><span>Confirmed</span></div>' +
      '<div class="brand-stat"><b>' + numOrDash(counts.benign) + '</b><span>Benign</span></div>' +
      '</div>' +
      '<div class="brand-actions">' +
      '<a class="btn btn-ghost btn-xs" href="#/findings?brand=' + enc(brand.id) + '">Findings</a>' +
      '<button class="btn btn-ghost btn-xs" type="button" data-action="edit-brand" data-id="' + esc(brand.id) + '">' + icon('i-edit') + 'Edit</button>' +
      '<div class="brand-actions-right">' +
      '<button class="btn btn-icon" type="button" data-action="toggle-brand" data-id="' + esc(brand.id) + '" data-active="' + (brand.is_active === true ? 'true' : 'false') + '" aria-label="' + toggleLabel + '" title="' + toggleLabel + '">' +
      (brand.is_active === true ? icon('i-pause') : icon('i-play')) + '</button>' +
      '<button class="btn btn-icon btn-icon-danger" type="button" data-action="delete-brand" data-id="' + esc(brand.id) + '" data-name="' + esc(brand.name || '') + '" aria-label="Delete brand" title="Delete brand">' + icon('i-trash') + '</button>' +
      '</div></div></article>';
  }

  async function loadBrandsView(token) {
    var brands;
    try {
      brands = await loadBrands(true);
    } catch (err) {
      if (token !== state.renderToken) return;
      if (err && err.status === 401) return;
      els.view.innerHTML = pageHead('MONITOR / BRANDS', 'Brands', '') + errorStateHTML(err);
      return;
    }
    if (token !== state.renderToken) return;

    var atLimit = brands.length >= MAX_BRANDS;
    var actions = '<button class="btn btn-primary btn-sm" type="button" data-action="add-brand"' +
      (atLimit ? ' disabled title="Five-brand MVP limit reached"' : '') + '>' + icon('i-plus') + 'Add brand</button>';

    var sub = brands.length
      ? NF.format(brands.length) + ' of ' + MAX_BRANDS + ' brand slots used.'
      : 'Register a brand to start CT and domain monitoring.';

    var limitNote = atLimit
      ? banner('warn', '<strong>Five-brand limit.</strong> Edit or delete an existing brand to add another.', '')
      : '';

    var body;
    if (!brands.length) {
      body = stateCard({
        icon: 'i-tag',
        title: 'No brands registered',
        message: 'Add a brand name, the keywords that identify it, and its official domains. Horus will generate lookalikes and filter the feeds against them.',
        actions: '<button class="btn btn-primary" type="button" data-action="add-brand">' + icon('i-plus') + 'Add your first brand</button>'
      });
    } else {
      body = '<div class="brand-grid">' + brands.map(brandCardHTML).join('') + '</div>';
    }

    els.view.innerHTML = pageHead('MONITOR / BRANDS', 'Brands', esc(sub), actions) + limitNote + body;
  }

  async function loadBrandView(token, id, params) {
    var brands;
    try {
      brands = await loadBrands(true);
    } catch (err) {
      if (token !== state.renderToken) return;
      if (err && err.status === 401) return;
      els.view.innerHTML = pageHead('MONITOR / BRANDS', 'Brand', '') + errorStateHTML(err, { back: '#/brands', backLabel: 'Back to brands' });
      return;
    }
    if (token !== state.renderToken) return;

    var brand = brands.find(function (b) { return String(b.id) === String(id); });
    if (!brand) {
      els.view.innerHTML = pageHead('MONITOR / BRANDS', 'Brand', '') +
        stateCard({
          icon: 'i-tag',
          title: 'Brand not found',
          message: 'This brand is not in your account. It may have been deleted.',
          actions: '<a class="btn btn-ghost" href="#/brands">Back to brands</a>'
        });
      return;
    }

    var page = parseInt(params.get('page'), 10);
    if (!Number.isFinite(page) || page < 1) page = 1;
    var perPage = 10;
    var findingsData = null;
    var findingsError = null;
    try {
      findingsData = await fetchFindingsPage({ brand: brand.id, page: page, perPage: perPage, sort: 'first_seen', order: 'desc' });
    } catch (err) {
      if (err && err.status === 401) return;
      findingsError = err;
    }
    if (token !== state.renderToken) return;

    var counts = brandCounts(brand);
    var keywords = Array.isArray(brand.keywords) ? brand.keywords : [];
    var domains = Array.isArray(brand.official_domains) ? brand.official_domains : [];
    var atLimit = brands.length >= MAX_BRANDS;

    var keywordsHtml = keywords.length
      ? '<div class="chips">' + keywords.map(function (k) { return '<span class="chip">' + esc(k) + '</span>'; }).join('') + '</div>'
      : '<p class="muted" style="font-size:11px">No keywords recorded.</p>';

    var domainsHtml = domains.length
      ? '<ul class="domain-list">' + domains.map(function (d) { return '<li>' + esc(d) + '</li>'; }).join('') + '</ul>'
      : '<p class="muted" style="font-size:11px">No official domains recorded.</p>';

    var findingsBlock;
    if (findingsError) {
      findingsBlock = stateCard({
        icon: 'i-alert',
        title: 'Findings unavailable',
        message: findingsError.message,
        compact: true,
        actions: '<button class="btn btn-ghost btn-sm" type="button" data-action="retry-route">Try again</button>'
      });
    } else {
      var items = findingsData && Array.isArray(findingsData.items) ? findingsData.items : [];
      var total = findingsData ? Number(findingsData.total) : 0;
      if (!Number.isFinite(total)) total = items.length;
      var actualPage = findingsData ? (Number(findingsData.page) || page) : page;
      var actualPer = findingsData ? (Number(findingsData.per_page) || perPage) : perPage;
      var pages = Math.max(1, Math.ceil(total / actualPer));

      if (total > 0 && actualPage > pages) {
        replaceHash('#/brands/' + enc(brand.id) + (pages > 1 ? '?page=' + pages : ''));
        return;
      }

      if (total === 0) {
        findingsBlock = stateCard({
          icon: 'i-eye',
          title: 'No candidates for this brand yet',
          message: 'Candidates appear after the next collection pass. CT logs are polled every 15 minutes; the new-domain feed runs daily at 06:10 UTC.',
          compact: true
        });
      } else {
        findingsBlock = findingsTableHTML(findingsData, {
          sortable: false,
          hideBrand: true,
          paginationHtml: paginationHTML(actualPage, pages, total, actualPer, function (nextPage) {
            return '#/brands/' + enc(brand.id) + (nextPage > 1 ? '?page=' + nextPage : '');
          }),
          caption: 'findings for ' + (brand.name || 'brand')
        });
      }
    }

    var actions = '<button class="btn btn-ghost btn-sm" type="button" data-action="edit-brand" data-id="' + esc(brand.id) + '">' + icon('i-edit') + 'Edit</button>' +
      '<button class="btn btn-ghost btn-sm" type="button" data-action="toggle-brand" data-id="' + esc(brand.id) + '" data-active="' + (brand.is_active === true ? 'true' : 'false') + '">' +
      (brand.is_active === true ? icon('i-pause') + 'Pause' : icon('i-play') + 'Resume') + '</button>' +
      '<button class="btn btn-ghost btn-sm" type="button" data-action="export" data-format="csv" data-brand="' + esc(brand.id) + '">' + icon('i-download') + 'CSV</button>' +
      '<button class="btn btn-ghost btn-sm" type="button" data-action="export" data-format="json" data-brand="' + esc(brand.id) + '">' + icon('i-download') + 'JSON</button>' +
      '<button class="btn btn-danger btn-sm" type="button" data-action="delete-brand" data-id="' + esc(brand.id) + '" data-name="' + esc(brand.name || '') + '">' + icon('i-trash') + 'Delete</button>';

    els.view.innerHTML =
      '<a class="back-link" href="#/brands">' + icon('i-arrow-left') + 'Back to brands</a>' +
      '<div class="brand-detail-head">' +
      '<div style="min-width:0">' +
      '<div class="detail-title-row"><h1 class="brand-detail-title">' + esc(brand.name || ('Brand ' + brand.id)) + '</h1>' + activePill(brand.is_active) + '</div>' +
      '<div class="brand-detail-sub"><span>#' + esc(brand.id) + '</span>' + (brand.created_at ? '<span>Created ' + esc(fmtDate(brand.created_at)) + '</span>' : '') +
      '<a href="#/findings?brand=' + enc(brand.id) + '">All findings</a></div>' +
      '</div>' +
      '<div class="page-head-actions">' + actions + '</div>' +
      '</div>' +
      '<div class="brand-meta-grid">' +
      '<section class="panel"><div class="panel-head"><h2 class="panel-title">Keywords</h2><span class="panel-sub">' + keywords.length + '</span></div><div class="panel-body">' + keywordsHtml + '</div></section>' +
      '<section class="panel"><div class="panel-head"><h2 class="panel-title">Official domains</h2><span class="panel-sub">' + domains.length + '</span></div><div class="panel-body">' + domainsHtml + '</div></section>' +
      '</div>' +
      '<div class="stat-grid">' +
      statCard('Candidates', numOrDash(counts.candidates), 'collected for this brand', 'ember', '#/findings?brand=' + enc(brand.id)) +
      statCard('New', numOrDash(counts.new), 'awaiting review', 'amber', '#/findings?brand=' + enc(brand.id) + '&status=new') +
      statCard('Confirmed', numOrDash(counts.confirmed), 'marked impersonation', 'signal', '#/findings?brand=' + enc(brand.id) + '&status=confirmed') +
      statCard('Benign', numOrDash(counts.benign), 'allowlisted', 'gold', '#/findings?brand=' + enc(brand.id) + '&status=benign') +
      '</div>' +
      '<section class="panel" aria-labelledby="brand-findings-title">' +
      '<div class="panel-head"><h2 class="panel-title" id="brand-findings-title">Findings</h2>' +
      '<a class="text-btn" href="#/findings?brand=' + enc(brand.id) + '">Open filtered list ' + icon('i-arrow-right', 'icon icon-12') + '</a></div>' +
      '<div class="panel-body panel-body-flush">' + findingsBlock + '</div>' +
      '</section>';
  }

  /* ------------------------------------------------------------------ */
  /* Channels                                                           */
  /* ------------------------------------------------------------------ */

  function lastTestText(value) {
    if (value === null || value === undefined || value === '') return 'Never tested';
    if (typeof value === 'boolean') return value ? 'Last test passed' : 'Last test failed';
    if (typeof value === 'string') {
      var d = toDate(value);
      return d ? 'Last test ' + fmtDate(value) : 'Last test: ' + value;
    }
    if (typeof value === 'object') {
      var ok = typeof value.ok === 'boolean' ? value.ok : (typeof value.success === 'boolean' ? value.success : null);
      var when = value.at || value.time || value.created_at || value.tested_at || value.last_test;
      var parts = [];
      if (ok !== null) parts.push(ok ? 'Passed' : 'Failed');
      if (when) parts.push(fmtDate(when));
      if (value.detail) parts.push(shortDetail(value.detail, 80));
      return parts.length ? 'Last test ' + parts.join(' \u00b7 ') : 'Tested';
    }
    return '\u2014';
  }

  function channelCardHTML(channel) {
    var kind = String(channel.kind || '').toLowerCase();
    var isTelegram = kind === 'telegram';
    return '<article class="channel-card">' +
      '<span class="channel-icon" aria-hidden="true">' + icon(isTelegram ? 'i-send' : 'i-link') + '</span>' +
      '<div style="min-width:0">' +
      '<div class="channel-kind">' + esc(kind || 'channel') + '</div>' +
      '<div class="channel-target">' + esc(channel.target || '\u2014') + '</div>' +
      '<div class="channel-meta">' +
      '<span>Added ' + esc(fmtDate(channel.created_at)) + '</span>' +
      '<span>' + esc(lastTestText(channel.last_test)) + '</span>' +
      '</div>' +
      '<div class="channel-test-result" aria-live="polite"></div>' +
      '</div>' +
      '<div class="channel-actions">' +
      '<button class="btn btn-ghost btn-xs" type="button" data-action="test-channel" data-id="' + esc(channel.id) + '">Test</button>' +
      '<button class="btn btn-danger btn-xs" type="button" data-action="delete-channel" data-id="' + esc(channel.id) + '" data-kind="' + esc(kind) + '">' + icon('i-trash') + 'Delete</button>' +
      '</div></article>';
  }

  async function loadChannelsView(token) {
    var channels;
    try {
      channels = await api('/channels');
    } catch (err) {
      if (token !== state.renderToken) return;
      if (err && err.status === 401) return;
      els.view.innerHTML = pageHead('MONITOR / CHANNELS', 'Channels', '') + errorStateHTML(err);
      return;
    }
    if (token !== state.renderToken) return;

    var list = Array.isArray(channels) ? channels : [];
    var body;
    if (!list.length) {
      body = '<section class="panel" aria-labelledby="channels-list-title">' +
        '<div class="panel-head"><h2 class="panel-title" id="channels-list-title">Configured channels</h2><span class="panel-sub">0</span></div>' +
        '<div class="panel-body">' +
        stateCard({
          icon: 'i-send',
          title: 'No alert channels',
          message: 'Telegram uses a numeric chat ID; webhooks receive signed JSON payloads (max 1 alert per domain per 24h).',
          compact: true
        }) +
        '</div></section>';
    } else {
      body = '<section class="panel" aria-labelledby="channels-list-title">' +
        '<div class="panel-head"><h2 class="panel-title" id="channels-list-title">Configured channels</h2><span class="panel-sub">' + list.length + '</span></div>' +
        '<div class="channel-list">' + list.map(channelCardHTML).join('') + '</div>' +
        '</section>';
    }

    var addForm = '<form class="add-panel" id="channel-form" novalidate>' +
      '<div class="panel-head"><h2 class="panel-title">Add channel</h2></div>' +
      '<div class="add-panel-body">' +
      '<p class="add-panel-desc">Sends alerts for verified candidates scoring 50 or above for your monitored brands.</p>' +
      '<div class="form-grid">' +
      '<div class="field"><label class="label" for="channel-kind">Type</label>' +
      '<select class="select" id="channel-kind" name="kind">' +
      '<option value="telegram">Telegram</option><option value="webhook">Webhook</option>' +
      '</select></div>' +
      '<div class="field"><label class="label" for="channel-target" id="channel-target-label">Telegram chat id</label>' +
      '<input class="input" id="channel-target" name="target" type="text" spellcheck="false" autocomplete="off" placeholder="-1001234567890" aria-describedby="channel-target-hint">' +
      '<p class="hint" id="channel-target-hint">Numeric chat id. Groups and channels usually start with -100.</p></div>' +
      '</div>' +
      '<div class="form-error" id="channel-error" role="alert" hidden></div>' +
      '<div class="form-actions"><button class="btn btn-primary btn-sm" type="submit" id="channel-submit">' + icon('i-plus') + 'Add channel</button></div>' +
      '</div></form>';

    els.view.innerHTML = pageHead(
      '',
      'Channels',
      'Alert delivery targets for findings scoring 50 or above.',
      '<a class="btn btn-ghost btn-sm" href="#/brands">' + icon('i-tag') + 'Brands</a>'
    ) + '<div class="channels-grid">' + body + addForm + '</div>';

    var form = document.getElementById('channel-form');
    var kindSel = document.getElementById('channel-kind');
    var targetInput = document.getElementById('channel-target');
    var targetLabel = document.getElementById('channel-target-label');
    var targetHint = document.getElementById('channel-target-hint');

    function updateKind() {
      if (kindSel.value === 'telegram') {
        targetLabel.textContent = 'Telegram chat id';
        targetHint.textContent = 'Numeric chat id. Groups and channels usually start with -100.';
        targetInput.placeholder = '-1001234567890';
        targetInput.inputMode = 'numeric';
      } else {
        targetLabel.textContent = 'Webhook URL';
        targetHint.textContent = 'HTTP or HTTPS endpoint. Horus sends JSON and signs the request with an HMAC header.';
        targetInput.placeholder = 'https://example.com/horus';
        targetInput.inputMode = 'url';
      }
    }

    kindSel.addEventListener('change', updateKind);
    updateKind();

    form.addEventListener('submit', async function (event) {
      event.preventDefault();
      clearFormErrors(form);
      hideFormError('channel-error');
      var kind = kindSel.value;
      var target = targetInput.value.trim();
      if (!target) {
        setFieldError(targetInput, kind === 'telegram' ? 'Enter a numeric Telegram chat id.' : 'Enter a webhook URL.');
        targetInput.focus();
        return;
      }
      if (kind === 'telegram' && !TELEGRAM_RE.test(target)) {
        setFieldError(targetInput, 'Telegram targets are numeric chat ids, for example -1001234567890.');
        targetInput.focus();
        return;
      }
      if (kind === 'webhook') {
        var u = null;
        try { u = new URL(target); } catch (err) { u = null; }
        if (!u || (u.protocol !== 'https:' && u.protocol !== 'http:') || !u.host) {
          setFieldError(targetInput, 'Enter a valid HTTP or HTTPS URL with a host.');
          targetInput.focus();
          return;
        }
      }

      var submit = document.getElementById('channel-submit');
      var original = submit.innerHTML;
      submit.disabled = true;
      submit.classList.add('is-loading');
      submit.innerHTML = '<span class="spinner" aria-hidden="true"></span>Adding';
      try {
        await api('/channels', { method: 'POST', body: { kind: kind, target: target } });
        toast('Channel added.', 'success');
        route();
      } catch (err) {
        showFormError('channel-error', err.message);
        if (submit.isConnected) {
          submit.disabled = false;
          submit.classList.remove('is-loading');
          submit.innerHTML = original;
        }
      }
    });
  }

  /* ------------------------------------------------------------------ */
  /* Export                                                             */
  /* ------------------------------------------------------------------ */

  function csvCell(value) {
    var s = value === null || value === undefined ? '' : String(value);
    if (/^[=+\-@\t\r]/.test(s) && !/^-?\d+(\.\d+)?$/.test(s)) s = "'" + s;
    return '"' + s.replace(/"/g, '""') + '"';
  }

  function download(filename, content, mime) {
    var blob = new Blob([content], { type: mime });
    var url = URL.createObjectURL(blob);
    var link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(function () { URL.revokeObjectURL(url); }, 2000);
  }

  async function exportBrand(brandId, format, button) {
    if (!brandId) {
      toast('This finding has no brand id, so export is unavailable.', 'error');
      return;
    }
    var original = button.innerHTML;
    button.disabled = true;
    button.innerHTML = '<span class="spinner" aria-hidden="true"></span>Exporting';

    try {
      var brandList = Array.isArray(state.brands) ? state.brands : [];
      var brand = brandList.find(function (b) { return String(b.id) === String(brandId); });
      var findings = [];
      var seen = Object.create(null);
      var total = 0;
      var page = 1;
      var maxFindings = 5000;

      while (page <= 200 && findings.length < maxFindings) {
        var res = await fetchFindingsPage({
          brand: brandId, page: page, perPage: 100,
          sort: 'first_seen', order: 'desc'
        });
        var items = res && Array.isArray(res.items) ? res.items : [];
        total = Number(res && res.total);
        if (!Number.isFinite(total)) total = findings.length + items.length;
        var added = 0;
        items.forEach(function (item) {
          var key = item && item.id !== undefined && item.id !== null
            ? 'id:' + item.id
            : 'domain:' + (item && item.domain ? item.domain : Math.random());
          if (!seen[key]) {
            seen[key] = true;
            findings.push(item);
            added += 1;
          }
        });
        if (!items.length || added === 0 || findings.length >= total) break;
        page += 1;
      }

      if (findings.length > maxFindings) findings = findings.slice(0, maxFindings);

      if (!findings.length) {
        toast('No findings to export for this brand.', 'error');
        return;
      }

      var date = new Date().toISOString().slice(0, 10);
      var baseName = brand && brand.name ? brand.name : ('brand-' + brandId);
      var slug = String(baseName).toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40) || ('brand-' + brandId);

      if (format === 'json') {
        var payload = {
          exported_at: new Date().toISOString(),
          brand: brand ? { id: brand.id, name: brand.name } : { id: brandId },
          count: findings.length,
          findings: findings
        };
        download('horus-' + slug + '-findings-' + date + '.json', JSON.stringify(payload, null, 2), 'application/json');
      } else {
        var cols = ['domain', 'brand_id', 'status', 'score', 'first_seen', 'last_seen', 'dns_resolves', 'http_status', 'title', 'ip_addresses', 'registrar', 'tls_issuer'];
        var lines = [cols.map(csvCell).join(',')];
        findings.forEach(function (f) {
          lines.push(cols.map(function (key) {
            var value = f ? f[key] : '';
            if (key === 'ip_addresses' && Array.isArray(value)) value = value.join(' ');
            if (key === 'http_status' && Number(value) === 0) value = '';
            return csvCell(value);
          }).join(','));
        });
        download('horus-' + slug + '-findings-' + date + '.csv', '\uFEFF' + lines.join('\r\n'), 'text/csv;charset=utf-8');
      }

      if (findings.length < total) {
        toast('Exported ' + findings.length + ' of ' + total + ' findings. The export cap was reached.', 'error');
      } else {
        toast('Exported ' + findings.length + ' finding' + (findings.length === 1 ? '' : 's') + ' as ' + format.toUpperCase() + '.', 'success');
      }
    } catch (err) {
      toast(err.message || 'Export failed.', 'error');
    } finally {
      if (button.isConnected) {
        button.disabled = false;
        button.innerHTML = original;
      }
    }
  }

  /* ------------------------------------------------------------------ */
  /* Dialogs                                                            */
  /* ------------------------------------------------------------------ */

  function closeAllModals() {
    document.querySelectorAll('dialog.modal').forEach(function (dialog) {
      try { dialog.close(); } catch (e) { /* already closed */ }
      dialog.remove();
    });
  }

  function openActionModal(opts) {
    return new Promise(function (resolve) {
      var id = 'modal-title-' + (++dialogSeq);
      var dialog = document.createElement('dialog');
      dialog.className = 'modal';
      dialog.setAttribute('aria-labelledby', id);
      dialog.innerHTML =
        '<div class="modal-head">' +
        '<div><h2 id="' + id + '">' + esc(opts.title) + '</h2>' + (opts.subtitle ? '<p>' + esc(opts.subtitle) + '</p>' : '') + '</div>' +
        '<button class="icon-btn" type="button" data-close aria-label="Close dialog">' + icon('i-close') + '</button>' +
        '</div>' +
        '<div class="modal-body">' + (opts.bodyHtml || '') +
        '<div class="form-error" id="modal-error" role="alert" hidden></div>' +
        '</div>' +
        '<div class="modal-actions">' +
        '<button class="btn btn-ghost" type="button" data-close>Cancel</button>' +
        '<button class="btn ' + (opts.danger ? 'btn-danger' : 'btn-primary') + '" type="button" data-confirm>' + esc(opts.confirmLabel || 'Confirm') + '</button>' +
        '</div>';

      document.getElementById('modal-root').appendChild(dialog);

      var settled = false;
      var busy = false;
      var confirmBtn = dialog.querySelector('[data-confirm]');
      var errorBox = dialog.querySelector('#modal-error');

      function finish(value) {
        if (settled) return;
        settled = true;
        try { dialog.close(); } catch (e) { /* noop */ }
        dialog.remove();
        resolve(value);
      }

      dialog.addEventListener('close', function () { finish(false); });
      dialog.addEventListener('cancel', function (event) {
        if (busy) event.preventDefault();
      });
      dialog.addEventListener('click', function (event) {
        if (busy) return;
        if (event.target === dialog) finish(false);
        if (event.target.closest('[data-close]')) finish(false);
      });

      confirmBtn.addEventListener('click', async function () {
        if (busy) return;
        busy = true;
        errorBox.hidden = true;
        errorBox.textContent = '';
        confirmBtn.disabled = true;
        var label = confirmBtn.textContent;
        confirmBtn.innerHTML = '<span class="spinner" aria-hidden="true"></span>Working';
        try {
          await opts.action();
          busy = false;
          finish(true);
        } catch (err) {
          busy = false;
          errorBox.innerHTML = icon('i-alert') + '<span>' + esc(err.message || 'The action failed.') + '</span>';
          errorBox.hidden = false;
          if (confirmBtn.isConnected) {
            confirmBtn.disabled = false;
            confirmBtn.textContent = label.trim();
          }
        }
      });

      dialog.showModal();
      confirmBtn.focus();
    });
  }

  function openBrandForm(brand) {
    var isEdit = !!brand;
    var id = 'brand-modal-title-' + (++dialogSeq);
    var dialog = document.createElement('dialog');
    dialog.className = 'modal';
    dialog.setAttribute('aria-labelledby', id);

    var keywords = brand && Array.isArray(brand.keywords) ? brand.keywords.join(', ') : '';
    var domains = brand && Array.isArray(brand.official_domains) ? brand.official_domains.join(', ') : '';
    var name = brand && brand.name ? brand.name : '';

    dialog.innerHTML =
      '<div class="modal-head"><div><h2 id="' + id + '">' + (isEdit ? 'Edit brand' : 'Add brand') + '</h2>' +
      '<p>' + (isEdit ? 'Changes apply to future collection passes.' : 'Keywords and official domains drive collection and scoring.') + '</p></div>' +
      '<button class="icon-btn" type="button" data-close aria-label="Close dialog">' + icon('i-close') + '</button></div>' +
      '<form id="brand-form" novalidate>' +
      '<div class="modal-body">' +
      '<div class="field"><label class="label" for="brand-name">Brand name</label>' +
      '<input class="input" id="brand-name" name="name" type="text" maxlength="64" autocomplete="organization" value="' + esc(name) + '" aria-describedby="brand-name-hint">' +
      '<p class="hint" id="brand-name-hint">1\u201364 characters: letters, digits, spaces, hyphens, dots and underscores.</p></div>' +
      '<div class="field"><label class="label" for="brand-domains">Official domains</label>' +
      '<input class="input" id="brand-domains" name="domains" type="text" spellcheck="false" autocomplete="off" value="' + esc(domains) + '" placeholder="acme.com, acme.co.uk" aria-describedby="brand-domains-hint">' +
      '<p class="hint" id="brand-domains-hint">Comma-separated bare domains, maximum 10. A pasted URL is reduced to its host.</p></div>' +
      '<div class="field"><div class="field-head"><label class="label" for="brand-keywords">Keywords</label>' +
      '<button class="text-btn field-suggest-btn" type="button" id="brand-suggest-btn">Suggest keywords</button></div>' +
      '<input class="input" id="brand-keywords" name="keywords" type="text" spellcheck="false" autocomplete="off" value="' + esc(keywords) + '" placeholder="acme, acme-bank, acme.pay" aria-describedby="brand-keywords-hint">' +
      '<p class="hint" id="brand-keywords-hint">Comma-separated. Lowercase letters, digits, hyphens and dots, 1\u201363 characters each. Maximum 20.</p></div>' +
      '<div class="form-notice" id="brand-suggest-note" hidden></div>' +
      '<div class="form-error" id="brand-error" role="alert" hidden></div>' +
      '</div>' +
      '<div class="modal-actions">' +
      '<button class="btn btn-ghost" type="button" data-close>Cancel</button>' +
      '<button class="btn btn-primary" type="submit" id="brand-submit">' + (isEdit ? 'Save changes' : 'Add brand') + '</button>' +
      '</div></form>';

    document.getElementById('modal-root').appendChild(dialog);

    var settled = false;
    var busy = false;
    function close() {
      if (settled) return;
      settled = true;
      try { dialog.close(); } catch (e) { /* noop */ }
      dialog.remove();
    }

    dialog.addEventListener('close', close);
    dialog.addEventListener('cancel', function (event) {
      if (busy) event.preventDefault();
    });
    dialog.addEventListener('click', function (event) {
      if (busy) return;
      if (event.target === dialog || event.target.closest('[data-close]')) close();
    });

    var form = dialog.querySelector('#brand-form');
    var errorBox = dialog.querySelector('#brand-error');
    var suggestNote = dialog.querySelector('#brand-suggest-note');
    var suggestBtn = dialog.querySelector('#brand-suggest-btn');
    var submit = dialog.querySelector('#brand-submit');

    if (suggestBtn) {
      suggestBtn.addEventListener('click', async function () {
        var nameInput = dialog.querySelector('#brand-name');
        var domainsInput = dialog.querySelector('#brand-domains');
        var keywordsInput = dialog.querySelector('#brand-keywords');
        clearFormErrors(form);
        errorBox.hidden = true;
        suggestNote.hidden = true;

        var cleanName = nameInput.value.trim();
        var domainList = domainsInput.value.split(',').map(normalizeDomain).filter(Boolean);
        if (!cleanName || !BRAND_NAME_RE.test(cleanName)) {
          setFieldError(nameInput, 'Enter a brand name first to generate suggestions.');
          nameInput.focus();
          return;
        }
        if (!domainList.length) {
          setFieldError(domainsInput, 'Enter at least one official domain first.');
          domainsInput.focus();
          return;
        }

        var origLabel = suggestBtn.textContent;
        suggestBtn.disabled = true;
        suggestBtn.textContent = 'Analyzing\u2026';
        try {
          var res = await api('/brands/suggest', {
            method: 'POST',
            body: { name: cleanName, official_domains: domainList }
          });
          var sug = res && res.suggestion ? res.suggestion : null;
          var suggested = sug && Array.isArray(sug.suggested_keywords) ? sug.suggested_keywords : [];
          var existing = keywordsInput.value.split(',').map(function (s) { return s.trim().toLowerCase(); }).filter(Boolean);
          suggested.forEach(function (k) {
            k = String(k || '').trim().toLowerCase();
            if (k && KEYWORD_RE.test(k) && existing.indexOf(k) === -1 && existing.length < MAX_KEYWORDS) {
              existing.push(k);
            }
          });
          if (existing.length) keywordsInput.value = existing.join(', ');

          var modeLabel = res && res.agent_enabled ? 'AI strategist' : 'Deterministic mode';
          var noteText = modeLabel + (sug && sug.notes ? ': ' + sug.notes : '.');
          if (sug && Array.isArray(sug.exclusions) && sug.exclusions.length) {
            noteText += ' Exclusions: ' + sug.exclusions.join(', ') + '.';
          }
          suggestNote.innerHTML = icon('i-tag') + '<span>' + esc(noteText) + '</span>';
          suggestNote.hidden = false;
        } catch (err) {
          errorBox.innerHTML = icon('i-alert') + '<span>' + esc(err.message || 'Could not generate suggestions.') + '</span>';
          errorBox.hidden = false;
        } finally {
          if (suggestBtn.isConnected) {
            suggestBtn.disabled = false;
            suggestBtn.textContent = origLabel;
          }
        }
      });
    }

    form.addEventListener('submit', async function (event) {
      event.preventDefault();
      clearFormErrors(form);
      errorBox.hidden = true;
      errorBox.textContent = '';

      var nameInput = dialog.querySelector('#brand-name');
      var keywordsInput = dialog.querySelector('#brand-keywords');
      var domainsInput = dialog.querySelector('#brand-domains');
      var firstInvalid = null;

      var cleanName = nameInput.value.trim();
      if (!cleanName || cleanName.length > 64 || !BRAND_NAME_RE.test(cleanName)) {
        setFieldError(nameInput, 'Brand name must be 1\u201364 characters: letters, digits, spaces, hyphens, dots and underscores.');
        firstInvalid = firstInvalid || nameInput;
      }

      var keywordList = keywordsInput.value.split(',').map(function (s) { return s.trim().toLowerCase(); }).filter(Boolean);
      var uniqueKeywords = [];
      if (keywordList.length > MAX_KEYWORDS) {
        setFieldError(keywordsInput, 'Use at most ' + MAX_KEYWORDS + ' keywords.');
        firstInvalid = firstInvalid || keywordsInput;
      }
      keywordList.forEach(function (k) {
        if (uniqueKeywords.indexOf(k) !== -1) return;
        if (!KEYWORD_RE.test(k)) {
          setFieldError(keywordsInput, '"' + k + '" is not a valid keyword. Use lowercase letters, digits, hyphens and dots (1\u201363 characters).');
          firstInvalid = firstInvalid || keywordsInput;
        } else {
          uniqueKeywords.push(k);
        }
      });
      if (!keywordList.length) {
        setFieldError(keywordsInput, 'Add at least one keyword.');
        firstInvalid = firstInvalid || keywordsInput;
      }

      var domainInputs = domainsInput.value.split(',').map(function (s) { return s.trim(); }).filter(Boolean);
      var uniqueDomains = [];
      if (domainInputs.length > MAX_DOMAINS) {
        setFieldError(domainsInput, 'Use at most ' + MAX_DOMAINS + ' official domains.');
        firstInvalid = firstInvalid || domainsInput;
      }
      domainInputs.forEach(function (raw) {
        var normalized = normalizeDomain(raw);
        if (!normalized) {
          setFieldError(domainsInput, '"' + raw + '" is not a valid domain. Enter a bare domain, for example acme.com.');
          firstInvalid = firstInvalid || domainsInput;
        } else if (uniqueDomains.indexOf(normalized) === -1) {
          uniqueDomains.push(normalized);
        }
      });
      if (!domainInputs.length) {
        setFieldError(domainsInput, 'Add at least one official domain.');
        firstInvalid = firstInvalid || domainsInput;
      }

      if (firstInvalid) {
        firstInvalid.focus();
        return;
      }

      var original = submit.innerHTML;
      busy = true;
      submit.disabled = true;
      submit.classList.add('is-loading');
      submit.innerHTML = '<span class="spinner" aria-hidden="true"></span>Saving';

      try {
        var payload = { name: cleanName, keywords: uniqueKeywords, official_domains: uniqueDomains };
        var result;
        if (isEdit) {
          result = await api('/brands/' + enc(brand.id), { method: 'PATCH', body: payload });
        } else {
          result = await api('/brands', { method: 'POST', body: payload });
        }
        state.brands = null;
        close();
        toast(isEdit ? 'Brand updated.' : 'Brand added.', 'success');
        if (!isEdit && result && result.id !== undefined && result.id !== null) {
          go('#/brands/' + enc(result.id));
        } else {
          route();
        }
      } catch (err) {
        busy = false;
        errorBox.innerHTML = icon('i-alert') + '<span>' + esc(err.message || 'Could not save the brand.') + '</span>';
        errorBox.hidden = false;
        if (submit.isConnected) {
          submit.disabled = false;
          submit.classList.remove('is-loading');
          submit.innerHTML = original;
        }
      }
    });

    dialog.showModal();
    var nameField = dialog.querySelector('#brand-name');
    if (nameField) nameField.focus();
  }

  function normalizeDomain(raw) {
    var value = String(raw || '').trim().toLowerCase();
    if (!value) return null;
    if (value.indexOf('://') !== -1) {
      try {
        var url = new URL(value);
        value = url.hostname;
      } catch (e) {
        return null;
      }
    }
    value = value.replace(/\.$/, '');
    if (!value || value.length > 253) return null;
    var labels = value.split('.');
    if (labels.length < 2) return null;
    for (var i = 0; i < labels.length; i++) {
      if (!/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(labels[i])) return null;
    }
    if (!/^[a-z0-9-]{2,63}$/.test(labels[labels.length - 1])) return null;
    return value;
  }

  /* ------------------------------------------------------------------ */
  /* Toasts + clipboard                                                 */
  /* ------------------------------------------------------------------ */

  function toast(message, kind) {
    var root = document.getElementById('toasts');
    if (!root) return;
    var el = document.createElement('div');
    el.className = 'toast' + (kind === 'error' ? ' toast-error' : kind === 'success' ? ' toast-success' : '');
    el.textContent = message;
    root.appendChild(el);
    setTimeout(function () {
      el.style.opacity = '0';
      el.style.transition = 'opacity 0.2s ease';
      setTimeout(function () { el.remove(); }, 240);
    }, 4800);
  }

  async function copyText(text) {
    try {
      if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch (e) { /* fall back */ }
    var area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    var ok = false;
    try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
    area.remove();
    return ok;
  }

  /* ------------------------------------------------------------------ */
  /* Actions                                                            */
  /* ------------------------------------------------------------------ */

  async function withButtonLoading(button, fn) {
    var original = button.innerHTML;
    button.disabled = true;
    button.classList.add('is-loading');
    button.innerHTML = '<span class="spinner" aria-hidden="true"></span>Working';
    try {
      await fn();
    } catch (err) {
      if (err && err.status === 401) return;
      toast(err.message || 'The action failed.', 'error');
    } finally {
      if (button.isConnected) {
        button.disabled = false;
        button.classList.remove('is-loading');
        button.innerHTML = original;
      }
    }
  }

  function findBrand(id) {
    if (!Array.isArray(state.brands)) return null;
    return state.brands.find(function (b) { return String(b.id) === String(id); }) || null;
  }

  async function reviewFinding(button) {
    var id = button.getAttribute('data-id');
    var domain = button.getAttribute('data-domain') || 'this domain';
    var verdict = button.getAttribute('data-verdict');
    var benign = verdict === 'benign';

    var body = '<p><span class="domain-lg">' + esc(domain) + '</span></p>' +
      '<p style="margin-top:12px">' + (benign
        ? 'Marking this candidate benign adds the domain to your allowlist. It will not alert again, and the decision stays visible on the finding.'
        : 'This records the finding as confirmed impersonation. Horus does not contact the registrar, host or any third party. Use the IOC export if you need to file.') + '</p>' +
      (benign ? '<div class="modal-note">This suppresses future alerts for the domain. It does not delete the finding or its evidence.</div>' : '');

    var ok = await openActionModal({
      title: benign ? 'Mark as benign' : 'Confirm impersonation',
      subtitle: domain,
      bodyHtml: body,
      confirmLabel: benign ? 'Mark benign \u2014 never alert' : 'Confirm impersonation',
      danger: false,
      action: async function () {
        await api('/findings/' + enc(id) + '/review', { method: 'POST', body: { verdict: verdict } });
      }
    });

    if (ok) {
      toast(benign ? 'Marked benign. The domain will not alert again.' : 'Marked confirmed.', 'success');
      route();
    }
  }

  async function deleteBrand(button) {
    var id = button.getAttribute('data-id');
    var name = button.getAttribute('data-name') || 'this brand';
    var ok = await openActionModal({
      title: 'Delete brand',
      subtitle: name,
      bodyHtml: '<p>Horus will stop collecting for <strong>' + esc(name) + '</strong>. This action cannot be undone from the dashboard.</p>',
      confirmLabel: 'Delete brand',
      danger: true,
      action: async function () {
        await api('/brands/' + enc(id), { method: 'DELETE' });
      }
    });
    if (ok) {
      state.brands = null;
      toast('Brand deleted.', 'success');
      go('#/brands');
    }
  }

  async function toggleBrand(button) {
    var id = button.getAttribute('data-id');
    var wasActive = button.getAttribute('data-active') === 'true';
    await withButtonLoading(button, async function () {
      await api('/brands/' + enc(id), { method: 'PATCH', body: { is_active: !wasActive } });
      state.brands = null;
      toast(wasActive ? 'Monitoring paused.' : 'Monitoring resumed.', 'success');
      route();
    });
  }

  async function deleteChannel(button) {
    var id = button.getAttribute('data-id');
    var kind = button.getAttribute('data-kind') || 'channel';
    var ok = await openActionModal({
      title: 'Delete channel',
      subtitle: kind,
      bodyHtml: '<p>Alerts will stop being delivered to this ' + esc(kind) + ' target.</p>',
      confirmLabel: 'Delete channel',
      danger: true,
      action: async function () {
        await api('/channels/' + enc(id), { method: 'DELETE' });
      }
    });
    if (ok) {
      toast('Channel removed.', 'success');
      route();
    }
  }

  async function openAbuseReportModal(button) {
    var id = button.getAttribute('data-id');
    var domain = button.getAttribute('data-domain') || 'this domain';
    await withButtonLoading(button, async function () {
      var data = await api('/findings/' + enc(id) + '/abuse-report');
      var abuseEmail = data && data.abuse_email ? String(data.abuse_email).trim() : '';
      var registrar = data && data.registrar ? String(data.registrar).trim() : '';
      var reportText = data && data.report_text ? String(data.report_text) : '';

      var dialogId = 'abuse-modal-title-' + (++dialogSeq);
      var dialog = document.createElement('dialog');
      dialog.className = 'modal';
      dialog.setAttribute('aria-labelledby', dialogId);
      dialog.innerHTML =
        '<div class="modal-head">' +
        '<div><h2 id="' + dialogId + '">Abuse &amp; takedown report</h2>' +
        '<p>' + esc(domain) + (registrar ? ' \u00b7 ' + esc(registrar) : '') + '</p></div>' +
        '<button class="icon-btn" type="button" data-close aria-label="Close dialog">' + icon('i-close') + '</button>' +
        '</div>' +
        '<div class="modal-body">' +
        '<div class="abuse-meta">' +
        '<span>Registrar abuse contact:</span> ' +
        (abuseEmail
          ? '<a class="abuse-mailto" href="mailto:' + esc(abuseEmail) + '?subject=' + enc('Abuse report — ' + domain) + '&body=' + enc(reportText) + '">' + esc(abuseEmail) + '</a>'
          : '<span class="muted">Unavailable in RDAP</span>') +
        '</div>' +
        '<textarea class="textarea abuse-pre" readonly aria-label="Generated abuse report">' + esc(reportText) + '</textarea>' +
        '</div>' +
        '<div class="modal-actions">' +
        '<button class="btn btn-ghost" type="button" data-close>Close</button>' +
        '<button class="btn btn-primary" type="button" data-copy-report>' + icon('i-copy') + 'Copy report</button>' +
        '</div>';

      document.getElementById('modal-root').appendChild(dialog);
      function close() {
        try { dialog.close(); } catch (e) { /* noop */ }
        dialog.remove();
      }
      dialog.addEventListener('close', close);
      dialog.addEventListener('click', function (event) {
        if (event.target === dialog || event.target.closest('[data-close]')) close();
        if (event.target.closest('[data-copy-report]')) {
          copyText(reportText).then(function (ok) {
            toast(ok ? 'Abuse report copied.' : 'Copy failed.', ok ? 'success' : 'error');
          });
        }
      });
      dialog.showModal();
      var copyBtn = dialog.querySelector('[data-copy-report]');
      if (copyBtn) copyBtn.focus();
    });
  }

  async function testChannel(button) {
    var id = button.getAttribute('data-id');
    var card = button.closest('.channel-card');
    var result = card ? card.querySelector('.channel-test-result') : null;
    var original = button.innerHTML;

    button.disabled = true;
    button.classList.add('is-loading');
    button.innerHTML = '<span class="spinner" aria-hidden="true"></span>Testing';
    if (result) {
      result.className = 'channel-test-result';
      result.textContent = 'Sending test\u2026';
    }

    try {
      var res = await api('/channels/' + enc(id) + '/test', { method: 'POST' });
      var ok = !!(res && res.ok === true);
      var detail = shortDetail(res && res.detail, 240);
      if (ok && detail.toLowerCase() === 'sent') detail = '';
      if (result) {
        result.className = 'channel-test-result ' + (ok ? 'ok' : 'fail');
        result.textContent = (ok ? 'Test delivered.' : 'Test failed.') + (detail ? ' ' + detail : '');
      }
      if (ok && card) {
        var metaSpans = card.querySelectorAll('.channel-meta span');
        if (metaSpans.length) metaSpans[metaSpans.length - 1].textContent = 'Last test just now';
      }
      toast(ok ? 'Test delivered.' : ('Test failed.' + (detail ? ' ' + detail : '')), ok ? 'success' : 'error');
    } catch (err) {
      if (result) {
        result.className = 'channel-test-result fail';
        result.textContent = 'Test failed. ' + err.message;
      }
      if (!err || err.status !== 401) toast(err.message || 'Test failed.', 'error');
    } finally {
      if (button.isConnected) {
        button.disabled = false;
        button.classList.remove('is-loading');
        button.innerHTML = original;
      }
    }
  }

  async function retryBoot(button) {
    var original = button.innerHTML;
    button.disabled = true;
    button.innerHTML = '<span class="spinner" aria-hidden="true"></span>Connecting';
    try {
      var me = await api('/me');
      state.me = me;
      state.bootError = null;
      state.authNotice = null;
      applyMe();
      toast('Connected. Signed in.', 'success');
      var target = state.pendingHash && isProtectedHash(state.pendingHash) ? state.pendingHash : '#/overview';
      state.pendingHash = null;
      go(target);
    } catch (err) {
      if (err && err.status === 401) {
        state.me = null;
        state.bootError = null;
        state.authNotice = null;
        applyMe();
        toast('The API is reachable. Sign in to continue.', 'success');
        route();
      } else {
        state.bootError = err.message;
        if (button.isConnected) {
          button.disabled = false;
          button.innerHTML = original;
        }
        route();
        toast(err.message || 'Still cannot reach the API.', 'error');
      }
    }
  }

  function clearAllCaches() {
    state.brands = null;
  }

  /* ------------------------------------------------------------------ */
  /* Event wiring                                                       */
  /* ------------------------------------------------------------------ */

  function bindGlobal() {
    els.view = document.getElementById('view');
    els.pageTitle = document.getElementById('page-title');
    els.crumb = document.getElementById('crumb');
    els.accountEmail = document.getElementById('account-email');
    els.accountPlan = document.getElementById('account-plan');
    els.navToggle = document.getElementById('nav-toggle');
    els.navClose = document.getElementById('nav-close');
    els.navBackdrop = document.getElementById('nav-backdrop');
    els.refreshBtn = document.getElementById('refresh-btn');
    els.announcer = document.getElementById('route-announcer');
    els.logoutBtn = document.getElementById('logout-btn');

    var skip = document.querySelector('.skip-link');
    if (skip) {
      skip.addEventListener('click', function (event) {
        event.preventDefault();
        els.view.focus();
      });
    }

    els.navToggle.addEventListener('click', function () {
      if (document.body.classList.contains('nav-open')) closeNav(true);
      else openNav();
    });
    els.navClose.addEventListener('click', function () { closeNav(true); });
    els.navBackdrop.addEventListener('click', function () { closeNav(true); });

    document.querySelectorAll('.sidebar-nav a').forEach(function (link) {
      link.addEventListener('click', function () { closeNav(false); });
    });

    els.logoutBtn.addEventListener('click', async function () {
      var original = els.logoutBtn.innerHTML;
      els.logoutBtn.disabled = true;
      els.logoutBtn.innerHTML = '<span class="spinner" aria-hidden="true"></span>Signing out';
      try {
        await api('/logout', { method: 'POST' });
        state.me = null;
        state.brands = null;
        state.pendingHash = null;
        state.authNotice = null;
        state.bootError = null;
        applyMe();
        closeNav(false);
        closeAllModals();
        toast('Signed out.', 'success');
        go('#/login');
      } catch (err) {
        if (!err || err.status !== 401) toast(err.message || 'Sign-out was not confirmed by the API.', 'error');
        if (err && err.status === 401) {
          state.me = null;
          applyMe();
          closeNav(false);
          go('#/login');
        }
      } finally {
        if (els.logoutBtn.isConnected) {
          els.logoutBtn.disabled = false;
          els.logoutBtn.innerHTML = original;
        }
      }
    });

    els.refreshBtn.addEventListener('click', function () {
      els.refreshBtn.classList.add('is-spinning');
      clearAllCaches();
      route();
      setTimeout(function () { els.refreshBtn.classList.remove('is-spinning'); }, 650);
    });

    document.addEventListener('keydown', function (event) {
      if (event.key === 'Escape' && document.body.classList.contains('nav-open')) {
        closeNav(true);
      }
    });

    window.addEventListener('resize', function () {
      if (window.innerWidth > 1100 && document.body.classList.contains('nav-open')) closeNav(false);
    });

    window.addEventListener('hashchange', function () { route(); });

    els.view.addEventListener('click', onViewClick);
    els.view.addEventListener('input', function (event) {
      if (event.target.matches('input, textarea, select')) clearFieldError(event.target);
    });
  }

  async function onViewClick(event) {
    var target = event.target.closest('[data-action]');
    if (!target) {
      var row = event.target.closest('tr[data-href]');
      if (row && !event.target.closest('a, button')) {
        go(row.getAttribute('data-href'));
      }
      return;
    }
    var action = target.getAttribute('data-action');

    if (action === 'retry-route' || action === 'refresh-route') {
      clearAllCaches();
      route();
      return;
    }
    if (action === 'overview-queue') {
      switchOverviewQueue(target.getAttribute('data-queue'));
      return;
    }
    if (action === 'retry-boot') {
      retryBoot(target);
      return;
    }
    if (action === 'toggle-password') {
      var wrap = target.closest('.input-wrap');
      var input = wrap ? wrap.querySelector('input') : null;
      if (!input) return;
      var show = input.type === 'password';
      input.type = show ? 'text' : 'password';
      target.textContent = show ? 'Hide' : 'Show';
      target.setAttribute('aria-pressed', show ? 'true' : 'false');
      target.setAttribute('aria-label', (show ? 'Hide' : 'Show') + ' password');
      return;
    }
    if (action === 'add-brand') {
      if (Array.isArray(state.brands) && state.brands.length >= MAX_BRANDS) {
        toast('The five-brand MVP limit has been reached.', 'error');
        return;
      }
      openBrandForm(null);
      return;
    }
    if (action === 'edit-brand') {
      var brand = findBrand(target.getAttribute('data-id'));
      if (!brand) {
        toast('Reload the view before editing this brand.', 'error');
        return;
      }
      openBrandForm(brand);
      return;
    }
    if (action === 'delete-brand') {
      deleteBrand(target);
      return;
    }
    if (action === 'toggle-brand') {
      toggleBrand(target);
      return;
    }
    if (action === 'export') {
      exportBrand(target.getAttribute('data-brand'), target.getAttribute('data-format'), target);
      return;
    }
    if (action === 'copy-domain') {
      var value = target.getAttribute('data-value') || '';
      var ok = await copyText(value);
      toast(ok ? 'Domain copied.' : 'Copy failed. Select the domain text manually.', ok ? 'success' : 'error');
      return;
    }
    if (action === 'review') {
      reviewFinding(target);
      return;
    }
    if (action === 'abuse-report') {
      openAbuseReportModal(target);
      return;
    }
    if (action === 'test-channel') {
      testChannel(target);
      return;
    }
    if (action === 'delete-channel') {
      deleteChannel(target);
      return;
    }
    if (action === 'sort') {
      var p = state.viewParams || readFindingsParams(new URLSearchParams());
      var key = target.getAttribute('data-key');
      var order = p.sort === key && p.order === 'desc' ? 'asc' : 'desc';
      go(buildFindingsHash({
        brand: p.brand, status: p.status, page: 1,
        perPage: p.perPage, sort: key, order: order
      }));
      return;
    }
    if (action === 'clear-filters') {
      go('#/findings');
      return;
    }
  }

  /* ------------------------------------------------------------------ */
  /* Start                                                              */
  /* ------------------------------------------------------------------ */

  function failSafe(err) {
    try { console.error('Horus failed to start:', err); } catch (e) { /* noop */ }
    state.ready = true;
    state.me = null;
    state.bootError = 'The dashboard hit an unexpected error and could not start. ' +
      (err && err.message ? err.message : 'Reload the page to try again.');
    document.body.dataset.mode = 'auth';
    try { renderAuth('login'); } catch (e) { /* keep the shell visible */ }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', function () {
      boot().catch(failSafe);
    });
  } else {
    boot().catch(failSafe);
  }
})();
