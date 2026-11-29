/* horus_ — motion.
   - header spectrum follows the pointer (same behaviour as f3nri.com)
   - sections reveal on first view
   - the how-it-works pipeline runs on a requestAnimationFrame timeline, so it
     is immune to background-tab setTimeout throttling and pauses cleanly when
     the tab is hidden. Static under prefers-reduced-motion.
   No frameworks. */
(function () {
  "use strict";

  var reduce = window.matchMedia("(prefers-reduced-motion: reduce)");
  var STATIC = /(?:^|[?&])static=1(?:&|$)/.test(location.search);

  /* ---- header spectrum ---- */
  var bar = document.querySelector("[data-spectrum]");
  var glow = bar && bar.querySelector(".spectrum__glow");
  var fine = window.matchMedia("(hover: hover) and (prefers-reduced-motion: no-preference)");

  if (bar && glow && fine.matches) {
    var style = getComputedStyle(glow);
    var breath = Number.parseFloat(style.getPropertyValue("--spectrum-breath")) || 0.04;
    var period = Number.parseFloat(style.getPropertyValue("--spectrum-breath-period")) || 3200;
    var bloom = Number.parseFloat(style.getPropertyValue("--spectrum-bloom")) || 0.3;
    var x = 0, target = 0, vel = 0, entered = 0, last = performance.now(), raf = 0;

    var tick = function (now) {
      var dt = Math.min((now - last) / 1000, 0.05);
      last = now;
      var diff = target - x;
      vel += (diff * 170 - vel * 21) * dt;
      x += vel * dt;
      var since = (now - entered) / 1000;
      var scale = 1 + Math.sin((now / period) * 2 * Math.PI) * breath -
        bloom * Math.exp(-7 * since) * Math.cos(10 * since);
      var widen = 1 + Math.min(Math.abs(vel) / 200, 0.25);
      glow.style.transform =
        "translateX(" + x + "px) translateX(-50%) scaleX(" + (widen * scale) + ") scaleY(" + (1 / Math.sqrt(scale)) + ")";
      raf = Math.abs(diff) > 0.3 || Math.abs(vel) > 0.3 || bar.matches(":hover")
        ? requestAnimationFrame(tick)
        : 0;
    };

    var measure = function (ev) {
      var rect = bar.getBoundingClientRect();
      target = ev.clientX - rect.left;
    };

    bar.addEventListener("pointerenter", function (ev) {
      if (ev.pointerType !== "mouse") return;
      measure(ev);
      x = target;
      vel = 0;
      entered = performance.now();
      bar.classList.add("is-lit");
      if (!raf) raf = requestAnimationFrame(tick);
    });

    bar.addEventListener("pointermove", function (ev) {
      if (ev.pointerType !== "mouse") return;
      measure(ev);
      if (!raf) raf = requestAnimationFrame(tick);
    });

    bar.addEventListener("pointerleave", function () {
      bar.classList.remove("is-lit");
    });
  }

  /* ---- mobile menu: close on navigation or outside tap ---- */
  var menu = document.querySelector(".menu");
  if (menu) {
    menu.addEventListener("click", function (ev) {
      if (ev.target.closest("a")) menu.removeAttribute("open");
    });
    document.addEventListener("click", function (ev) {
      if (menu.open && !menu.contains(ev.target)) menu.removeAttribute("open");
    });
    document.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape") menu.removeAttribute("open");
    });
  }

  /* ---- scroll reveal ---- */
  var nodes = document.querySelectorAll(".reveal");
  if (nodes.length) {
    if (reduce.matches || !("IntersectionObserver" in window) || STATIC) {
      nodes.forEach(function (n) { n.classList.add("is-in"); });
    } else {
      var io = new IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          if (!entry.isIntersecting) return;
          entry.target.classList.add("is-in");
          io.unobserve(entry.target);
        });
      }, { rootMargin: "0px 0px -8% 0px", threshold: 0.12 });
      nodes.forEach(function (n) { io.observe(n); });
    }
  }

  /* ---- pipeline illustration ----
     Decorative (aria-hidden in markup); the four step cards carry the real
     information. A rAF timeline drives the whole loop. */
  var pipeline = document.querySelector("[data-pipeline]");
  if (!pipeline) return;

  var psteps = Array.prototype.slice.call(pipeline.querySelectorAll(".pstep"));
  var linesEl = pipeline.querySelector("[data-console]");
  var stateEl = pipeline.querySelector("[data-state]");
  if (!linesEl || !stateEl || psteps.length !== 4) return;

  function addLine(label, text) {
    var li = document.createElement("li");
    li.className = "cline cline--" + label;
    var b = document.createElement("b");
    b.textContent = label;
    li.appendChild(b);
    li.appendChild(document.createTextNode(" " + text));
    linesEl.appendChild(li);
    requestAnimationFrame(function () { li.classList.add("is-in"); });
  }

  function setStep(n) {
    psteps.forEach(function (s, idx) {
      s.classList.toggle("is-active", idx === n);
      if (idx < n) s.classList.add("is-done");
    });
  }

  function resetVisuals() {
    linesEl.textContent = "";
    psteps.forEach(function (s) { s.classList.remove("is-active", "is-done"); });
    stateEl.textContent = "listening";
  }

  if (reduce.matches || STATIC) {
    if (STATIC) document.documentElement.classList.add("capture");
    psteps.forEach(function (s) { s.classList.add("is-done"); });
    stateEl.textContent = "sent";
    addLine("ct", "new certificate \u00b7 acme-secure-login.example");
    addLine("nrd", "339,062 domains filtered \u00b7 1 keyword match");
    addLine("dns", "203.0.113.7 \u00b7 A record");
    addLine("http", "200 \u00b7 \u201cAcme Secure Login\u201d \u00b7 TLS issued 1 day ago");
    addLine("score", "67 / 100 \u00b7 keyword+10 title+15 http+15 dns+10 perm+8 tls+8 content+1");
    addLine("alert", "telegram \u00b7 evidence attached \u00b7 delivered");
    return;
  }

  /* timeline, ms from loop start */
  var LOOP_MS = 11200;
  var EVENTS = [
    { at: 0, run: function () { setStep(0); stateEl.textContent = "listening"; } },
    { at: 450, run: function () { addLine("ct", "new certificate \u00b7 acme-secure-login.example"); } },
    { at: 900, run: function () { addLine("nrd", "339,062 domains filtered \u00b7 1 keyword match"); } },

    { at: 1850, run: function () { setStep(1); stateEl.textContent = "verifying"; } },
    { at: 2300, run: function () { addLine("dns", "203.0.113.7 \u00b7 A record"); } },
    { at: 2750, run: function () { addLine("http", "200 \u00b7 \u201cAcme Secure Login\u201d \u00b7 TLS issued 1 day ago"); } },

    { at: 3750, run: function () { setStep(2); stateEl.textContent = "scoring"; } },
    { at: 4150, run: function () {
      addLine("score", "67 / 100 \u00b7 keyword+10 title+15 http+15 dns+10 perm+8 tls+8 content+1");
    } },

    { at: 5550, run: function () { setStep(3); stateEl.textContent = "sent"; } },
    { at: 5950, run: function () { addLine("alert", "telegram \u00b7 evidence attached \u00b7 delivered"); } },

    { at: LOOP_MS - 900, run: function () { resetVisuals(); } }
  ];

  var t0 = 0;
  var cursor = 0;
  var running = false;
  var lastFrame = 0;

  function frame(now) {
    if (document.hidden) { running = false; return; }
    if (!t0) { t0 = now; }
    if (lastFrame && now - lastFrame > 3000) { t0 = now - 900; cursor = 0; resetVisuals(); }
    lastFrame = now;
    var t = now - t0;
    while (cursor < EVENTS.length && t >= EVENTS[cursor].at) {
      EVENTS[cursor].run();
      cursor += 1;
    }
    if (t >= LOOP_MS) {
      t0 = now;
      cursor = 0;
      resetVisuals();
    }
    requestAnimationFrame(frame);
  }

  function begin() {
    if (running) return;
    running = true;
    t0 = 0;
    cursor = 0;
    lastFrame = 0;
    resetVisuals();
    requestAnimationFrame(frame);
  }

  document.addEventListener("visibilitychange", function () {
    if (!document.hidden) begin();
  });
  begin();
})();
