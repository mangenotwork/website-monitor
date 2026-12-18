# Docker 部署

**简体中文** | [English](./DOCKER.en.md)

项目由两个可独立部署的应用组成，本目录的 Docker 相关文件一次性把两者都覆盖了：

| 应用 | 作用 | 端口 | 镜像 target |
| --- | --- | --- | --- |
| `master` | Web 管理端 + UDP 服务端，存 BoltDB、写监测日志、发报警 | `18888/tcp`、`18889/udp` | `master` |
| `monitor` | 探针，主动连 master，执行监测并上报 | 无（只出不进） | `monitor` |

```
Dockerfile                    # 多阶段构建，含 master / monitor 两个 target
docker-compose.yml            # master + monitor 一键部署
.env.example                  # compose 用到的环境变量示例
.dockerignore                 # 构建上下文排除项
docker/master-entrypoint.sh   # master 容器入口：准备数据卷、生成配置、启动
docker/monitor-entrypoint.sh  # monitor 容器入口：生成配置、启动
```

## 快速开始

```bash
# 1. 构建并启动（首次会下载 Go 依赖，约几分钟）
docker compose up -d --build

# 2. 查看状态与日志
docker compose ps
docker compose logs -f master

# 3. 打开管理端
#    http://<宿主机IP>:18888   默认账号 admin / 123
```

启动后 `master` 会带一个**内置监测器**（`builtinMonitor: true`），没有任何探针也能立即开始监测；
部署了外部探针后，外部探针正在上报的站点会交给它，避免同一站点被重复采样；外部探针只是
UDP 在线却不上报（例如没拉到配置）时，内置探针会兜底，站点不会一直显示「等待探针」。

停止：`docker compose down`（数据卷保留）；连数据一起删：`docker compose down -v`。

## 只构建镜像

```bash
docker build --target master  -t website-monitor/master:v0.0.8  .
docker build --target monitor -t website-monitor/monitor:v0.0.8 .
```

- 不带 `--target` 时构建的是 `master`。
- 构建参数：`--build-arg GO_VERSION=1.25`、`--build-arg ALPINE_VERSION=3.21`、
  `--build-arg GOPROXY=https://proxy.golang.org,direct`。
- 需要多架构镜像（amd64 + arm64）时用 buildx，Go 直接交叉编译，不需要 QEMU 模拟：

  ```bash
  docker buildx build --platform linux/amd64,linux/arm64 \
    --target master -t website-monitor/master:v0.0.8 --push .
  ```

- `master` 通过 `replace website-monitor/monitor => ../monitor` 复用 monitor 的代码（内置探针），
  所以两个应用必须在同一个构建上下文（仓库根目录）里构建，不要只拷贝 `master/` 目录单独构建。

## 配置

镜像里**不打包** `conf/app.yaml`。容器启动时，入口脚本按环境变量生成 `/app/conf/app.yaml`；
**如果该文件已存在（也就是你挂载了自定义配置），脚本不会覆盖它**。

### 用环境变量配置（推荐）

所有变量都有默认值，与仓库里的 `master/conf/app.yaml` 保持一致，因此不配也能跑。

`master`：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `WM_ADMIN_USER` | `admin` | 登录账号 |
| `WM_ADMIN_PASSWORD` | `123` | 登录密码，**正式环境务必修改** |
| `WM_JWT_SECRET` | `website-monitor` | JWT 签名密钥 |
| `WM_JWT_EXPIRE` | `86400` | 登录态有效期（秒） |
| `WM_CONN_CODE` / `WM_CONN_SECRET` | `qwert` / `abc123!@` | 与探针之间的 UDP 通信口令，两端必须一致 |
| `WM_BUILTIN_MONITOR` | `true` | 是否启用内置监测器 |
| `WM_LOG_PATH` | `/app/data/log/` | 监测日志目录，默认在数据卷里 |
| `WM_APP_NAME` / `WM_RUN_TYPE` | `Website Monitor` / `docker` | 页面标题、使用说明页的“运行模式” |
| `WM_HTTP_PORT` / `WM_UDP_PORT` | `18888` / `18889` | 容器内监听端口，compose 未透传（容器内固定），仅 `docker run` 时使用 |

`monitor`：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `WM_MASTER_UDP` | `master:18889` | master 的 UDP 地址（通知、上报） |
| `WM_MASTER_HTTP` | `http://master:18888` | master 的 HTTP 地址（拉站点配置） |
| `WM_CLIENT_NAME` | 容器 hostname 前 7 位 | 探针名（≤7 字符），显示在“探针”页与日志里 |
| `WM_CONN_CODE` / `WM_CONN_SECRET` | 同 master | 必须与 master 一致 |

改完变量后 `docker compose up -d` 让容器重建即可生效（配置只在生成时读取）。

### 挂载完整配置文件

需要改端口、加多个登录账号等场景，直接把配置文件挂进去：

```yaml
services:
  master:
    volumes:
      - master-data:/app/data
      - ./deploy/master-app.yaml:/app/conf/app.yaml:ro   # 以自己写的配置为准
  monitor:
    volumes:
      - ./deploy/monitor-app.yaml:/app/conf/app.yaml:ro
```

配置格式见仓库里的 [`master/conf/app.yaml`](master/conf/app.yaml) 与
[`monitor/conf/app.yaml`](monitor/conf/app.yaml)。注意容器内只需要 `monitor` 的
`master` / `masterHTTP` / `clientName` / `connCode` / `connSecret` 五项。

挂载配置文件后，上表那些 `WM_*` 变量就不再起作用（脚本只在文件不存在时生成配置），
改配置直接改文件再 `docker compose up -d` 重建容器即可。

## 数据持久化

`master` 的可变数据全部落在 `/app/data`（compose 里是命名卷 `master-data`）：

```
/app/data/data.db     # BoltDB：站点、监测点、报警、请求器等全部业务数据
/app/data/log/        # 监测日志，按 <hostID>_<YYYYMMDD>.log 分文件
```

- 代码里数据库路径写死为 `./data.db`（相对工作目录 `/app`），入口脚本用软链接
  `/app/data.db -> /app/data/data.db` 把它落到数据卷里；因此**不要**用 `-v` 把宿主机目录挂到 `/app`，
  否则会把镜像里的 `views/`、`static/` 覆盖掉。
- 想用宿主机目录而不是命名卷：把 compose 里的 `master-data:/app/data` 改成
  `./data:/app/data`。
- 只备份数据库：

  ```bash
  docker compose exec master tar czf - -C /app/data . > wm-data-$(date +%Y%m%d).tar.gz
  ```
- BoltDB 是**单进程独占**文件锁：同一个 `data.db` 只能被一个 master 打开，
  不要 `--scale master=2`，也不要两个 master 容器挂同一个卷。

探针（`monitor`）本身无状态；master 不可达时它会在容器内写 `.udb` 积压文件，
容器重建即清空，不需要持久化。

## 多探针 / 多地域部署

同一个 master 可以带多个探针，探针名不要重复。单机扩多个副本：

```bash
docker compose up -d --scale monitor=3
```

`WM_CLIENT_NAME` 留空时每个副本用各自 hostname 前 7 位，天然不重名。

探针部署到其它机器（多地域、多运营商）时，只跑 monitor 镜像，把 master 地址指向宿主机：

```bash
docker run -d --name wm-monitor --restart unless-stopped \
  -e WM_CLIENT_NAME=shanghai \
  -e WM_MASTER_UDP=<master公网IP>:18889 \
  -e WM_MASTER_HTTP=http://<master公网IP>:18888 \
  -e WM_CONN_CODE=qwert -e WM_CONN_SECRET='abc123!@' \
  website-monitor/monitor:latest
```

需要注意：

- `18889/udp` 必须能从探针访问到 master（安全组、防火墙都要放行 UDP）；UDP 不能走 HTTP 反向代理。
- 探针只要求“能访问 master 的 18888/tcp 和 18889/udp”，其它站点监测流量是探针自己发出的。
- 多个探针同时在线时，master 的内置探针会自动暂停；如果只想用外部探针，把
  `WM_BUILTIN_MONITOR` 设为 `false`。

## 端口

- 容器内固定 `18888/tcp`、`18889/udp`；宿主机端口用 `WM_HOST_HTTP_PORT` / `WM_HOST_UDP_PORT` 改：

  ```bash
  WM_HOST_HTTP_PORT=8080 docker compose up -d
  ```

  改完访问地址变成 `http://<宿主机IP>:8080`，探针（跨主机时）仍用 `18889/udp` 连 master。
- 要改**容器内**端口（`WM_HTTP_PORT` / `WM_UDP_PORT`，compose 没有透传），需要同时改挂载的
  配置文件和 compose 的 `ports` / `healthcheck`，并让探针的 `WM_MASTER_UDP` / `WM_MASTER_HTTP`
  跟着变；一般没必要改。
- master 只提供 HTTP，需要 HTTPS 请在前面加 Nginx/Caddy 反向代理；WebSocket 未使用，
  反代时记得 `proxy_set_header Host` 与超时时间。

## 权限说明（为什么容器用 root）

在线 `ping`、ICMP 探测依赖原始套接字（`NET_RAW`），而非 root 进程在容器里拿不到该能力，
所以镜像默认以 root 启动，并在 compose 里显式声明 `cap_add: [NET_RAW]`。

**Nmap 深度扫描**同样依赖这些能力：默认使用 `-sT`（connect，无需特权）；`-sS`（SYN）与
`-O`（系统指纹）需要 `NET_RAW`。镜像已安装 `nmap` 与 `nmap-scripts`（体积增加约数十 MB）；
NSE 脚本默认关闭，需要在 `conf/app.yaml` 打开 `nmap.allowScripts: true`。宿主机直接运行
二进制时需要自行安装 nmap，否则工具页会提示「节点未安装 nmap」。

如果更看重隔离，可以改成非 root 运行 —— 代价是 ping 相关数据会报错，HTTP 监测、报警、
页面等功能不受影响：

```yaml
services:
  master:
    user: "1000:1000"
```

（同时要把数据卷的属主改成对应 uid，否则 BoltDB 无法写。）

## 升级

```bash
git pull
docker compose build           # 重新编译
docker compose up -d           # 用新镜像重建容器，数据在数据卷里不受影响
```

`docker stop` 会向 master 发送 `SIGTERM`：v0.0.8 起 master 会先停止 UDP 入队、关闭 HTTP、清空上报队列并回放 spool，再关闭 BoltDB。Docker 默认 10 秒后强杀，master 的最坏关闭预算约 25 秒，需要更稳的关闭请把
`stop_grace_period` 调大（例如 40s）：

```yaml
services:
  master:
    stop_grace_period: 40s
```

未处理完的上报会留在数据卷内的 `data/spool/udp/`，下次启动自动回放；如果把 `udpSpoolDir` 改到卷外目录，重启后会丢这份积压。

镜像里只打包二进制、`views/`、`static/` 和入口脚本，配置与数据都在卷上，所以重建容器是安全的。

## 常见问题

**探针一直显示离线 / 列表里没有探针**

1. `docker compose logs monitor` 看是否有 master 连接报错；
2. 确认 `WM_MASTER_UDP` 指向可达地址，`18889/udp` 已放行；
3. 确认两端 `WM_CONN_CODE` / `WM_CONN_SECRET` 一致；
4. 跨主机部署时，`WM_MASTER_HTTP` 不要写成 compose 服务名 `master`。

**页面 404、模板报错 `pattern matches no files`**

`views/` 与 `static/` 必须和二进制同在 `/app`，说明有挂载覆盖了 `/app`。只挂 `/app/data` 即可。

**在线 ping 没数据**

检查是否以 root 运行、`cap_add: NET_RAW` 是否保留；`docker compose exec master sh` 里
`ping -c1 8.8.8.8` 可用来判断容器网络本身是否通。

**时间不对**

`TZ` 默认 `Asia/Shanghai`，日志时间按容器时区输出；改成其它时区设 `TZ=UTC` 等即可。

**`data.db` 打不开 / 启动 5s 超时 panic**

同一个 `data.db` 被多个进程打开了。确认只有一个 master 容器挂载该卷。

**内置探针和外部探针都在采样**

`WM_BUILTIN_MONITOR=true` 时，只要有一个外部探针在线，内置探针会自动暂停；
若仍看到重复数据，检查探针名是否与 `builtin` 冲突（探针名别用 `builtin`）。
