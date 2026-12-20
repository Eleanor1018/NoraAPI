# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
FROM build AS build-runner
RUN CGO_ENABLED=0 go build -trimpath -o /nora-runner ./cmd/runner

FROM build AS build-gateway
RUN install -d -o 65532 -g 65532 -m 0700 /state
RUN CGO_ENABLED=0 go build -trimpath -o /nora-gateway ./cmd/gateway

FROM node:24-bookworm-slim AS console
WORKDIR /console
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web ./
RUN npm run build

FROM node:24-bookworm-slim AS cli-base
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build-runner /nora-runner /usr/local/bin/nora-runner
EXPOSE 8090
ENTRYPOINT ["/usr/bin/tini","--","/usr/local/bin/nora-runner"]
CMD ["-listen",":8090"]

FROM cli-base AS runner-claude
RUN npm install --global --no-audit --no-fund @anthropic-ai/claude-code@2.1.309
USER 1000:1000
ENV HOME=/home/node
CMD ["-provider","claude","-listen",":8090"]

FROM cli-base AS runner-gemini
RUN npm install --global --no-audit --no-fund @google/gemini-cli@0.74.1
USER 1000:1000
ENV HOME=/home/node
CMD ["-provider","gemini","-listen",":8090"]

FROM cli-base AS runner
ARG CODEX_VERSION=0.179.0
RUN npm install --global "@openai/codex@${CODEX_VERSION}" \
    && codex --version \
    && install -d -o 1000 -g 1000 -m 0700 /state/codex
USER 1000:1000
ENV HOME=/home/node CODEX_HOME=/state/codex

FROM gcr.io/distroless/static-debian12:nonroot AS gateway
COPY --from=build-gateway /nora-gateway /nora-gateway
COPY --from=build-gateway --chown=65532:65532 /state /state
COPY --from=console /console/dist /web
EXPOSE 8080
ENTRYPOINT ["/nora-gateway"]
CMD ["-listen",":8080","-web","/web","-config","/etc/nora/gateway.json"]
