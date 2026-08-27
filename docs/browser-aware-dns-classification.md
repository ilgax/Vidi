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

For a normal DNS question, the bounded DNS worker reads only the DNS hostname,
normalizes it, and checks whether the latest foreground snapshot is less than
two seconds old. Recognized browser packages include Chrome channels, Firefox,
Edge, Brave, and Samsung Internet. Usage Access unavailable, a missing snapshot,
or a stale snapshot leaves the foreground association unavailable.

No Android usage-event timeline is sent to the server. Only a completed,
high-confidence browsing cluster includes its browser package and observation
timestamp with the already-authenticated DNS request.

## Categories and confidence

Each local DNS observation is classified as one of:

- `browsing`: only with a fresh recognized browser foreground signal, a
  short (four-second) multi-hostname cluster, a plausible registrable
  navigation root, and a score of at least 80/100.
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

## Server representation and privacy

Raw DNS logs remain available for diagnostics. Only a high-confidence local
cluster is inserted into `browsing_activities`, carrying site/root domain,
classification, confidence, browser package, server-visible activity time, and
deduplicated DNS query count. The authenticated teacher API exposes these
records at `GET /api/teacher/browsing-activities`; it is intentionally separate
from raw DNS history so background hosts cannot be rendered as visits.

This first delivery does not change the teacher activity feed. The API is the
complete backend boundary for a later feed integration, which must render only
`classification=browsing` records at the existing confidence threshold.

Vidi does not collect page titles, full URLs, paths, query strings, HTTP data,
TLS contents, browser-history databases, accessibility data, or per-request UID
attribution. It does not install a certificate or intercept HTTPS.

## Limitations

This signal can miss real visits (for example cached DNS, Secure DNS bypass,
or unavailable Usage Access) and can never prove a page was viewed. Device
clock changes and DNS retries can reduce cluster fidelity. The conservative
fallback is always `unknown`, never a confirmed visit. DNS resolution and DNS
protection continue normally if classification or Usage Access is unavailable.
