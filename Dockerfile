FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build

WORKDIR /app

RUN apk add --no-cache make git

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN make test binary

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

RUN addgroup -g 10001 -S pvtr && \
  adduser -u 10001 -S pvtr -G pvtr -h /home/pvtr && \
  mkdir -p /home/pvtr/.privateer/bin && \
  chown -R pvtr:pvtr /home/pvtr/.privateer

WORKDIR /home/pvtr

COPY --from=build /app/pvtr /usr/local/bin/pvtr

USER 10001:10001

CMD ["pvtr", "--help"]
