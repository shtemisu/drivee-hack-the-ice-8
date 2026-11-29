FROM golang:1.27-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/bin/driver_settings_server ./cmd/main_server

FROM alpine:3.20

RUN adduser -D -H -u 10001 appuser
WORKDIR /app

COPY --from=builder /app/bin/driver_settings_server /app/driver_settings_server

USER appuser
EXPOSE 8080

ENTRYPOINT ["/app/driver_settings_server"]
