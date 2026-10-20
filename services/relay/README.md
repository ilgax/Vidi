# Vidi Relay service

The Relay is Vidi's production HTTP/3 + QUIC + MASQUE dataplane for eligible
iPadOS traffic. It always runs the real listener; which devices may use it is
decided only by Core's global Relay runtime and per-device override. There is no
separate dataplane enable switch and no health-only runtime mode.

## Runtime behavior

- Binds a public H3/QUIC listener on UDP `:8443` (mapped by deployment to the
  reviewed direct public UDP/443 topology; never through ordinary nginx HTTP).
- Supports MASQUE CONNECT-UDP and TCP CONNECT with IPv4/IPv6 destination dialing,
  bounded concurrent flows, idle/lifetime limits and graceful shutdown.
- Authenticates every connection with dedicated Relay mTLS device identities and
  an authorization snapshot refreshed every 15 seconds. Explicitly disabled or
  stale/rotated/removed identities are rejected; TLS session tickets and 0-RTT
  are disabled.
- Owns policy evaluation with fail-open/last-known-good behavior, and aggregates
  connection metadata into Network Activity. Core copies Relay hostnames into
  teachers' DNS activity; Relay never reads DNS logs.
- Exposes monitoring on TCP `:8090`: `/livez` process liveness, `/readyz`
  dataplane readiness (TLS, authorization freshness, serving state) and
  `/metrics` safe counters. No request data is logged or reflected.
- Requires its public Relay CA trust (`/run/relay-auth/ca.pem`), the public TLS
  keypair (`/run/relay-tls`), a dedicated least-privilege database connection
  (`RELAY_DATABASE_URL`) and the Relay storage keyring for encrypted Core/NanoMDM
  command handling. Missing or invalid infrastructure fails startup or readiness
  visibly; it is not converted into a hidden disabled state.

An empty authorized-device snapshot is valid: running the service does not mean
every iPad uses Relay.

## Deployment

Started by `deploy/production/deploy.sh` as the `relay` service of the base
`docker-compose.yml` (`data` network only, read-only root, non-root UID 65532,
capability drop, resource limits and health checks). The local development
stack excludes it. Required host configuration, checked by `deploy.sh`:

- `RELAY_DATABASE_URL` — dedicated least-privilege Relay DB role.
- `RELAY_PUBLIC_IP` — public listener address.
- `RELAY_TLS_DIRECTORY` — `relay.vidi.ilgax.dev` fullchain/key.
- `RELAY_AUTH_DIRECTORY` — public Relay CA trust (`ca.pem`).

## Tests

```sh
go test -race ./...
go vet ./...
```

Protocol tests bind only ephemeral loopback ports and use ephemeral test
certificates. See [architecture and lifecycle](../../docs/ios-network-relay.md).
