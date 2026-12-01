# AI Touch Tracker for a server: serves the page on 0.0.0.0:8765 and pulls
# history from your other machines over SSH. See "Docker" in README.md.

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Static build, so the binary can also be copied to Linux SSH sources as their helper.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /ai-touches ./cmd/ai-touches

FROM alpine:3.22
ARG UID=1000
ARG GID=1000
RUN apk add --no-cache openssh-client ca-certificates tzdata \
 && addgroup -g ${GID} app && adduser -D -u ${UID} -G app -h /home/app app \
 && mkdir -p /config /cache /home/app/.ssh \
 && chown app:app /config /cache /home/app/.ssh \
 # SSH sources run with BatchMode, so trust a host's key the first time it's
 # seen and remember it in the /cache volume. Your own ~/.ssh/config wins.
 && printf 'Host *\n  StrictHostKeyChecking accept-new\n  UserKnownHostsFile ~/.ssh/known_hosts /cache/known_hosts\n' >> /etc/ssh/ssh_config
COPY --from=build /ai-touches /usr/local/bin/ai-touches

USER app
ENV HOME=/home/app \
    XDG_CONFIG_HOME=/config \
    XDG_CACHE_HOME=/cache \
    AI_TOUCHES_LISTEN=0.0.0.0 \
    AI_TOUCHES_PORT=8765
VOLUME ["/config", "/cache"]
EXPOSE 8765
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8765/api/ping >/dev/null || exit 1
ENTRYPOINT ["ai-touches", "-no-browser"]
