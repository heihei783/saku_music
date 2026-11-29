#!/usr/bin/env node
/* ============================================================================
   webui 预览服务器（零依赖）
   ----------------------------------------------------------------------------
   设计评审时不必先起 Go 网关：这个脚本把 internal/httpapi/webui 当静态根目录，
   把 / 与 /studio 都指向 studio.html。没有 /healthz，所以前端会自动进入演示数据
   模式（右上角会显示 "演示数据"，不会冒充真实接口）。

   用法：
     node scripts/webui-preview.mjs            # http://127.0.0.1:4599
     node scripts/webui-preview.mjs 8088       # 指定端口
   ========================================================================== */
import { createServer } from "node:http";
import { readFile, stat } from "node:fs/promises";
import { extname, join, normalize, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = fileURLToPath(new URL(".", import.meta.url));
const ROOT = resolve(HERE, "..", "internal", "httpapi", "webui");
const PORT = Number(process.argv[2] || 4599);

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".webp": "image/webp",
  ".ico": "image/x-icon",
};

async function resolveFile(pathname) {
  if (pathname === "/" || pathname === "/studio" || pathname === "/studio/") {
    return join(ROOT, "studio.html");
  }
  const clean = normalize(decodeURIComponent(pathname)).replace(/^(\.\.[/\\])+/, "");
  const target = join(ROOT, clean);
  if (!target.startsWith(ROOT)) return null;
  return target;
}

const server = createServer(async (req, res) => {
  const url = new URL(req.url || "/", "http://localhost");
  try {
    const file = await resolveFile(url.pathname);
    if (!file) {
      res.writeHead(403).end("forbidden");
      return;
    }
    const info = await stat(file).catch(() => null);
    if (!info || !info.isFile()) {
      res.writeHead(404, { "content-type": "application/json; charset=utf-8" });
      res.end(JSON.stringify({ error: { code: "not_found", message: "预览服务器没有这个文件：" + url.pathname } }));
      return;
    }
    const body = await readFile(file);
    res.writeHead(200, {
      "content-type": TYPES[extname(file)] || "application/octet-stream",
      "cache-control": "no-cache",
      "content-length": body.length,
    });
    res.end(body);
  } catch (err) {
    res.writeHead(500, { "content-type": "text/plain; charset=utf-8" });
    res.end("preview error: " + err.message);
  }
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`saku studio preview → http://127.0.0.1:${PORT}/  (root: ${ROOT})`);
});
