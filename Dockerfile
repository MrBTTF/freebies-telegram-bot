FROM alpine:latest AS builder
RUN apk add --no-cache ca-certificates
RUN update-ca-certificates
RUN mkdir -p /tmp_dir && chmod 1777 /tmp_dir

FROM chromedp/headless-shell:latest

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
RUN ln -sf /headless-shell/headless-shell /headless-shell/google-chrome
COPY build/app /usr/bin/app

ENTRYPOINT [ "/usr/bin/app" ]