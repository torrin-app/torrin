# torrin-cdn-worker

Lazy, chunked pull-through CDN in front of the stream origin, backed by R2.

## How it works
A playback request comes in on `cdn.torrin.app` with the usual signed URL. The
Worker maps the requested byte range to fixed-size chunks (`CHUNK_SIZE`). Each
chunk is served from R2 on a hit, or fetched once from the origin stream service
and written to R2 on a miss. Serving is backpressured, so an open-ended range
only pulls chunks as the player actually plays them; bail early and we never
fetched the rest. When a chunk is served, the next one is prefetched in the
background (the watermark), so playback doesn't stall at a boundary. A seek is
just a miss on a different chunk.

Net: R2 holds only the bytes people watch, egress is $0, and repeat/popular
views are served straight from the edge without touching the origin.

## Pieces
- `src/index.js` - entry: edge signature check, size lookup, range -> 200/206/416.
- `src/chunks.js` - range<->chunk math and the backpressured, prefetching body.
- `src/origin.js` - authenticated chunk/meta pulls from the stream origin.

## Setup
1. `npm i -g wrangler` (or `npx wrangler`).
2. Create the bucket + lifecycle (auto-expire idle chunks, match eviction TTL):
   ```
   wrangler r2 bucket create torrin-cdn-cache
   wrangler r2 bucket lifecycle add torrin-cdn-cache --expire-days 45
   ```
3. Edge auth secret (optional but recommended). Must be the SAME key bytes the
   Go stream service signs with. If the Go side hex-decodes its key, hex-decode
   here too; otherwise pass the raw string:
   ```
   wrangler secret put SIGNING_KEY
   ```
   Unset = Worker skips the edge check and relies on the origin's own 403.
4. Point `ORIGIN` (in `wrangler.toml`) at the stream service. Keep it private
   via a CF Tunnel or an allowlisted internal hostname so only the Worker reaches it.
5. `wrangler deploy`, then add the `cdn.torrin.app` custom domain in the dashboard.

## Tuning
- `CHUNK_SIZE` (bytes, default 16MiB) - bigger = fewer R2 writes/Worker calls but
  more over-fetch when someone bails. 8-32MiB is the sane band.
- `PREFETCH` - `1` to read one chunk ahead, `0` to disable.

## Cost shape
Storage is proportional to watched bytes (not file size). The line item to watch
is Worker requests + R2 Class-A writes, not egress (egress is free). Larger
chunks and CF's edge cache in front of hot chunks keep both down.
