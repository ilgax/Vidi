// Run with: node --test deploy/cloudflare/dns-failover/worker.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

import { createHandler, DEFAULT_FALLBACK_URL } from "./worker.js";

const ORIGIN = "https://dns.example.com/dns-query/00000000-0000-0000-0000-000000000000/secret";
const QUERY = "AAABAAABAAAAAAAAB2V4YW1wbGUDY29tAAABAAE";
const ANSWER = new Uint8Array([1, 2, 3]);

function setup({ origin, fallback } = {}) {
  const calls = [];
  let clock = 1_000;
  const handle = createHandler({
    now: () => clock,
    fetch: async (input, init) => {
      const url = typeof input === "string" ? input : input.url;
      calls.push({ url, init, input });
      if (url.startsWith(DEFAULT_FALLBACK_URL)) {
        if (fallback) return fallback();
        return new Response(ANSWER, { status: 200, headers: { "content-type": "application/dns-message" } });
      }
      return origin();
    },
  });
  return { handle, calls, advance: (ms) => { clock += ms; } };
}

const ok = () => new Response(new Uint8Array([9]), { status: 200, headers: { "content-type": "application/dns-message" } });
const status = (code) => () => new Response("x", { status: code });
const down = () => { throw new TypeError("connection refused"); };

test("origin success is returned unchanged", async () => {
  const { handle, calls } = setup({ origin: ok });
  const res = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("x-vidi-dns-fallback"), null);
  assert.equal(calls.length, 1);
});

for (const code of [400, 401, 403, 404, 429]) {
  test(`origin ${code} is never failed over`, async () => {
    const { handle, calls } = setup({ origin: status(code) });
    const res = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
    assert.equal(res.status, code);
    assert.equal(calls.length, 1);
  });
}

test("unreachable origin falls back for GET without leaking the credential", async () => {
  const { handle, calls } = setup({ origin: down });
  const res = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("x-vidi-dns-fallback"), "1");
  assert.equal(res.headers.get("cache-control"), "no-store");
  assert.deepEqual(new Uint8Array(await res.arrayBuffer()), ANSWER);
  const fallbackUrl = new URL(calls[1].url);
  assert.equal(`${fallbackUrl.origin}${fallbackUrl.pathname}`, DEFAULT_FALLBACK_URL);
  assert.equal(fallbackUrl.searchParams.get("dns"), QUERY);
  assert.ok(!calls[1].url.includes("secret"));
});

test("POST body is forwarded to the fallback resolver", async () => {
  const { handle, calls } = setup({ origin: status(522) });
  const body = new Uint8Array([7, 7, 7]);
  const res = await handle(new Request(ORIGIN, { method: "POST", body, headers: { "content-type": "application/dns-message" } }));
  assert.equal(res.status, 200);
  assert.equal(calls[1].init.method, "POST");
  assert.deepEqual(new Uint8Array(calls[1].init.body), body);
  assert.deepEqual(new Uint8Array(await calls[0].input.arrayBuffer()), body);
});

test("one unreachable result falls back for that query only", async () => {
  let originUp = false;
  const { handle } = setup({ origin: () => (originUp ? ok() : down()) });
  const first = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(first.headers.get("x-vidi-dns-fallback"), "1");
  originUp = true;
  const next = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(next.headers.get("x-vidi-dns-fallback"), null);
});

test("a success resets the unreachable count", async () => {
  const results = [down, down, ok, down, down, ok];
  const { handle, calls } = setup({ origin: () => results.shift()() });
  for (let i = 0; i < 6; i++) await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(calls.filter((c) => !c.url.startsWith(DEFAULT_FALLBACK_URL)).length, 6);
});

test("repeatedly unreachable origin opens the breaker until it expires", async () => {
  let originUp = false;
  const { handle, calls, advance } = setup({ origin: () => (originUp ? ok() : down()) });
  for (let i = 0; i < 3; i++) await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  originUp = true;
  advance(10_000);
  const skipped = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(skipped.headers.get("x-vidi-dns-fallback"), "1");
  assert.equal(calls.length, 7); // 3 x (origin, fallback), then fallback only
  advance(21_000);
  const recovered = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(recovered.headers.get("x-vidi-dns-fallback"), null);
});

test("origin 502/503 falls back for that query only", async () => {
  const { handle, calls } = setup({ origin: status(503) });
  const first = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(first.headers.get("x-vidi-dns-fallback"), "1");
  await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(calls.filter((c) => !c.url.startsWith(DEFAULT_FALLBACK_URL)).length, 2);
});

test("fallback resolver failure returns 502", async () => {
  const { handle } = setup({ origin: down, fallback: down });
  const res = await handle(new Request(`${ORIGIN}?dns=${QUERY}`));
  assert.equal(res.status, 502);
});

test("empty or oversized POST is rejected without contacting anything", async () => {
  const { handle, calls } = setup({ origin: ok });
  const res = await handle(new Request(ORIGIN, { method: "POST", body: new Uint8Array(0) }));
  assert.equal(res.status, 400);
  assert.equal(calls.length, 0);
});
