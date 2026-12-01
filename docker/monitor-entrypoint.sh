#!/bin/sh
# monitor（探针）容器入口脚本
#
# 职责：
#   1. 没有挂载自定义配置时，按环境变量生成 conf/app.yaml；
#   2. 启动探针（exec 让二进制成为 PID 1）。
#
# 生成规则：conf/app.yaml 不存在才生成。
# 想完全接管配置，把配置文件挂载到 /app/conf/app.yaml 即可，脚本不会覆盖。
set -eu

APP_DIR=/app
CONF_DIR="$APP_DIR/conf"
CONF_FILE="$CONF_DIR/app.yaml"

# 把值安全地放进 YAML 双引号串里（转义 \ 与 "）
yaml_str() {
    printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

mkdir -p "$CONF_DIR"

# 探针名会显示在 master 的“探针”页面与监测日志里，代码约定最多 7 个字符。
# 默认取容器 hostname：`docker compose up -d --scale monitor=3` 时每个副本天然不同名。
client_name="${WM_CLIENT_NAME:-$(hostname)}"
client_name=$(printf '%s' "$client_name" | cut -c1-7)

if [ ! -f "$CONF_FILE" ]; then
    echo "[entrypoint] 未找到 $CONF_FILE，按环境变量生成"
    cat >"$CONF_FILE" <<EOF
# 本文件由 docker/monitor-entrypoint.sh 生成，容器重建后会被重新生成。
# 需要长期保留的自定义配置请挂载到 /app/conf/app.yaml。
# master 的 UDP 服务地址（通知、上报都走这里）
master: "$(yaml_str "${WM_MASTER_UDP:-master:18889}")"
# master 的 HTTP 接口地址（拉取站点配置）
masterHTTP: "$(yaml_str "${WM_MASTER_HTTP:-http://master:18888}")"
# clientName 最多 7 个字符
clientName: "$(yaml_str "$client_name")"
connCode: "$(yaml_str "${WM_CONN_CODE:-qwert}")"
connSecret: "$(yaml_str "${WM_CONN_SECRET:-abc123!@}")"
EOF
fi

cd "$APP_DIR"

echo "[entrypoint] monitor 启动：clientName=$client_name master=${WM_MASTER_UDP:-master:18889} masterHTTP=${WM_MASTER_HTTP:-http://master:18888}"

exec "$APP_DIR/website-monitor-monitor"
