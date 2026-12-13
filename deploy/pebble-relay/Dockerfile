FROM golang:alpine AS builder
WORKDIR /src
ENV GOTOOLCHAIN=auto
RUN apk add --no-cache git ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -tags "$(grep -v '^#' scripts/go-build-tags.txt | grep -v '^$' | paste -sd, -)" -ldflags="-s -w" -o /out/pebble ./cmd/pebble

FROM alpine:3.21
RUN apk add --no-cache ca-certificates
COPY --from=builder /out/pebble /usr/local/bin/pebble
EXPOSE 3478/udp 8443/tcp
ENTRYPOINT ["/usr/local/bin/pebble", "mesh", "relay"]
