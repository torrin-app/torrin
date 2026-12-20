import { fetchChunk } from "./origin.js";

// Dedup concurrent fetches of the same chunk (prefetch racing the read, or two
// viewers hitting a cold chunk) so origin is pulled once per chunk.
const inflight = new Map();

export function chunkKey(pathKey, idx) {
  return `${pathKey}/c${idx}`;
}

// Parse a single "bytes=a-b" / "bytes=a-" / "bytes=-n" range against total.
// Returns {start,end} inclusive, or null (no/garbled range -> full body),
// or {unsatisfiable:true}.
export function parseRange(header, total) {
  if (!header || !header.startsWith("bytes=")) return null;
  const spec = header.slice(6);
  if (spec.includes(",")) return null; // multi-range: fall back to full
  const [a, b] = spec.split("-");
  let start, end;
  if (a === "") {
    const n = Number(b);
    if (!Number.isFinite(n) || n <= 0) return { unsatisfiable: true };
    start = Math.max(0, total - n);
    end = total - 1;
  } else {
    start = Number(a);
    end = b === "" || b === undefined ? total - 1 : Number(b);
  }
  if (!Number.isFinite(start) || !Number.isFinite(end) || start > end) return { unsatisfiable: true };
  if (start >= total) return { unsatisfiable: true };
  if (end >= total) end = total - 1;
  return { start, end };
}

async function loadChunk(env, ctx, url, pathKey, idx, total, meta, awaitPut = false) {
  const key = chunkKey(pathKey, idx);
  const hit = await env.CACHE.get(key);
  if (hit) return new Uint8Array(await hit.arrayBuffer());
  if (inflight.has(key)) return inflight.get(key);

  const p = (async () => {
    const start = idx * env.chunkSize;
    const end = Math.min(start + env.chunkSize, total) - 1;
    const bytes = await fetchChunk(env, url, start, end);
    if (bytes && bytes.length === end - start + 1) {
      const put = env.CACHE.put(key, bytes, { customMetadata: { size: String(total), ct: meta.contentType } });
      awaitPut ? await put : ctx.waitUntil(put);
    }
    return bytes;
  })();
  inflight.set(key, p);
  try {
    return await p;
  } finally {
    inflight.delete(key);
  }
}

// Lazy, backpressured body: a chunk is fetched only when the client actually
// pulls it, so an open-ended range never over-fetches past where they watch.
export function rangeBody(env, ctx, url, pathKey, start, end, total, meta) {
  let pos = start;
  return new ReadableStream({
    async pull(controller) {
      if (pos > end) return controller.close();
      const idx = Math.floor(pos / env.chunkSize);
      const bytes = await loadChunk(env, ctx, url, pathKey, idx, total, meta);
      if (!bytes || bytes.length === 0) return controller.error(new Error("origin chunk fetch failed"));
      const base = idx * env.chunkSize;
      const from = pos - base;
      const to = Math.min(bytes.length, end - base + 1);
      controller.enqueue(bytes.subarray(from, to));
      pos = base + to;
      if (env.PREFETCH === "1") {
        const next = idx + 1;
        if (next * env.chunkSize < total) ctx.waitUntil(prefetch(env, ctx, url, pathKey, next, total, meta));
      }
    },
  });
}

async function prefetch(env, ctx, url, pathKey, idx, total, meta) {
  if (await env.CACHE.head(chunkKey(pathKey, idx))) return;
  await loadChunk(env, ctx, url, pathKey, idx, total, meta, true);
}
