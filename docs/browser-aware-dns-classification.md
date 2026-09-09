# Browser-aware DNS classification

DNS alone is not browser history. A hostname can be requested by a page load,
an app API, telemetry, push infrastructure, analytics, a CDN, or an operating
system service. Vidi therefore treats DNS-derived browsing as a conservative,
probabilistic signal rather than an authoritative record of what a student
viewed.

## Android correlation

While the DNS-only VPN is active, Android maintains one shared foreground-app
tracker using the existing Usage Access (`UsageStatsManager` and
`ForegroundCandidateSelector`) behavior. The tracker is service-lifetime state:
it continues even if no app-block policy is configured, and app blocking reads
from it rather than owning another poller.

Foreground state is readiness-gated with Android's interactive, keyguard, and
user-unlocked signals. Screen-off, keyguard-lock, and locked-user/profile
transitions invalidate the DNS-correlatable snapshot immediately. Screen-on,
user-present, and unlock transitions trigger a new discovery, and pre-lock
state cannot revive until a valid post-boundary Usage Access result establishes
the foreground package again.

The tracker distinguishes the actual foreground transition timestamp from the
last successful confirmation timestamp. A successful steady-state Usage Access
query with no newer foreground transition can confirm that the known package is
still current without pretending that a new app transition occurred. Failed
Usage Access queries never refresh confirmation freshness. App blocking uses
the real transition time for session boundaries; DNS correlation uses the last
successful confirmation time.

A `UsageStats` fallback remains available to app blocking for best-effort
foreground recovery, but it does not by itself authorize DNS browsing
correlation. DNS trust requires the current package to have been established by
an actual foreground `UsageEvent`; later empty successful event queries may
keep that event-established package confirmed. This prevents an old browser
from becoming teacher-visible browsing evidence merely because it is the most
recent item in aggregated usage stats.

For a normal DNS question, the bounded DNS worker reads only the DNS hostname,
normalizes it, and checks whether DNS-eligible foreground state was successfully
confirmed within the two-second correlation window. Recognized browser packages
include Chrome channels, Firefox, Edge, Brave, and Samsung Internet. Usage
Access unavailable, a missing snapshot, a failed-query-aged snapshot, a
UsageStats-only fallback, or a locked device leaves the DNS foreground
association unavailable.

No Android usage-event timeline is sent to the server. Only a completed,
high-confidence browsing cluster includes its browser package and confirmation
timestamp with the already-authenticated DNS request.

## Categories and confidence

Each local DNS observation is classified as one of:

- `browsing`: only with a recently confirmed recognized browser foreground
  signal, a short multi-hostname cluster (four-second absolute maximum lifetime
  and 1.5-second idle maximum), a plausible registrable navigation root, and a
  score of at least 80/100.
- `background`: strong telemetry/push/analytics signals, periodic polling, or
  a fresh non-browser foreground application.
- `unknown`: everything else, including DNS with no fresh foreground signal.

Known telemetry and push hostnames are strong negative signals. `api.` and
`graph.` naming are intentionally weak signals; neither makes a hostname a
visit or automatically makes it background traffic. A browser in the
foreground alone cannot produce a browsing result.

The classifier uses public-suffix-aware registrable-domain handling, so it
keeps an individual hostname such as `www.reddit.com` while associating it with
`reddit.com`; `api.example.co.uk` similarly associates with `example.co.uk`.
Bare registrable domains and `www.<root>` can establish a navigation root;
arbitrary `api.` and telemetry subdomains cannot. A different strong navigation
root immediately starts a new cluster, so a rapid `reddit.com` to `google.com`
navigation cannot inherit the previous site's attribution.

Once a navigation root exists, only hostnames under that registrable domain or
small explicit support aliases for that site may contribute evidence toward a
confirmed browsing cluster. Unrelated cross-root DNS remains diagnostic only:
it cannot supply the second hostname/root needed to confirm a visit, cannot
extend the site's evidence idle window, and cannot inherit an already-confirmed
site label. Support aliases also cannot seed browsing evidence before their
canonical navigation root has appeared. Support aliases and ordinary same-root
asset/API hostnames may strengthen local Android classification, but they are
never themselves eligible to emit a teacher-facing visit. Server delivery
requires the actual confirmed DNS question to be the bare canonical site or
`www.<site>`. This intentionally trades some recall for deterministic policy
enforcement. Cluster hostname/root sets, site-evidence sets, periodic-host
history, and normalization cache entries are bounded.

## Server representation and privacy

Raw DNS logs remain available for diagnostics. Only a high-confidence local
cluster attached to an allowed bare/`www` canonical DNS question is inserted
into `browsing_activities`, carrying site/root domain, classification,
confidence, browser package, server-visible activity time, and deduplicated DNS
query count. The authenticated teacher API exposes these records at
`GET /api/teacher/browsing-activities`; it is intentionally separate from raw
DNS history so background hosts cannot be rendered as visits.

The DNS proxy freezes the teacher-policy result for a DNS observation before
asynchronous log queueing. Serialization and delivery retries never re-evaluate
mutable teacher policy, so an already-captured event cannot change meaning if
policy is edited while the log is waiting to be acknowledged. The proxy and
Core also independently require the immutable DNS question carrying a visit to
be the canonical bare site or `www.<site>`.

Raw DNS's five-minute device/domain deduplication is separate from browsing
activity delivery. A newly classified cluster is sent through an independent,
idempotent upsert keyed by device, site, foreground package, and cluster start,
so a later visit to the same domain is not lost while retransmissions cannot
create another activity row. The server rejects implausible future, stale, or
grossly unrelated foreground/cluster timestamps with a clock-skew tolerance.

Browsing activities use the same 30-day retention horizon as raw DNS. Core's
existing hourly maintenance loop deletes rows whose cluster `started_at` is
older than 30 days, backed by a dedicated timestamp index so cleanup does not
turn into a full-table scan as the activity table grows.

Student and device detail pages render a dedicated Browsing Activity panel
above the separate raw-DNS view. It loads this API with the current student or
device scope, paginates by cursor and applies scoped `browsing_activity`
WebSocket updates. Only `classification=browsing` records meeting the confidence
threshold are shown; background DNS is never presented as a page visit.

Vidi does not collect page titles, full URLs, paths, query strings, HTTP data,
TLS contents, browser-history databases, accessibility data, or per-request UID
attribution. It does not install a certificate or intercept HTTPS.

## Limitations

This signal can miss real visits (for example cached DNS, Secure DNS bypass,
unavailable Usage Access, or a cluster that reaches confidence only on an asset
or support-domain query and has no later bare/`www` canonical query) and can
never prove a page was viewed. Device clock changes and DNS retries can reduce
cluster fidelity. Conservative fallbacks, including UsageStats-only foreground
recovery and unrelated cross-root DNS, remain `unknown` rather than confirmed
visits. DNS resolution and DNS protection continue normally if classification
or Usage Access is unavailable.
