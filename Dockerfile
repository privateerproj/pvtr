FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build

WORKDIR /app

RUN apk add --no-cache make git

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN make test binary

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

WORKDIR /app

RUN addgroup -S -g 10001 pvtr && \
  adduser -S -D -u 10001 -h /home/pvtr -G pvtr pvtr && \
  mkdir -p /home/pvtr/.privateer && \
  chown -R pvtr:pvtr /app /home/pvtr

ENV HOME=/home/pvtr

COPY --from=build /app/pvtr /usr/local/bin/pvtr

USER 10001:10001

ENTRYPOINT ["/usr/local/bin/pvtr"]
CMD ["--help"]
