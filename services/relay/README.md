# Relay groundwork — rollout blocked

This directory is **not a usable network proxy**. It contains a private readiness
monitor and executable checks of the maintained MASQUE library. It cannot forward
student traffic or issue profiles. See [architecture, blockers, deployment and
acceptance](../../docs/ios-network-relay.md).

```sh
go test -race ./...
go vet ./...
go run ./cmd/relay
```

The monitor listens on port 8090. `/livez` is 200, `/readyz` is always 503, and
`/metrics` reports `vidi_relay_delivery_ready 0`. `RELAY_ENABLED=true` refuses
startup. No public TLS/QUIC listener is implemented. Protocol tests bind only
ephemeral loopback ports and use an ephemeral test certificate.
