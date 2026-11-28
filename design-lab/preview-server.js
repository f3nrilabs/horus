/* Local preview server for the Horus SPA.
   Serves ../web statically and proxies /api/* to the live engine through
   Cloudflare, so the dashboard can be restyled locally with real data.
   Dev-only. Usage: node preview-server.js  (http://127.0.0.1:8099) */
"use strict";

const http = require("http");
const fs = require("fs");
const path = require("path");

const PORT = 8099;
const ROOT = path.resolve(__dirname, "..", "web");
const UPSTREAM = "https://horus.f3nri.com";

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".webp": "image/webp",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
  ".json": "application/json"
};

function proxy(req, res) {
  const chunks = [];
  req.on("data", (c) => chunks.push(c));
  req.on("end", async () => {
    try {
      const headers = { ...req.headers };
      delete headers.host;
      headers.host = "horus.f3nri.com";
      const upstream = await fetch(UPSTREAM + req.url, {
        method: req.method,
        headers,
        body: ["GET", "HEAD"].includes(req.method) ? undefined : Buffer.concat(chunks)
      });
      const out = {};
      upstream.headers.forEach((v, k) => {
        if (k === "set-cookie" || k === "content-encoding" || k === "transfer-encoding") return;
        out[k] = v;
      });
      const cookies = typeof upstream.headers.getSetCookie === "function"
        ? upstream.headers.getSetCookie()
        : [];
      // dev-only: Secure cookies cannot be stored over plain http on all browsers
      const cleaned = cookies.map((c) => c.replace(/;\s*Secure/gi, "").replace(/;\s*Domain=[^;]+/gi, ""));
      if (cleaned.length) out["set-cookie"] = cleaned;
      res.writeHead(upstream.status, out);
      res.end(Buffer.from(await upstream.arrayBuffer()));
    } catch (err) {
      res.writeHead(502, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: "upstream unreachable: " + err.message }));
    }
  });
}

http
  .createServer((req, res) => {
    if (req.url.startsWith("/api/")) return proxy(req, res);

    let urlPath = decodeURIComponent(req.url.split("?")[0]);
    if (urlPath === "/") urlPath = "/index.html";
    const file = path.normalize(path.join(ROOT, urlPath));
    if (!file.startsWith(ROOT)) {
      res.writeHead(403);
      return res.end("forbidden");
    }
    fs.readFile(file, (err, data) => {
      if (err) {
        res.writeHead(404, { "content-type": "text/html; charset=utf-8" });
        return res.end("<h1>404</h1>");
      }
      res.writeHead(200, {
        "content-type": MIME[path.extname(file).toLowerCase()] || "application/octet-stream",
        "cache-control": "no-store"
      });
      res.end(data);
    });
  })
  .listen(PORT, "127.0.0.1", () => {
    console.log("preview: http://127.0.0.1:" + PORT + "/app.html");
  });
