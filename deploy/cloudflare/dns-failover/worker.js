// Cloudflare Worker in front of the DNS public host (`/dns-query*` route).
//
// iOS managed DNS has no client-side circuit breaker: when the Vidi origin is
// unreachable every lookup fails. This Worker forwards each DoH request to the
// origin unchanged and, only when the origin is unreachable or answers 5xx,
// resolves the same DNS message through a fallback DoH resolver instead.
//
// 4xx responses (bad or revoked credential, malformed query) and 429 are
// always returned as-is, so an outage never unlocks DNS for removed devices.
// The device credential in the path is never sent to the fallback resolver
// and never logged.

export const DEFAULT_FALLBACK_URL = "https://family.cloudflare-dns.com/dns-query";
export const DEFAULT_ORIGIN_TIMEOUT_MS = 2500;
export const DEFAULT_BREAKER_OPEN_MS = 30_000;
// Consecutive unreachable results before the breaker opens. One slow or lost
// query used to send every iPad on the isolate to the fallback for 30 s, which
// skipped Vidi filtering and left gaps in DNS activity while Vidi was fine.
export const DEFAULT_BREAKER_THRESHOLD = 3;

const DNS_MESSAGE = "application/dns-message";
const MAX_BODY_BYTES = 64 * 1024;

// Statuses meaning Cloudflare could not reach the origin at all. Only these
// (and network errors/timeouts) open the per-isolate breaker; an origin 502 or
// 503 for a single query falls back for that query only, so one client cannot
// switch off filtering for everyone sharing the isolate.
const UNREACHABLE_STATUSES = new Set([520, 521, 522, 523, 524, 525, 526, 530]);

export function createHandler(options = {}) {
  const fetchImpl = options.fetch ?? ((...args) => fetch(...args));
  const now = options.now ?? (() => Date.now());
  const fallbackUrl = options.fallbackUrl ?? DEFAULT_FALLBACK_URL;
  const timeoutMs = options.originTimeoutMs ?? DEFAULT_ORIGIN_TIMEOUT_MS;
  const breakerOpenMs = options.breakerOpenMs ?? DEFAULT_BREAKER_OPEN_MS;
  const breakerThreshold = options.breakerThreshold ?? DEFAULT_BREAKER_THRESHOLD;
  let breakerOpenUntil = 0;
  let failures = 0;

  function originUnreachable() {
    failures += 1;
    if (failures >= breakerThreshold) {
      breakerOpenUntil = now() + breakerOpenMs;
      failures = 0;
    }
  }

  async function resolveViaFallback(method, query, body) {
    const target = new URL(fallbackUrl);
    const init = { method, headers: { accept: DNS_MESSAGE } };
    if (method === "GET") {
      target.searchParams.set("dns", query);
    } else {
      init.headers["content-type"] = DNS_MESSAGE;
      init.body = body;
    }
    let upstream;
    try {
      upstream = await fetchImpl(target.toString(), init);
    } catch {
      return new Response("fallback resolver unavailable", { status: 502, headers: noStore() });
    }
    const headers = noStore();
    headers.set("content-type", upstream.headers.get("content-type") ?? DNS_MESSAGE);
    headers.set("x-vidi-dns-fallback", "1");
    return new Response(upstream.body, { status: upstream.status, headers });
  }

  return async function handle(request) {
    const url = new URL(request.url);
    const method = request.method.toUpperCase();
    if (!url.pathname.startsWith("/dns-query") || (method !== "GET" && method !== "POST")) {
      return fetchImpl(request);
    }

    const query = url.searchParams.get("dns");
    let body = null;
    if (method === "POST") {
      body = await request.arrayBuffer();
      if (body.byteLength === 0 || body.byteLength > MAX_BODY_BYTES) {
        return new Response("invalid dns message", { status: 400, headers: noStore() });
      }
    } else if (!query) {
      // Nothing to fall back with; let the origin answer (or fail) as before.
      return fetchImpl(request);
    }

    if (now() < breakerOpenUntil) {
      return resolveViaFallback(method, query, body);
    }

    const originRequest = new Request(request.url, {
      method,
      headers: request.headers,
      body: method === "POST" ? body : undefined,
      signal: AbortSignal.timeout(timeoutMs),
    });
    let response;
    try {
      response = await fetchImpl(originRequest);
    } catch {
      originUnreachable();
      return resolveViaFallback(method, query, body);
    }
    if (response.status < 500) {
      failures = 0;
      return response;
    }
    if (UNREACHABLE_STATUSES.has(response.status)) {
      originUnreachable();
    }
    return resolveViaFallback(method, query, body);
  };
}

function noStore() {
  return new Headers({ "cache-control": "no-store" });
}

const handle = createHandler();

export default {
  fetch(request) {
    return handle(request);
  },
};
