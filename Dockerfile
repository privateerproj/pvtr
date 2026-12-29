FROM golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868 AS build

WORKDIR /app

RUN apk add --no-cache make git

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN make test binary

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

RUN addgroup -g 10001 -S pvtr && \
  adduser -u 10001 -S pvtr -G pvtr -h /home/pvtr && \
  mkdir -p /home/pvtr/.privateer/bin && \
  chown -R pvtr:pvtr /home/pvtr/.privateer

WORKDIR /home/pvtr

COPY --from=build /app/pvtr /usr/local/bin/pvtr

USER 10001:10001

CMD ["pvtr", "--help"]
