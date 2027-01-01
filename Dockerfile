FROM golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868 AS build

WORKDIR /app

RUN apk add --no-cache make git

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN make test binary

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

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
