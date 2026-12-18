# Docker Deployment

[简体中文](./DOCKER.md) | **English**

The project consists of two independently deployable applications, and the Docker-related files in this directory cover both of them in one go:

| Application | Role | Ports | Image target |
| --- | --- | --- | --- |
| `master` | Web admin console (管理端) + UDP server, persists to BoltDB, writes monitoring logs, sends alerts | `18888/tcp`, `18889/udp` | `master` |
| `monitor` | Probe, actively connects to master, runs monitoring and reports results | none (outbound only) | `monitor` |

```
Dockerfile                    # multi-stage build, includes the master / monitor targets
docker-compose.yml            # one-click deployment of master + monitor
.env.example                  # sample environment variables used by compose
.dockerignore                 # build context exclusions
docker/master-entrypoint.sh   # master container entry: prepare data volume, generate config, start
docker/monitor-entrypoint.sh  # monitor container entry: generate config, start
```

## Quick Start

```bash
# 1. Build and start (the first run downloads Go dependencies, taking a few minutes)
docker compose up -d --build

# 2. Check status and logs
docker compose ps
docker compose logs -f master

# 3. Open the admin console
#    http://<host IP>:18888   default account admin / 123
```

After startup, `master` comes with a **built-in monitor** (`builtinMonitor: true`), so monitoring can begin immediately even without any probe;
once external probes are deployed, sites that the external probes are reporting are handed over to them, avoiding duplicate sampling of the same site; when an
external probe is merely online over UDP but does not report (for example because it failed to pull its config), the built-in probe takes over as a fallback, and sites will not keep showing
"Waiting for Probe (等待探针)".

Stop: `docker compose down` (the data volume is kept); to delete the data as well: `docker compose down -v`.

## Building Images Only

```bash
docker build --target master  -t website-monitor/master:v0.0.8  .
docker build --target monitor -t website-monitor/monitor:v0.0.8 .
```

- Without `--target`, the build produces `master`.
- Build args: `--build-arg GO_VERSION=1.25`, `--build-arg ALPINE_VERSION=3.21`,
  `--build-arg GOPROXY=https://proxy.golang.org,direct`.
- For multi-architecture images (amd64 + arm64), use buildx; Go cross-compiles directly, no QEMU emulation needed:

  ```bash
  docker buildx build --platform linux/amd64,linux/arm64 \
    --target master -t website-monitor/master:v0.0.8 --push .
  ```

- `master` reuses monitor's code (the built-in probe) via `replace website-monitor/monitor => ../monitor`,
  so both applications must be built in the same build context (the repository root); do not copy only the `master/` directory and build it on its own.

## Configuration

The image **does not bundle** `conf/app.yaml`. When the container starts, the entrypoint script generates `/app/conf/app.yaml` from environment variables;
**if that file already exists (in other words, you have mounted a custom config), the script will not overwrite it**.

### Configure with Environment Variables (Recommended)

All variables have default values consistent with `master/conf/app.yaml` in the repository, so it runs even without any configuration.

`master`:

| Variable | Default | Description |
| --- | --- | --- |
| `WM_ADMIN_USER` | `admin` | Login account |
| `WM_ADMIN_PASSWORD` | `123` | Login password, **be sure to change it in production** |
| `WM_JWT_SECRET` | `website-monitor` | JWT signing secret |
| `WM_JWT_EXPIRE` | `86400` | Login session lifetime (seconds) |
| `WM_CONN_CODE` / `WM_CONN_SECRET` | `qwert` / `abc123!@` | UDP communication credentials with the probe, both ends must match |
| `WM_BUILTIN_MONITOR` | `true` | Whether to enable the built-in monitor |
| `WM_LOG_PATH` | `/app/data/log/` | Monitoring log directory, inside the data volume by default |
| `WM_APP_NAME` / `WM_RUN_TYPE` | `Website Monitor` / `docker` | Page title; the "Run Mode (运行模式)" on the usage instructions page (使用说明页) |
| `WM_HTTP_PORT` / `WM_UDP_PORT` | `18888` / `18889` | Listen ports inside the container; compose does not pass them through (they are fixed inside the container), so they are only used with `docker run` |

`monitor`:

| Variable | Default | Description |
| --- | --- | --- |
| `WM_MASTER_UDP` | `master:18889` | master's UDP address (notifications, reporting) |
| `WM_MASTER_HTTP` | `http://master:18888` | master's HTTP address (pulling the site config) |
| `WM_CLIENT_NAME` | the first 7 characters of the container hostname | Probe name (≤7 characters), shown on the Probes page (探针页) and in the logs |
| `WM_CONN_CODE` / `WM_CONN_SECRET` | same as master | Must match master |

After changing the variables, run `docker compose up -d` to let the containers be recreated and the changes take effect (the config is only read when it is generated).

### Mounting the Full Config File

For scenarios such as changing ports or adding multiple login accounts, mount the config file directly:

```yaml
services:
  master:
    volumes:
      - master-data:/app/data
      - ./deploy/master-app.yaml:/app/conf/app.yaml:ro   # your own config takes precedence
  monitor:
    volumes:
      - ./deploy/monitor-app.yaml:/app/conf/app.yaml:ro
```

For the config format see [`master/conf/app.yaml`](master/conf/app.yaml) and
[`monitor/conf/app.yaml`](monitor/conf/app.yaml) in the repository. Note that inside the container only five items of `monitor`'s
config are needed: `master` / `masterHTTP` / `clientName` / `connCode` / `connSecret`.

Once a config file is mounted, those `WM_*` variables in the table above no longer take effect (the script only generates a config when the file does not exist);
to change the config, simply edit the file and then `docker compose up -d` to recreate the container.

## Data Persistence

All of `master`'s mutable data lands in `/app/data` (the named volume `master-data` in compose):

```
/app/data/data.db     # BoltDB: all business data such as sites, monitoring points, alerts, requesters
/app/data/log/        # monitoring logs, split into files by <hostID>_<YYYYMMDD>.log
```

- In the code the database path is hard-coded as `./data.db` (relative to the working directory `/app`), and the entrypoint script uses the symlink
  `/app/data.db -> /app/data/data.db` to land it in the data volume; therefore **do not** use `-v` to mount a host directory onto `/app`,
  otherwise the image's `views/` and `static/` will be overwritten.
- To use a host directory instead of a named volume: change `master-data:/app/data` in compose to
  `./data:/app/data`.
- Backup the database only:

  ```bash
  docker compose exec master tar czf - -C /app/data . > wm-data-$(date +%Y%m%d).tar.gz
  ```
- BoltDB is a **single-process exclusive** file lock: the same `data.db` can only be opened by one master,
  so do not `--scale master=2`, and do not mount the same volume into two master containers.

The probe (`monitor`) itself is stateless; when master is unreachable it writes `.udb` backlog files inside the container,
and these are cleared when the container is recreated, so no persistence is needed.

## Multi-Probe / Multi-Region Deployment

A single master can serve multiple probes; probe names must not be duplicated. To scale to multiple replicas on one machine:

```bash
docker compose up -d --scale monitor=3
```

When `WM_CLIENT_NAME` is left empty, each replica uses the first 7 characters of its own hostname, so names naturally never collide.

When deploying probes to other machines (multi-region, multi-carrier), run only the monitor image and point the master address at the host machine:

```bash
docker run -d --name wm-monitor --restart unless-stopped \
  -e WM_CLIENT_NAME=shanghai \
  -e WM_MASTER_UDP=<master public IP>:18889 \
  -e WM_MASTER_HTTP=http://<master public IP>:18888 \
  -e WM_CONN_CODE=qwert -e WM_CONN_SECRET='abc123!@' \
  website-monitor/monitor:latest
```

Points to note:

- `18889/udp` must be reachable from the probe to master (security groups and firewalls must both allow UDP); UDP cannot go through an HTTP reverse proxy.
- The probe only requires "being able to reach master's 18888/tcp and 18889/udp"; the monitoring traffic to other sites is generated by the probe itself.
- When multiple probes are online at the same time, master's built-in probe pauses automatically; if you want to use only external probes, set
  `WM_BUILTIN_MONITOR` to `false`.

## Ports

- Inside the container the ports are fixed at `18888/tcp` and `18889/udp`; use `WM_HOST_HTTP_PORT` / `WM_HOST_UDP_PORT` to change the host ports:

  ```bash
  WM_HOST_HTTP_PORT=8080 docker compose up -d
  ```

  After the change the access address becomes `http://<host IP>:8080`; the probe (when across hosts) still connects to master over `18889/udp`.
- To change the **in-container** ports (`WM_HTTP_PORT` / `WM_UDP_PORT`, which compose does not pass through), you need to change the mounted
  config file and compose's `ports` / `healthcheck` at the same time, and let the probe's `WM_MASTER_UDP` / `WM_MASTER_HTTP`
  change along with them; generally there is no need to change them.
- master only serves HTTP; if you need HTTPS, put an Nginx/Caddy reverse proxy in front. WebSocket is not used,
  so when reverse proxying remember `proxy_set_header Host` and the timeout settings.

## Permissions (Why the Container Runs as root)

Online `ping` and ICMP probing rely on raw sockets (`NET_RAW`), and a non-root process cannot obtain that capability inside the container,
so the image starts as root by default and explicitly declares `cap_add: [NET_RAW]` in compose.

**Nmap deep scanning** likewise relies on these capabilities: `-sT` (connect, no privileges needed) is used by default; `-sS` (SYN) and
`-O` (OS fingerprinting) require `NET_RAW`. The image already has `nmap` and `nmap-scripts` installed (adding a few tens of MB in size);
NSE scripts are off by default and need to be enabled with `nmap.allowScripts: true` in `conf/app.yaml`. When running the
binary directly on the host you must install nmap yourself, otherwise the tools page (工具页) will report "nmap is not installed on this node (节点未安装 nmap)".

If you value isolation more, you can switch to running as non-root — the cost is that ping-related data will report errors, while HTTP monitoring, alerting,
pages and other features are unaffected:

```yaml
services:
  master:
    user: "1000:1000"
```

(At the same time change the owner of the data volume to the corresponding uid, otherwise BoltDB cannot write.)

## Upgrade

```bash
git pull
docker compose build           # rebuild
docker compose up -d           # recreate the containers with the new image; data lives in the data volume and is unaffected
```

`docker stop` sends `SIGTERM` to master: since v0.0.8 master first stops UDP enqueueing, closes HTTP, drains the reporting queue and replays the spool, then closes BoltDB. Docker force-kills after 10 seconds by default, and
master's worst-case shutdown budget is about 25 seconds; if you need a more reliable shutdown, increase
`stop_grace_period` (for example 40s):

```yaml
services:
  master:
    stop_grace_period: 40s
```

Reports that have not been processed stay in `data/spool/udp/` inside the data volume and are replayed automatically on the next startup; if you change `udpSpoolDir` to a directory outside the volume, this backlog will be lost after a restart.

The image only bundles the binary, `views/`, `static/` and the entrypoint scripts; the config and data are both on the volume, so recreating the container is safe.

## FAQ

**The probe keeps showing offline / there is no probe in the list**

1. Run `docker compose logs monitor` to see whether there are master connection errors;
2. Confirm that `WM_MASTER_UDP` points to a reachable address and that `18889/udp` is allowed;
3. Confirm that `WM_CONN_CODE` / `WM_CONN_SECRET` match on both ends;
4. For cross-host deployments, do not set `WM_MASTER_HTTP` to the compose service name `master`.

**Page 404, template error `pattern matches no files`**

`views/` and `static/` must be in `/app` together with the binary, which means a mount has overwritten `/app`. Mounting only `/app/data` is enough.

**Online ping has no data**

Check whether it runs as root and whether `cap_add: NET_RAW` is retained; inside `docker compose exec master sh`,
`ping -c1 8.8.8.8` can be used to tell whether the container network itself works.

**The time is wrong**

`TZ` defaults to `Asia/Shanghai`, and log times are output in the container time zone; to use another time zone, set `TZ=UTC` or similar.

**`data.db` cannot be opened / panic after the 5s startup timeout**

The same `data.db` was opened by multiple processes. Make sure only one master container mounts that volume.

**Both the built-in probe and an external probe are sampling**

When `WM_BUILTIN_MONITOR=true`, as long as there is one external probe online, the built-in probe pauses automatically;
if you still see duplicate data, check whether a probe name conflicts with `builtin` (do not use `builtin` as a probe name).
