FROM golang:1.26-alpine AS build

WORKDIR /src
ENV CGO_ENABLED=0

COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN go build -trimpath -ldflags="-s -w" -o /out/giftbot ./cmd/giftbot

FROM alpine:3.23

RUN apk add --no-cache ca-certificates \
    && mkdir -p /app/config /data \
    && chown 10001:10001 /data

WORKDIR /app
COPY --from=build /out/giftbot /usr/local/bin/giftbot
USER 10001:10001

ENTRYPOINT ["/usr/local/bin/giftbot"]
