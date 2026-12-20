import crypto from "node:crypto";
import worker from "../src/index.js";

const CHUNK = 1024;
const TOTAL = CHUNK * 5 + 123; // 5243, last chunk partial
const CT = "video/x-matroska";
const PATH = "abc123/0/movie.mkv";
const ORIGIN = "https://origin.test";

const fileByte = (i) => i % 251;
function expected(start, end) {
  const out = new Uint8Array(end - start + 1);
  for (let i = start; i <= end; i++) out[i - start] = fileByte(i);
  return out;
}
function eqBytes(a, b) {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

let originHead = 0, originGet = 0, truncateChunk = -1;
globalThis.fetch = async (url, opts = {}) => {
  const u = new URL(url);
  if (opts.method === "HEAD") {
    originHead++;
    return new Response(null, { status: 200, headers: { "X-File-Size": String(TOTAL), "Content-Type": CT } });
  }
  originGet++;
  const m = (opts.headers?.Range || "").match(/bytes=(\d+)-(\d+)/);
  let [start, end] = [Number(m[1]), Number(m[2])];
  if (end >= TOTAL) end = TOTAL - 1;
  let out = expected(start, end);
  const idx = Math.floor(start / CHUNK);
  if (idx === truncateChunk) out = out.subarray(0, out.length - 5); // simulate short read
  return new Response(out, { status: 206 });
};

function mockCache() {
  const m = new Map();
  return {
    _m: m,
    async get(k) {
      if (!m.has(k)) return null;
      const e = m.get(k);
      return { customMetadata: e.meta, arrayBuffer: async () => e.buf.slice().buffer };
    },
    async head(k) {
      if (!m.has(k)) return null;
      return { customMetadata: m.get(k).meta };
    },
    async put(k, v, opts = {}) {
      const buf = typeof v === "string" ? new Uint8Array(0) : new Uint8Array(v);
      m.set(k, { buf, meta: opts.customMetadata || {} });
    },
  };
}

function newEnv(extra = {}) {
  return { CACHE: mockCache(), CHUNK_SIZE: String(CHUNK), ORIGIN, PREFETCH: "1", ...extra };
}
function newCtx() {
  const w = [];
  return { waitUntil: (p) => w.push(p), flush: () => Promise.all(w.splice(0)) };
}
function req(range, query = "") {
  const h = {};
  if (range) h.Range = range;
  return new Request(`https://cdn.test/${PATH}${query}`, { headers: h });
}

let pass = 0, fail = 0;
function ok(name, cond) { cond ? (pass++, console.log("PASS", name)) : (fail++, console.log("FAIL", name)); }

async function run() {
  // 1. full GET populates all chunks, body correct
  {
    originGet = originHead = 0;
    const env = newEnv(), ctx = newCtx();
    const res = await worker.fetch(req(null), env, ctx);
    const body = new Uint8Array(await res.arrayBuffer()); await ctx.flush();
    ok("full GET status 200", res.status === 200);
    ok("full GET content-length", res.headers.get("Content-Length") === String(TOTAL));
    ok("full GET body correct", eqBytes(body, expected(0, TOTAL - 1)));
    ok("full GET fetched all 6 chunks", originGet === 6);
    ok("full GET cached all chunks", [0,1,2,3,4,5].every(i => env.CACHE._m.has(`${PATH}/c${i}`)));

    // 2. replay served from R2, zero origin GET
    originGet = 0;
    const res2 = await worker.fetch(req(null), env, ctx);
    const body2 = new Uint8Array(await res2.arrayBuffer());
    ok("replay body correct", eqBytes(body2, expected(0, TOTAL - 1)));
    ok("replay zero origin fetch (R2 hit)", originGet === 0);
    ok("meta HEAD only once across 2 reqs", originHead === 1);
  }

  // 3. range 206 correctness (mid-chunk span)
  {
    const env = newEnv(), ctx = newCtx();
    const res = await worker.fetch(req("bytes=1500-3000"), env, ctx);
    const body = new Uint8Array(await res.arrayBuffer());
    ok("range status 206", res.status === 206);
    ok("range content-range", res.headers.get("Content-Range") === `bytes 1500-3000/${TOTAL}`);
    ok("range content-length", res.headers.get("Content-Length") === "1501");
    ok("range body correct", eqBytes(body, expected(1500, 3000)));
  }

  // 4. 416 past end
  {
    const env = newEnv(), ctx = newCtx();
    const res = await worker.fetch(req("bytes=99999-"), env, ctx);
    ok("416 status", res.status === 416);
    ok("416 content-range", res.headers.get("Content-Range") === `bytes */${TOTAL}`);
  }

  // 5. seek only fetches that chunk, not earlier ones
  {
    originGet = 0;
    const env = newEnv(), ctx = newCtx();
    const res = await worker.fetch(req("bytes=4100-4200"), env, ctx);
    const body = new Uint8Array(await res.arrayBuffer()); await ctx.flush();
    ok("seek body correct", eqBytes(body, expected(4100, 4200)));
    ok("seek did NOT cache earlier chunks", [0,1,2,3].every(i => !env.CACHE._m.has(`${PATH}/c${i}`)));
    ok("seek cached its own chunk (c4)", env.CACHE._m.has(`${PATH}/c4`));
    ok("prefetch warmed next chunk (c5)", env.CACHE._m.has(`${PATH}/c5`));
  }

  // 6. lazy open-ended: consume ~1500 bytes then cancel, must not fetch whole file
  {
    originGet = 0;
    const env = newEnv(), ctx = newCtx();
    const res = await worker.fetch(req("bytes=0-"), env, ctx);
    ok("open-ended status 206", res.status === 206);
    const reader = res.body.getReader();
    let got = 0;
    while (got < 1500) { const r = await reader.read(); if (r.done) break; got += r.value.length; }
    await reader.cancel(); await ctx.flush();
    ok("lazy: did not fetch all chunks", originGet < 6);
    ok("lazy: did not cache all chunks", ![2,3,4,5].every(i => env.CACHE._m.has(`${PATH}/c${i}`)));
  }

  // 7. HEAD request
  {
    const env = newEnv(), ctx = newCtx();
    const res = await worker.fetch(new Request(`https://cdn.test/${PATH}`, { method: "HEAD" }), env, ctx);
    ok("HEAD status 200", res.status === 200);
    ok("HEAD content-length", res.headers.get("Content-Length") === String(TOTAL));
    ok("HEAD no body", (await res.arrayBuffer()).byteLength === 0);
  }

  // 8. truncated origin chunk is served but NOT cached
  {
    truncateChunk = 1;
    const env = newEnv(), ctx = newCtx();
    const res = await worker.fetch(req("bytes=1024-1100"), env, ctx);
    ok("truncated chunk still serves 206", res.status === 206);
    ok("truncated chunk not cached", !env.CACHE._m.has(`${PATH}/c1`));
    truncateChunk = -1;
  }

  // 9. signature: valid / tampered / expired
  {
    const key = "s3cr3t-key";
    const exp = Math.floor(Date.now() / 1000) + 600;
    const good = crypto.createHmac("sha256", key).update(`${PATH}:${exp}`).digest("hex");
    const envS = () => newEnv({ SIGNING_KEY: key });

    let res = await worker.fetch(req("bytes=0-10", `?expires=${exp}&sig=${good}`), envS(), newCtx());
    ok("valid sig -> 206", res.status === 206);

    res = await worker.fetch(req("bytes=0-10", `?expires=${exp}&sig=${good.slice(0,-2)}ff`), envS(), newCtx());
    ok("tampered sig -> 403", res.status === 403);

    const old = Math.floor(Date.now() / 1000) - 10;
    const oldSig = crypto.createHmac("sha256", key).update(`${PATH}:${old}`).digest("hex");
    res = await worker.fetch(req("bytes=0-10", `?expires=${old}&sig=${oldSig}`), envS(), newCtx());
    ok("expired link -> 401", res.status === 401);
  }

  console.log(`\n${pass} passed, ${fail} failed`);
  process.exit(fail ? 1 : 0);
}
run();
