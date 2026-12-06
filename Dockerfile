FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build

WORKDIR /app

COPY . .

RUN apk add --no-cache make git && \
  go mod tidy && \
  make build

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

RUN addgroup -g 10001 -S pvtr && \
  adduser -u 10001 -S pvtr -G pvtr -h /home/pvtr && \
  mkdir -p /home/pvtr/.privateer/bin && \
  chown -R pvtr:pvtr /home/pvtr/.privateer

WORKDIR /home/pvtr

COPY --from=build /app/pvtr /usr/local/bin/pvtr

USER 10001:10001

CMD ["pvtr", "--help"]
