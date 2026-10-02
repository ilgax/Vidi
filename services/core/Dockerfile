FROM golang:1.26.8-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o vidi-core .

FROM alpine:3.22

# Release-bundle compatibility: immutable NanoMDM receipt observations, additive
# compliance/Alerts state, and the worker-free --compliance-preflight command.
# Do not apply this label to a release containing the earlier projector.
LABEL io.vidi.compliance-deployment-contract="observation-v1"
LABEL io.vidi.configuration-preflight="v1"

WORKDIR /app
COPY --from=builder /app/vidi-core .

USER 65534

EXPOSE 8002

CMD ["./vidi-core"]
