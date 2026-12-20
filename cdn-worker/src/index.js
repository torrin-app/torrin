import { fetchMeta } from "./origin.js";
import { parseRange, rangeBody } from "./chunks.js";

export default {
  async fetch(request, env, ctx) {
    env.chunkSize = Number(env.CHUNK_SIZE);
    const url = new URL(request.url);

    if (url.pathname === "/health") {
      return new Response("ok", { status: 200, headers: { "Cache-Control": "no-store" } });
    }

    if (request.method === "OPTIONS") return cors(new Response(null, { status: 204 }));
    if (request.method !== "GET" && request.method !== "HEAD") {
      return new Response("method not allowed", { status: 405 });
    }

    const auth = await verify(env, url);
    if (!auth.ok) return new Response(auth.msg, { status: auth.status });

    const pathKey = decodeURIComponent(url.pathname.replace(/^\//, ""));
    const meta = await resolveMeta(env, ctx, url, pathKey);
    if (!meta) return new Response("not found", { status: 404 });

    const base = { "Accept-Ranges": "bytes", "Content-Type": meta.contentType };
    if (request.method === "HEAD") {
      return cors(new Response(null, { status: 200, headers: { ...base, "Content-Length": String(meta.size) } }));
    }

    const rng = parseRange(request.headers.get("Range"), meta.size);
    if (rng && rng.unsatisfiable) {
      return cors(new Response("range not satisfiable", {
        status: 416, headers: { ...base, "Content-Range": `bytes */${meta.size}` },
      }));
    }

    const start = rng ? rng.start : 0;
    const end = rng ? rng.end : meta.size - 1;
    const headers = { ...base, "Content-Length": String(end - start + 1) };
    let status = 200;
    if (rng) {
      headers["Content-Range"] = `bytes ${start}-${end}/${meta.size}`;
      status = 206;
    }
    const body = rangeBody(env, ctx, url, pathKey, start, end, meta.size, meta);
    return cors(new Response(body, { status, headers }));
  },
};

async function resolveMeta(env, ctx, url, pathKey) {
  const key = `${pathKey}/meta`;
  const cached = await env.CACHE.head(key);
  if (cached && cached.customMetadata?.size) {
    return { size: Number(cached.customMetadata.size), contentType: cached.customMetadata.ct || "application/octet-stream" };
  }
  const meta = await fetchMeta(env, url);
  if (!meta) return null;
  ctx.waitUntil(env.CACHE.put(key, "", { customMetadata: { size: String(meta.size), ct: meta.contentType } }));
  return meta;
}

async function verify(env, url) {
  if (!env.SIGNING_KEY) return { ok: true };
  const q = url.searchParams;
  const expires = q.get("expires"), sig = q.get("sig"), user = q.get("u") || "";
  if (!expires || !sig) return { ok: false, status: 401, msg: "missing signature parameters" };
  if (Math.floor(Date.now() / 1000) > Number(expires)) return { ok: false, status: 401, msg: "link expired" };
  const path = decodeURIComponent(url.pathname.replace(/^\//, ""));
  const msg = user ? `${path}:${expires}:${user}` : `${path}:${expires}`;
  if (!(await hmacEqual(env.SIGNING_KEY, msg, sig))) return { ok: false, status: 403, msg: "invalid signature" };
  return { ok: true };
}

async function hmacEqual(secret, msg, hexSig) {
  const key = await crypto.subtle.importKey(
    "raw", new TextEncoder().encode(secret), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const mac = new Uint8Array(await crypto.subtle.sign("HMAC", key, new TextEncoder().encode(msg)));
  const want = hexToBytes(hexSig);
  if (!want || want.length !== mac.length) return false;
  let diff = 0;
  for (let i = 0; i < mac.length; i++) diff |= mac[i] ^ want[i];
  return diff === 0;
}

function hexToBytes(hex) {
  if (hex.length % 2) return null;
  const out = new Uint8Array(hex.length / 2);
  for (let i = 0; i < out.length; i++) {
    const b = parseInt(hex.substr(i * 2, 2), 16);
    if (Number.isNaN(b)) return null;
    out[i] = b;
  }
  return out;
}

function cors(res) {
  res.headers.set("Access-Control-Allow-Origin", "*");
  res.headers.set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges");
  return res;
}
