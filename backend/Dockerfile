# syntax=docker/dockerfile:1
# Build context: repository root (docker build -f backend/Dockerfile .)
FROM golang:1.27 AS build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/meowstro ./cmd/meowstro

FROM node:22-bookworm-slim
# git + gh for repositories; node for the Claude Code CLI (set INSTALL_CLAUDE=false for a smaller image)
ARG INSTALL_CLAUDE=true
RUN apt-get update && apt-get install -y --no-install-recommends git gh openssh-client ca-certificates curl tini \
    && rm -rf /var/lib/apt/lists/* \
    && if [ "$INSTALL_CLAUDE" = "true" ]; then npm install -g @anthropic-ai/claude-code; fi \
    && useradd --create-home --uid 10001 meowstro && mkdir /data && chown meowstro /data
COPY --from=build /out/meowstro /usr/local/bin/meowstro
USER meowstro
ENV MEOWSTRO_DATA=/data MEOWSTRO_LISTEN=0.0.0.0:7777 MEOWSTRO_IN_CONTAINER=1 MEOWSTRO_DOCKER=none
VOLUME /data
EXPOSE 7777
HEALTHCHECK --interval=30s --timeout=3s CMD curl -fs http://127.0.0.1:7777/healthz || exit 1
ENTRYPOINT ["/usr/bin/tini", "--", "meowstro"]
CMD ["serve"]
