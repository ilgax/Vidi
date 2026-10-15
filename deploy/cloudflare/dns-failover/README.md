# DNS failover Worker

iPads resolve every name through Vidi's managed DoH URL
(`https://dns.umitylmz.com/dns-query/{device}/{secret}`) and their profile has
no `AllowFailover`, so when the origin is down iPads lose DNS entirely. Android
has its own circuit breaker (`DnsCircuitBreaker.kt`) and uses the panel host, so
it is not affected by this Worker.

`worker.js` sits on the `dns.umitylmz.com/dns-query*` route:

- It forwards every request to the origin unchanged.
- If the origin can't be reached (network error, 2.5 s timeout, Cloudflare 52x)
  or answers 5xx, it resolves the same DNS message through Cloudflare's family
  resolver (`family.cloudflare-dns.com`, which blocks malware and adult content)
  and marks the response `X-Vidi-DNS-Fallback: 1`.
- 4xx and 429 are always passed through, so a removed or revoked device never
  gets DNS from the fallback.
- After 3 unreachable results in a row, it skips the origin for 30 s in that
  Worker instance so lookups don't each wait for the timeout. A single slow or
  failed query, or an origin 502/503, only falls back for that one query, so
  Vidi filtering and DNS activity aren't skipped for everyone over one blip.
- The credential in the path is never sent to the fallback resolver.

Tests: `node --test deploy/cloudflare/dns-failover/worker.test.mjs`.

## Trade-offs

- Cloudflare terminates TLS for the DNS host, so it can see the DoH URL including
  the device credential. `docs/dns-v2.md` originally kept this host grey cloud for
  that reason. The panel host, which carries Android DNS, is already proxied.
  Keep Worker logs off.
- Every DNS lookup is a Worker request. The free plan allows 100,000 a day, so
  use Workers Paid ($5/month, 10M requests).
- Legacy mTLS iPads that still resolve through `mdm.umitylmz.com` are not
  covered. That host must stay grey cloud.
- Answers handed out during an outage stay in the iPad's cache for their TTL
  after Vidi recovers.

## Setup (Cloudflare dashboard)

1. **Workers & Pages > Create > Worker**, name it `vidi-dns-failover`, replace
   the code with `worker.js`, and deploy.
2. In the Worker's **Settings > Observability**, make sure Workers Logs and
   Logpush are off.
3. In **Settings > Domains & Routes > Add > Route**, enter
   `dns.umitylmz.com/dns-query*` in zone `umitylmz.com`, and set the failure
   mode to **Fail open (proceed)**. That way requests still reach the origin
   if the Worker ever errors out or hits a plan limit.
4. Check that nothing challenges DoH requests on the dns host. Bot Fight Mode
   and any managed challenge must not apply to `dns.umitylmz.com`. Android DoH
   through the proxied panel host already works, so the zone is probably fine.
5. In **DNS > Records**, switch `dns` from DNS only to **Proxied** (orange
   cloud). Keep `mdm` and `relay` DNS only.

The zone already uses Full (strict) TLS and the origin certificate covers the
dns host, so no server change is needed.

Using the CLI instead of steps 1 to 3: run `npx wrangler deploy` in this folder,
then set the route's failure mode in the dashboard.

## Verify

1. `curl -s -o /dev/null -w '%{http_code}\n' 'https://dns.umitylmz.com/dns-query?dns=AAABAAABAAAAAAAAB2V4YW1wbGUDY29tAAABAAE'`
   should print a 4xx code, which is the origin rejecting a request with no
   device identity. That shows 4xx answers pass through.
2. Browse on an iPad. On the server, its DNS activity should show the iPad's
   real IP, not a Cloudflare address (nginx restores `CF-Connecting-IP`).
3. Outage test: on the server run
   `docker compose -f /opt/vidi/docker-compose.yml stop dns`, browse on the
   iPad (it should keep working, unfiltered), then
   `docker compose -f /opt/vidi/docker-compose.yml start dns`.

## Rollback

Switch the `dns` record back to DNS only. This takes effect within the record
TTL. The Worker can stay deployed.
