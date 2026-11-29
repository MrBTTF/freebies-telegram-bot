FROM alpine:latest AS builder
RUN apk update && apk upgrade && apk add --no-cache ca-certificates && apk add chromium
RUN update-ca-certificates
RUN mkdir -p /tmp_dir && chmod 1777 /tmp_dir

FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder --chmod=1777 /tmp_dir /tmp
COPY build/app /usr/bin/app

ENTRYPOINT [ "/usr/bin/app" ]