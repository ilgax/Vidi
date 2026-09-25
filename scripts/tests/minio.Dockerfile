# Test-only S3 service, pinned to the upstream MinIO release commit and archive.
# RELEASE.2025-10-15T17-29-55Z.
FROM golang:1.26.3-bookworm AS build
WORKDIR /src
RUN curl --fail --location --retry 3 \
      https://codeload.github.com/minio/minio/tar.gz/9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a \
      --output /tmp/minio.tar.gz \
    && echo "45521908307306e925c98d629e1c17d78c8b72b6ee242b1bfb1409f7d8ee5841  /tmp/minio.tar.gz" | sha256sum -c - \
    && tar -xzf /tmp/minio.tar.gz --strip-components=1 \
    && rm /tmp/minio.tar.gz
RUN CGO_ENABLED=0 go build -trimpath -o /out/minio .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/minio /usr/local/bin/minio
COPY --from=build /src/LICENSE /src/CREDITS /usr/share/licenses/minio/
ENTRYPOINT ["minio"]
