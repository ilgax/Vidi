# Build from repository root: the canonical evaluator/category index lives in DNS.
FROM golang:1.26.8-alpine AS build
WORKDIR /src/dns
COPY services/dns/ ./
RUN go run ./cmd/category-index -manifest data/manifest.json -output /tmp/categories.db -fetch
RUN go run ./cmd/category-index -manifest data/manifest.json -output /tmp/categories.db -verify
WORKDIR /src/relay
COPY services/relay/go.mod services/relay/go.sum ./
RUN go mod download
COPY services/relay/ ./
RUN CGO_ENABLED=0 go build -trimpath -o /relay ./cmd/relay
# Owned by the runtime user so a fresh named volume inherits writable ownership.
RUN mkdir -p /out/state
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /relay /relay
COPY --from=build --chown=65532:65532 /out/state /var/lib/vidi-relay
COPY --from=build /tmp/categories.db /app/data/categories.db
COPY --from=build /src/dns/data/manifest.json /app/data/manifest.json
USER 65532:65532
EXPOSE 8090 8443/udp
ENTRYPOINT ["/relay"]
