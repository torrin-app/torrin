// Pulls from the torrin stream origin. The incoming signed query is reused
// verbatim: the signature covers the path, not the byte range, so we can ask
// origin for any range of that path with the same sig.

export function originURL(env, url) {
  return env.ORIGIN + url.pathname + url.search;
}

export async function fetchMeta(env, url) {
  const res = await fetch(originURL(env, url), { method: "HEAD" });
  if (!res.ok) return null;
  const size = Number(res.headers.get("X-File-Size") || res.headers.get("Content-Length"));
  if (!Number.isFinite(size) || size <= 0) return null;
  return { size, contentType: res.headers.get("Content-Type") || "application/octet-stream" };
}

export async function fetchChunk(env, url, start, end) {
  const res = await fetch(originURL(env, url), { headers: { Range: `bytes=${start}-${end}` } });
  if (res.status !== 206 && res.status !== 200) return null;
  return new Uint8Array(await res.arrayBuffer());
}
