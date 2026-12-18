# =============================================================================
# website-monitor 镜像构建文件
#
# 仓库内有两个独立的 Go module，各是一个可部署的应用：
#   master  : Web 管理端 + UDP 服务端，监听 18888/tcp、18889/udp
#   monitor : 探针客户端，主动连 master，不监听端口
#
# master 通过 `replace website-monitor/monitor => ../monitor` 复用了 monitor 的
# business/handler 代码（内置探针），所以两个应用必须在同一个构建上下文里编译，
# 这也是本文件把两个 target 放在一起的原因。
#
# 构建：
#   docker build --target master  -t website-monitor/master:latest  .
#   docker build --target monitor -t website-monitor/monitor:latest .
# 或：docker compose build（见 docker-compose.yml）
# 部署说明见 DOCKER.md
# =============================================================================

ARG GO_VERSION=1.25
ARG ALPINE_VERSION=3.21

# ------------------------------- 构建阶段 -------------------------------
FROM golang:${GO_VERSION}-alpine AS builder

# 依赖代理；海外网络可用 https://proxy.golang.org,direct
ARG GOPROXY=https://goproxy.cn,direct

# 目标平台由 buildx 注入（普通 docker build 时回落到 linux/amd64），
# 配合 CGO_ENABLED=0 就能直接交叉编译，不需要 QEMU 模拟。
ARG TARGETOS=linux
ARG TARGETARCH=amd64

# CGO_ENABLED=0：纯静态二进制，运行阶段就不需要 libc，可以直接放 alpine
ENV CGO_ENABLED=0 \
    GOPROXY=${GOPROXY}

WORKDIR /src

# 先只拷贝两个 module 的依赖声明，让“下载依赖”单独成层：
# 只改业务代码时不会重新下载依赖。
COPY master/go.mod master/go.sum ./master/
COPY monitor/go.mod monitor/go.sum ./monitor/
# master 依赖内置 IP 库模块（本地 replace），先把它的 go.mod 放进来，go mod download 才不会失败
COPY third_party/ipgeo-sdk/go.mod ./third_party/ipgeo-sdk/
RUN cd master && go mod download
RUN cd monitor && go mod download

# 业务代码（不需要的内容已由 .dockerignore 排除）
COPY . .

# 去掉调试信息与路径，二进制体积更小
RUN cd master && GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w" -o /out/website-monitor-master .
RUN cd monitor && GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w" -o /out/website-monitor-monitor .

# ------------------------------- monitor -------------------------------
FROM alpine:${ALPINE_VERSION} AS monitor

# ca-certificates：探针要访问 https 站点、master 的接口；
# tzdata：保证日志时间与 TZ 一致
# nmap / nmap-scripts：深度扫描依赖本机 nmap 二进制（NSE 脚本随包安装，不内嵌指纹库）
RUN apk add --no-cache ca-certificates tzdata nmap nmap-scripts

ENV TZ=Asia/Shanghai

WORKDIR /app

COPY --from=builder /out/website-monitor-monitor /app/website-monitor-monitor
COPY docker/monitor-entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh && mkdir -p /app/conf

LABEL org.opencontainers.image.title="website-monitor monitor" \
      org.opencontainers.image.description="网站监测平台探针（monitor）" \
      org.opencontainers.image.source="https://github.com/mangenotwork/website-monitor"

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]

# ------------------------------- master -------------------------------
# 注意：master 是最后一个阶段，不带 --target 的 `docker build .` 构建的就是 master。
FROM alpine:${ALPINE_VERSION} AS master

RUN apk add --no-cache ca-certificates tzdata nmap nmap-scripts

ENV TZ=Asia/Shanghai

WORKDIR /app

COPY --from=builder /out/website-monitor-master /app/website-monitor-master

# 代码里用相对路径读取 ./views（html/template）与 ./static（StaticFS），
# 必须与二进制放在同一个工作目录下。
COPY master/views /app/views
COPY master/static /app/static

COPY docker/master-entrypoint.sh /usr/local/bin/entrypoint.sh
# /app/conf 放运行时生成的配置，/app/data 用来挂载数据卷（data.db + log/）
RUN chmod +x /usr/local/bin/entrypoint.sh && mkdir -p /app/conf /app/data

EXPOSE 18888/tcp
EXPOSE 18889/udp

VOLUME ["/app/data"]

LABEL org.opencontainers.image.title="website-monitor master" \
      org.opencontainers.image.description="网站监测平台管理端（master）" \
      org.opencontainers.image.source="https://github.com/mangenotwork/website-monitor"

# 以 root 运行：ping / ICMP 工具需要原始套接字（NET_RAW），
# 容器内降权后拿不到该能力。需要更严格的隔离时见 DOCKER.md。
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
