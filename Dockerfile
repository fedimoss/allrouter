FROM oven/bun:1.5.0 AS builder

WORKDIR /build
COPY web/package.json .
COPY web/bun.lock .
RUN BUN_CONFIG_REGISTRY=https://registry.npmmirror.com bun install
COPY ./web .
COPY ./VERSION .
RUN DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat VERSION) bun run build

FROM golang:1.27.5-alpine3.25 AS builder2
ENV GO111MODULE=on CGO_ENABLED=0

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc
ENV GOPROXY=https://goproxy.cn,https://goproxy.io,direct
WORKDIR /build

ADD go.mod go.sum ./
# relaykit is a local submodule referenced via replace; its go.mod must be
# present for go mod download to resolve the main module graph.
ADD relaykit/go.mod ./relaykit/go.mod
RUN go mod download

COPY . .
COPY --from=builder /build/dist ./web/dist
RUN go build -ldflags "-s -w " -o allrouter

FROM debian:trixie-20261218-slim

# 使用 sed 命令替换默认源为 中科大USTC (mirrors.ustc.edu.cn)
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    sed -i 's/deb.debian.org/mirrors.ustc.edu.cn/g' /etc/apt/sources.list.d/debian.sources \
    && sed -i 's/security.debian.org/mirrors.ustc.edu.cn/g' /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates
    

COPY --from=builder2 /build/allrouter /
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/allrouter"]
