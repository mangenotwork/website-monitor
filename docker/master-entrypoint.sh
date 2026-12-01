#!/bin/sh
# master 容器入口脚本
#
# 职责：
#   1. 准备数据目录（BoltDB + 监测日志），并把 data.db 落到数据卷里；
#   2. 没有挂载自定义配置时，按环境变量生成 conf/app.yaml；
#   3. 启动 master（exec 让二进制成为 PID 1，能正常收到 docker stop 的信号）。
#
# 生成规则：conf/app.yaml 不存在才生成。
# 想完全接管配置，把配置文件挂载到 /app/conf/app.yaml 即可，脚本不会覆盖。
set -eu

APP_DIR=/app
DATA_DIR="$APP_DIR/data"
CONF_DIR="$APP_DIR/conf"
CONF_FILE="$CONF_DIR/app.yaml"

# 把值安全地放进 YAML 双引号串里（转义 \ 与 "）
yaml_str() {
    printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

mkdir -p "$DATA_DIR/log" "$CONF_DIR"

# 代码里数据库路径写死为 ./data.db（相对工作目录 /app）。
# 用软链接把它指到数据卷，这样容器重建、镜像升级都不会丢监测数据。
# 已有 /app/data.db（例如自己挂了一个 db 文件）时不动它，尊重用户的挂载。
if [ ! -e "$APP_DIR/data.db" ] && [ ! -L "$APP_DIR/data.db" ]; then
    ln -s "$DATA_DIR/data.db" "$APP_DIR/data.db"
fi

if [ ! -f "$CONF_FILE" ]; then
    echo "[entrypoint] 未找到 $CONF_FILE，按环境变量生成（默认值与 master/conf/app.yaml 一致）"
    cat >"$CONF_FILE" <<EOF
# 本文件由 docker/master-entrypoint.sh 生成，容器重建后会被重新生成。
# 需要长期保留的自定义配置请挂载到 /app/conf/app.yaml。
app:
  name: "$(yaml_str "${WM_APP_NAME:-Website Monitor}")"
  # 显示在“使用说明”页面的运行模式
  runType: "$(yaml_str "${WM_RUN_TYPE:-docker}")"

httpServer:
  open: true
  prod: ${WM_HTTP_PORT:-18888}

udpServer:
  open: true
  prod: ${WM_UDP_PORT:-18889}

user:
  -
    name: "$(yaml_str "${WM_ADMIN_USER:-admin}")"
    password: "$(yaml_str "${WM_ADMIN_PASSWORD:-123}")"

jwt:
  secret: "$(yaml_str "${WM_JWT_SECRET:-website-monitor}")"
  expire: ${WM_JWT_EXPIRE:-86400}

logPath: "$(yaml_str "${WM_LOG_PATH:-/app/data/log/}")"

connCode: "$(yaml_str "${WM_CONN_CODE:-qwert}")"
connSecret: "$(yaml_str "${WM_CONN_SECRET:-abc123!@}")"

# 内置监测器：没有部署外部探针时由 master 自己监测；外部探针在线时自动暂停。
builtinMonitor: ${WM_BUILTIN_MONITOR:-true}
EOF
fi

cd "$APP_DIR"

# 打一行启动摘要，方便排查（不含密码）
echo "[entrypoint] master 启动：http=${WM_HTTP_PORT:-18888} udp=${WM_UDP_PORT:-18889} config=$CONF_FILE data=$DATA_DIR"

exec "$APP_DIR/website-monitor-master"
