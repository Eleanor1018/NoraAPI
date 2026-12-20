# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/noraapi ./cmd/noraapi
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /noraapi ./cmd/noraapi

FROM node:24-bookworm-slim AS console
WORKDIR /console
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web ./
RUN npm run build

FROM node:24-bookworm-slim AS runner
ARG CODEX_VERSION=0.179.0
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini \
    && rm -rf /var/lib/apt/lists/* \
    && npm install --global "@openai/codex@${CODEX_VERSION}" \
    && codex --version
COPY --from=build /noraapi /usr/local/bin/noraapi
USER 1000:1000
ENV CODEX_HOME=/state/codex
EXPOSE 8090
ENTRYPOINT ["/usr/bin/tini","--","/usr/local/bin/noraapi"]
CMD ["-mode","runner","-listen",":8090"]

FROM gcr.io/distroless/static-debian12:nonroot AS gateway
COPY --from=build /noraapi /noraapi
COPY --from=console /console/dist /web
EXPOSE 8080
ENTRYPOINT ["/noraapi"]
CMD ["-mode","gateway","-listen",":8080","-web","/web","-config","/etc/nora/gateway.json"]
