FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build

WORKDIR /app

RUN apk add --no-cache make git

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN make test binary

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

RUN addgroup -S pvtr && adduser -S -G pvtr -h /home/pvtr pvtr

WORKDIR /app

COPY --from=build /app/pvtr /app/pvtr

USER pvtr

ENTRYPOINT ["/app/pvtr"]
CMD ["--help"]
