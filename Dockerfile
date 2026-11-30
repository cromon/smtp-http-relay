FROM golang:1.27.4-alpine3.24 AS relay-build

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/email-http-relay ./cmd/email-http-relay

FROM alpine:3.24.4

RUN apk add --no-cache exim ca-certificates tini \
    && mkdir -p /run/config /var/log/exim \
    && ln -sf /dev/stdout /var/log/exim/mainlog \
    && ln -sf /dev/stderr /var/log/exim/panic \
    && ln -sf /dev/stderr /var/log/exim/reject

COPY --from=relay-build /out/email-http-relay /usr/local/bin/email-http-relay
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod 0755 /usr/local/bin/email-http-relay /usr/local/bin/entrypoint.sh

EXPOSE 8025
VOLUME ["/var/spool/exim"]

ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/entrypoint.sh"]
CMD ["exim", "-bdf", "-q15m"]
