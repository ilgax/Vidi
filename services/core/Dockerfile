FROM golang:1.26.3-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o vidi-core .

FROM alpine:3.21

WORKDIR /app
COPY --from=builder /app/vidi-core .

USER 65534

EXPOSE 8002

CMD ["./vidi-core"]
