
FROM golang:1.25-alpine AS builder

WORKDIR /src


COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/server ./cmd/api


FROM alpine:3.21


RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 appuser

WORKDIR /app
COPY --from=builder /out/server /app/server

USER appuser
EXPOSE 8080

CMD ["/app/server"]
