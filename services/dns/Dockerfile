FROM golang:1.26.8-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go run ./cmd/category-index -manifest data/manifest.json -output /tmp/categories.db -fetch
RUN go run ./cmd/category-index -manifest data/manifest.json -output /tmp/categories.db -verify
RUN CGO_ENABLED=0 go build -o dns-proxy .

FROM alpine:3.22
LABEL io.vidi.configuration-preflight="v1"
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /app/dns-proxy .
COPY --from=builder /app/data/manifest.json /app/data/manifest.json
COPY --from=builder /tmp/categories.db /app/data/categories.db

USER 65534
EXPOSE 8053
CMD ["./dns-proxy"]
