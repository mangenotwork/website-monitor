# website-monitor

[简体中文](./README.md) | **English**

A self-hosted website monitoring platform: **one master console plus many monitor probes**. Probes perform black-box checks against sites from different machines and regions, persist response time, status codes, certificates and DNS results per day, visualise them, and alert by email or Webhook when something breaks. A full set of everyday website diagnostic tools is built in as well.

A probe is more than a sampler: the requester, port scans, MAC scans, stress tests and penetration tests can all be **dispatched to selected probes (multiple allowed)** and aggregated by the master, so one configuration gives you both many network vantage points and many egresses for load and security checks.

![Dashboard: KPIs, site list, latest alerts and probe status](./_doc/_img/wm_home.png)

![Probes page: node status, public IP and region, system info](./_doc/_img/wm_m.png)

![Online tools: TDK, DNS, certificate, Whois, ICP filing, Ping](./_doc/_img/wm_tool.png)

> Current version `v0.0.8`. Monitoring is meant to be an objective way to keep an eye on site stability; do not use the built-in probing/penetration tools against targets you are not authorised to test.

> Highlights of this release: **probe/master config reconciliation** (site config versions, probes actively reporting in, automatic drift correction, a "config sync" column on the Probes page); **cross-timezone probe time semantics** (UTC timestamps plus timezone offset, normalisation on ingest, rendering in the browser's timezone); **notification delivery and retry** (delivery records persisted, automatic retries, manual retries, a notification-records page); stress tests and penetration tests support **multi-probe concurrent execution with aggregation**; online tools gained port scanning (sharded across probes), SYN half-open scanning, MAC address scanning and **subdomain discovery** (multiple sources — CT, dictionaries, crawling, archives, mail records — plus DNS validation, wildcard noise reduction and export); **certificate monitoring** moved into the main site-monitoring UI (certificate column in the list, status bar in the drawer, a dedicated certificate page and one-click checks); a new **Nmap deep scan** (-sV/-O/NSE, local or probes, sharded across probes, JSON/Markdown export) and a **CC stress pre-flight** (low intensity, stops automatically on blocking).

## What problem does it solve

| Common pain point | What this does |
| --- | --- |
| Only a local vantage point; SaaS probing nodes can't be pinned to a specific carrier or intranet | A probe is a standalone binary — install it on any machine in any region, and one master can drive many nodes |
| The probe's own network hiccups get reported as a site outage | Every round starts with `Ping` plus a control-group request; when the site and the control group slow down together the round is treated as probe-side network noise — only an annotated log entry is written, no alert |
| You can only see the current state; after an incident there is no way to look back | Samples are written to per-day log files and located through hour/day/week/month/year aggregate charts |
| Alerts rely on someone watching | Status codes, timeouts, slow responses, certificate expiry, dead links, missing TDK and external-link changes can all notify by email or Webhook |
| Debugging means opening a dozen sites for DNS/certificates/Whois/ICP filing | 15 built-in online tools, grouped in the left sidebar, each on its own URL |
| Single-machine stress testing / security self-checks only from one egress | Stress tests, penetration tests, port scans, MAC scans and the requester can all be dispatched to **multiple probes** concurrently, with the master aggregating results |
| The data sits in someone else's hands and is hard to export | BoltDB single file plus plain-text logs — package, back up and migrate at any time; deployable with Docker |

## Feature overview

**Implemented**

| Capability | Description |
| --- | --- |
| Site monitoring | Monitoring frequency (≥5s), control group plus Ping network check, Health (root URI) / Random (randomly collected URIs) / Point (monitoring-point polling); sites are monitored by **all probes** together, with no per-site probe selection |
| Probe management | Multiple nodes, online status and heartbeat (5s), public IP and region, system info; the **built-in probe** takes over automatically when no external probe is present; **config reconciliation**: probes report the sites and config versions they have loaded, drift triggers an automatic reload, and the Probes page offers one-click reconciliation |
| Alerts | Status codes 400/404/5xx, request failures, slow responses (N consecutive times), certificate expiry, dead links, empty TDK, external-link changes, **body keywords** (pages showing "database error / system exception / 502 Bad Gateway", etc.); **control-group/Ping baseline anomalies never alert** and only go to the system log (including "consecutive N-th time"); email notifications, global and per-site Webhooks, read/delete/filter/search; **N-consecutive confirmation + startup grace + jitter window** to suppress false alarms |
| Notification delivery | Every email and Webhook delivery is **persisted as a notification record**: failures retry automatically (30s/60s exponential backoff, at most 3 times) and can be retried manually; the "notification records" page shows succeeded/failed/pending, attempt counts, failure reasons and the content that was sent; unfinished deliveries resume after a master restart |
| Charts and logs | Response time aggregated by hour/day/week/month/year and over custom ranges; per-day logs (each line carries phase / status code / duration / exact URL / notes), filtering by monitoring type, raw file download |
| Time semantics | Probe reports carry `ts` (UTC Unix seconds) and `tzOffset`; the master normalises them to server-local time before writing logs and alerts, and log files are named after the normalised date; alerts gained `timeUnix`, sorting/cleanup prefer the timestamp, and pages render in the browser's local timezone |
| Inspection report | Daily summary of monitoring samples (availability, average / P95 / peak response, alert count, abnormal sites, certificates expiring soon); click a date for that day's sites and alert details; filter by site and **export Excel (4 sheets) / CSV**, at most 31 days per run |
| Certificate monitoring | The site list gained a **certificate column** (OK / expiring / expired / not checked / no HTTPS) and a "certificate" filter; the site drawer has a permanent **certificate status bar** at the top (remaining days, expiry date, issuer, TLS, progress) plus "check now"; a dedicated **`/cert`** page shows every certificate with status filtering, per-site checks and **check all** (background task with 4 concurrent workers) |
| Site information collection | Title/Description/Keywords/icon, DNS, IP geolocation, certificate, ICP filing number and contact details, Whois |
| Online tools | TDK and icon, site information, IP geolocation (IP / domain / full URL, built-in offline database, switchable to Alibaba Cloud/Tencent Cloud/Baidu Cloud/custom HTTP endpoint), DNS lookup (A/AAAA/CNAME, multi-server comparison and server health check), online Ping, Whois, ICP filing-number extraction (information published on the page, not official verification), SSL certificate, TCP/UDP port scan (can target an online probe, multi-probe concurrent sharded scanning with aggregation), TCP SYN half-open scan (Linux + root/CAP_NET_RAW), MAC address scan (LAN ARP/neighbour-table discovery), **ICMP scan** (CIDR/range batch liveness probing, can target a probe), **WWW service scan** (service fingerprinting on common web ports, can target a probe), **subdomain discovery** (multiple sources — CT, dictionaries, crawlers, archives, mail records — with DNS validation and wildcard noise reduction, HTTP/TLS fingerprints, CSV/XLSX export), **Nmap deep scan** (-sV/-O/NSE, local or via probes, sharded across probes, JSON/Markdown export) |
| API testing | Collections / case orchestration, BaseURL, shared headers and variables, JSONPath / response-header / regex / Cookie extraction, status-code / duration / JSON / header / body assertions, batch execution and execution reports |
| Stress testing | Master-local or multi-probe concurrency (1-200; with several probes the concurrency is split across nodes), duration, target QPS limit, ramp-up, success status codes; live RPS / latency percentiles / status codes / error distribution with error details (raw error, count, second of occurrence), historical reports |
| Penetration testing | Non-destructive security self-checks on authorised targets (several probes can split the checks and run them concurrently, then results are merged): SQL injection error echo/boolean difference, reflected XSS, sensitive paths, security headers/Cookie, CORS, HTTP methods, **with GET and POST (form/JSON) parameter injection**; reports include evidence, CWE and remediation advice, exportable as Markdown / JSON |
| CC stress pre-flight | A **low-intensity application-layer protection rehearsal** against authorised targets: browser-like random UA/Referer, `_cc` cache busting, optional TEST-NET XFF; watch 403/429/503 blocking, error rate and P95, with automatic stop after N consecutive blocks or a threshold breach; concurrency ≤20, duration ≤60s, QPS ≤100; the last 50 reports are kept |
| Requester | Any method (GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS) with a JSON/form/XML/text body, optionally issued through an online probe; create/read/update/delete for request records and saved requests |
| Deployment | Build from source, Docker / docker compose (see [DOCKER.en.md](./DOCKER.en.md)) |

**Planned**: an operations dashboard (currently a placeholder in the UI, see [TODOLIST.en.md](./TODOLIST.en.md)).

## Architecture

```
                        UDP 18889: heartbeat / config notifications / metric reports
   ┌──────────────┐   ──────────────────────────────────────►   ┌────────────────────────┐
   │   monitor    │                                             │         master         │
   │ probe × N    │   ◄──────────────────────────────────────   │  Web console   :18888  │
   │              │    HTTP 18888: fetch site config /data/*    │  BoltDB + log files    │
   └──────┬───────┘                                             │  built-in probe (opt)  │
          │                                                     └────────────────────────┘
          │ HTTP / ICMP probing
          ▼
   ┌──────────────┐
   │  target site │
   └──────────────┘
```

- **master**: web console, storage for sites/rules/alerts/requester data, persisting and aggregating monitoring results, alert analysis, email and Webhook notifications, and the built-in probe.
- **Task dispatch (probe execution)**: the requester, port scans / SYN half-open scans / MAC scans, stress tests and penetration tests all support "run on a chosen probe" and multiple probes concurrently; the master only dispatches a task ID, the probe fetches its config over `/data`, executes, and posts the result back over HTTP, and the master aggregates it.
- **monitor**: runs the monitoring it was configured with locally (HTTP + ICMP) and reports results over UDP; running it in several regions/carriers gives you multi-region monitoring. The execution engines for stress tests, penetration tests and port/MAC scans live in `monitor/` and are shared with the master's local runner, so both sides apply identical criteria.
- **Requester**: the master and probes share the `monitor/requester` executor; when a probe is chosen the master only dispatches a task ID, and the probe fetches the config over `/data` and reports the result back.
- **Built-in probe**: the master runs a probe internally with `clientName=builtin`; it takes over when every external probe is offline, so a single-host deployment still produces data.
- **Config reconciliation**: when the master pushes site configuration it includes a config version and monitoring point; the probe diffs incrementally on startup, on notification and every 5 minutes, and reports the sites and versions it has loaded through `POST /data/reconcile`; the master decides whether each probe is in sync or pending, re-sends the full configuration automatically, and the Probes page shows the "config sync" state.
- The two applications are two independent Go modules. The master reuses the monitor's monitoring logic via `replace website-monitor/monitor => ../monitor`, so **building the master requires the monitor directory from the same repository**; the master also uses `replace github.com/ipgeo/ipgeo-sdk => ../third_party/ipgeo-sdk` for the built-in IP offline database, so that directory is required too (its data is `embed`ded into the binary).

## Quick start

**Requirements**:

- Network access: both the master and the probes must be able to reach the monitored sites (80/443) as well as DNS (53), Whois (43) and similar ports;
- Ports: `18888/tcp` for browsers and `18889/udp` for probes — both must be reachable from clients/probes;
- Permissions: ICMP probing on the probe needs a raw socket (run as root on Linux, or allow the ping socket); on disk it only needs to write `data.db` and the log directory.

### Option 1: Docker (recommended)

```bash
docker compose up -d --build
# console at http://<host-ip>:18888 , default account admin / 123
```

- One command starts both master and monitor; data (`data.db` and monitoring logs) lives in the named volume `master-data`, so it survives container recreation.
- Credentials, the communication secret and ports are injected as environment variables; the probe can run several replicas and across hosts:

  ```bash
  docker compose up -d --scale monitor=3
  ```

- Port mapping, multi-region probes, mounting a custom config, upgrades and troubleshooting are covered in [DOCKER.en.md](./DOCKER.en.md).

### Option 2: From source

Go 1.19+ is required (1.25 was used for development and verification); the master depends on the `monitor` and `third_party/ipgeo-sdk` directories in the same repository, and the two applications are built separately:

```bash
# master: web console + UDP server
cd master
go build -o master .
./master

# monitor: the probe, can be moved to other machines
cd monitor
go build -o monitor .
./monitor
```

By default it listens on `18888/tcp` (HTTP) and `18889/udp` (probe communication); the account, ports and communication secret all live in
[`master/conf/app.yaml`](./master/conf/app.yaml), and probe settings live in [`monitor/conf/app.yaml`](./monitor/conf/app.yaml).

### Connecting a probe

Point the probe at the master and start it:

```yaml
# monitor/conf/app.yaml
master: <master-ip>:18889        # UDP: notifications and reports
masterHTTP: http://<master-ip>:18888  # HTTP: fetching site configuration
clientName: node1                # ≤7 characters, unique across nodes
connCode: qwert                  # must match the master
connSecret: abc123!@             # must match the master
```

```bash
./monitor
```

On startup it registers itself and fetches the site list — nothing needs to be done on the master; the "Probes (探针)" page shows online status, public IP, region and system info.
**Note**: `18889/udp` must be reachable from the probe to the master (security group/firewall), and UDP cannot go through an HTTP reverse proxy.

## How you use it

> The web console is currently Chinese-only, so wherever a page or menu name matters this guide gives the English name followed by the exact on-screen Chinese label in parentheses, e.g. **Sites (站点)**.

1. **Sign in** → "Dashboard (面板)": monitored sites, healthy sites, sites in alert, unread alerts, plus overviews of sites/alerts/probes.
2. **Create a monitor** → "Sites (站点)" → "Create monitor (创建监测)": enter the site URL, monitoring frequency, control group and Ping thresholds, slow-response threshold and certificate expiry days; the status code is validated before creating, and right after creation a site-information collection runs and the site is pushed to **every online probe** (choosing a specific probe per site is neither required nor supported).
3. **Confirm your probes** → doing nothing is fine (the built-in probe takes over); for real multi-region data, deploy `monitor` as described under "Connecting a probe".
4. **Configure notifications** → "Email and notifications (邮件与通知)" in the lower-left: SMTP email, a global Webhook, or both — **the two sections are saved independently** (you can configure only a Webhook and ignore the email fields, or the other way round). Webhooks support `GET/POST/PUT/PATCH`, custom request headers and body templates, with built-in WeCom / DingTalk / Feishu / Slack templates; pick a template, fill in the URL, then "Test" and inspect the raw response from the receiver. Per-site Webhooks are set on the site's "Monitoring settings (监测设置)" (method/headers/template come from the global config; leave the URL empty to use the global one).
5. **Day to day** → in the dashboard site list, clicking "N alerts" (or "N alerts" in the status column) jumps to the "Alerts (报警)" page already filtered by that site, and the "Site: xxx" chip at the top can be cleared in one click; the "Sites" drawer shows the response curve, monitoring points, collected URLs and the latest 300 log lines (collected URLs can be deleted individually and "re-collected", with the button showing "collecting"); "Online tools (在线工具)" handles ad-hoc troubleshooting (IP geolocation uses the built-in offline database by default; "IP geolocation settings (IP 属地设置)" on the tool page lets you switch to Alibaba Cloud/Tencent Cloud/Baidu Cloud or a custom HTTP endpoint, test it, then save).
6. **API regression** → "API testing (接口测试)": create a collection (BaseURL, shared headers and variables) → create a case (method/URL/headers/query/body) → configure assertions and variable extraction → "Run this case" or "Run collection", and inspect each assertion's actual value and the response body in the report.

   - Relative URLs are joined onto the collection's BaseURL; `{{variable}}` works in URLs, headers, query and body, and variables extracted by one case (for example a login token) are available to later cases.
   - With no assertions configured, a 2xx status code is the default criterion; status codes accept `200`, `2xx`, `200,201,204`.
   - A collection run does not stop on failure by default and can be reviewed case by case in the execution record; each collection keeps its latest 20 reports.
7. **Stress testing** → "Stress testing (压力测试)": enter the target URL with headers/query/body, set concurrency, duration and per-request timeout, and optionally a target QPS, ramp-up and total request cap → "Start" and watch live RPS / latency percentiles / status codes / error distribution; you can stop at any time.

   - **Execution node** can be `master local` or `selected probes`: with several probes, concurrency / QPS / request cap are **split** across the nodes, all nodes run at the same time, and the master aggregates a single report (total requests, success/failure/errors and status codes and error classes are summed, RPS is added, average duration is weighted by request count).
   - 3xx redirects are not followed by default, and the success status codes default to 2xx (you can write `200` / `200,201,204`).
   - Request failures (connect/timeout/TLS) count as Errors; a response whose status code does not meet expectations counts as Failed; the last 50 reports are kept.
   - Errors are not just counted: the report keeps the latest 50 error details (raw error message, occurrence count, second of occurrence), visible in live progress and historical reports.
   - During a stress test, monitoring alerts are **silenced automatically**: alerts for the master's built-in probe (which shares the host resources) and for the target site are not written to the alert table and no email/Webhook is sent, with the log noting "during stress test … excluded from alerting"; other sites and external probes alert as usual.
   - Loopback and intranet targets are rejected by default (the same SSRF policy as the requester); to stress-test the local machine or an intranet target set `allowPrivateTargets: true` in `app.yaml`. When probes execute the task, the master applies the same validation before creating it.
   - Only stress-test **authorised** targets; take the master's bandwidth and CPU as well as the target service's capacity into account.
8. **Security self-check** → "Penetration testing (渗透测试)": tick "I am authorised to test the target", choose `GET` or `POST`, enter the target URL and parameters (query string for GET; `x-www-form-urlencoded` or `JSON` bodies for POST), optionally add Cookie/Authorization for authenticated checks → select checks such as SQLi, XSS, sensitive paths, response headers, CORS and HTTP methods → "Start scan" and watch live findings and historical reports.

   - **Execution node** can be `master local` or `selected probes`: with several probes the checks are **rotated and split** across nodes (all nodes scan concurrently and together cover every check), and the master deduplicates by "title + URL + parameter + category" when aggregating and notes the source node.
   - **SQLi / XSS coverage**: URL query parameters, POST form fields and POST JSON top-level scalar fields (the first 12 in total); under POST the injected request body is rebuilt (form or JSON) with non-target fields left untouched.
   - SQLi makes two kinds of judgement: **error echo** (append `'`/`"`/`')`/`\` and match MySQL/PostgreSQL/MSSQL/Oracle/SQLite error signatures) and **boolean difference** (`AND 1=1` versus `AND 1=2` length/status comparison; `medium` findings need manual review).
   - XSS is **reflected-only**: an inert random marker `<wmpt-xxxx>` is injected and we check whether it appears verbatim in the response body; no executable script is included and stored XSS is not tested.
   - **Non-destructive only**: no data extraction, stacked queries or SLEEP; sensitive paths come from a fixed list and no directory brute-forcing is done.
   - 5 requests/second and at most 300 requests by default, and a single scan runs at most 5 minutes; findings need manual review, and a scan may be recorded by a WAF/IDS.
   - Reports can be exported as **Markdown** (readable archival) or **JSON** (machine processing); individual reports in the history list can be exported too.
9. **CC stress pre-flight** → "CC stress pre-flight (CC 压测预演)": tick the authorisation box, enter the target URL, set concurrency/duration/QPS/ramp-up; enable random UA, random Referer and `_cc` cache busting (optionally with TEST-NET XFF) → "Start pre-flight" and watch block counts, error rate, P95 and status-code distribution.

   - **This is not an attack tool**: intensity is capped at low concurrency, short duration and low QPS, and **it stops automatically once blocking repeats** (a hard switch that cannot be disabled); the target is the site under test, so use it only on assets you own or are authorised to test.
   - The point is to see **whether protection works**: when 403/429/503 first appears, the block rate, the status-code distribution and whether P95 rises; the conclusion is only a rehearsal reference and does not replace a full security assessment.
   - The pre-flight reuses the stress test's alert-silencing window (neither the target site nor the built-in probe produces false alerts from this run).
   - Loopback/intranet targets are rejected by default; to run against the local machine or an intranet target set `allowPrivateTargets: true` in `app.yaml`. The last 50 reports are kept.
10. **API debugging/regression** → "Requester (请求器)": choose an online probe to issue the request (simulating that node's network vantage point); every execution is stored as a request record, and "Save" stores the request configuration with folders, notes, save-as, open and delete.

The pages and the full usage guide are also available in the in-app **"Instructions (使用说明)" page (`/instructions`)**.

## Scan-type online tools (v0.0.7)

Under "Online tools → Network" there are 5 scanning tools, each of which can run on the **master local** machine or on **a selected online probe**:

| Tool | What question it answers | Permission requirement |
| --- | --- | --- |
| Port scan | Is the port open (TCP connect / UDP) | None |
| Half-open scan (SYN) | Is the port open, without completing the handshake | Linux + root/CAP_NET_RAW |
| MAC address scan | Which devices are on the LAN (IP → MAC) | Must be on the same subnet as the target |
| **ICMP scan** | Which addresses are alive (liveness rate, loss, RTT, TTL) | root/CAP_NET_RAW; Administrator on Windows |
| **WWW service scan** | Whether these ports speak Web, and which service | None |

**ICMP scan**: targets accept CIDR (`192.168.1.0/24`), ranges (`10.0.0.1-10.0.0.20`) and domains/IPs, separated by commas or newlines; a single run expands at most 4096 addresses (a safety valve). Each target gets N Echo requests (3 by default); loss and min/average/max RTT are computed (two decimals, sub-millisecond LAN results shown as `<1ms`) and the TTL is read from the IP header.

Result semantics: **only "cannot probe" counts as an error** (no permission, no route); a target that does not answer is only marked **unreachable** — scanning a healthy intranet segment does not produce hundreds of "errors". When no address in a batch can be probed, the result states the reason at the top (for example "all targets cannot be probed: missing raw-socket permission") instead of showing a blank page.

**WWW service scan**: for each target port it first checks TCP connectivity, then guesses HTTP/HTTPS (443/8443 prefer https, the rest prefer http, falling back to the other on failure). For each service it collects the status code, response time, `Server`, `X-Powered-By`, page title, redirect target, TLS version and certificate days remaining. 3xx is not followed by default and only the redirect target is recorded; self-signed certificates still yield a fingerprint.

Both keep in-memory tasks on the master side: the probe fetches configuration via `/data/icmp/task/:id` and `/data/wwwscan/task/:id`, posts results back to `/data/icmp/result` and `/data/wwwscan/result`, and the front end polls `/api/tool/icmp/status/:taskId` and `/api/tool/wwwscan/status/:taskId`.

> These tools do reach intranet/loopback targets actively (they do not apply the requester/stress-test `allowPrivateTargets` SSRF restriction, just like the port scan); use them only on authorised targets and restrict who can sign in.

## Alert noise reduction (v0.0.7)

The two most common complaints about monitoring are "it cries over a one-off hiccup" and "it cries right after startup". Both kinds of noise are handled by the same confirmation machinery:

| Scenario | Behaviour | Default |
| --- | --- | --- |
| A site fails intermittently (timeout, 5xx, slow response) | An alert is written and a notification sent only after **N** consecutive failures | N=3 |
| A site recovers | A recovery notification is sent only after **M** consecutive normal results, avoiding recover→alert flapping | M=2 |
| New site / first report from a probe / master restart | During the startup grace only logs and counters are written and **nothing is notified**; if it is still failing consecutively when the grace ends, the alert is sent immediately | 60s |
| Failure again right after recovery | Inside the jitter window only the alert record is written and **no notification is repeated**; the alert notes "N-th time inside the jitter window" | 600s |
| Random / Point / Probe single 404, dead links, control-group anomalies | Also confirmed over N consecutive times before an alert is written | N=3 |

Key points:

- **Nothing is lost; the evidence is complete**: only alert-table writes and email/Webhook pushes are suppressed — every probe result is still written into the per-day log file.
- Parameters are adjustable per site under "Monitoring settings (监测设置) → Alert settings (报警设置)": consecutive-failure confirmations, consecutive-recovery confirmations, startup grace, jitter window.
- The alert detail page shows "alerted after N consecutive failures" and "M-th time inside the jitter window (notifications silenced)", which helps tell a real outage from a hiccup.
- Day-level signals such as certificate expiry do not use consecutive confirmation and still remind on a 12-hour cool-down.

## Body keyword alerts (v0.0.7)

Some failure pages are **HTTP 200 with "database connection failed" written on them**, which status-code monitoring cannot catch. Body keyword alerts fill that gap:

| Item | Behaviour |
| --- | --- |
| When it is checked | On every probe monitoring cycle (Health / Random / Point) right after the request, without extra requests |
| What is matched | **Visible text only**: `<script>` / `<style>` / `<noscript>` / comments / tags are stripped and entities decoded |
| Content types | `text/html`, `text/plain`, `application/json` (JSON matches values only, not keys) |
| Word lists | Four built-in groups (database/storage, application exceptions, gateway/availability, intrusion/risk), with only the two lowest-false-positive groups enabled by default; sites can add custom words |
| False-positive guards | Visible text + type allow-list + ASCII word boundaries + exception words + hit-count threshold + N-consecutive confirmation + jitter window + startup grace |
| Default state | **New sites have it on by default**; existing sites stay off until enabled under "Monitoring settings → Body keywords" |
| Relationship to status codes | Status-code anomalies alert first; a keyword hit **does not change the site's availability state** and travels through a separate secondary alert channel |

**Why bare status codes are not collected**: the built-in word lists deliberately omit terms such as `504`, `500` or `error` — they would match minified JS, timestamps, order numbers and asset hashes. To cover gateway pages use the full phrase such as `504 Gateway Time-out`, and the word boundaries make sure `504` does not match `5040123`.

**How exception words work**: help centres, error-code reference pages and monitoring pages themselves mention these words in their body text. Give such sites exception words (for example `error code reference`); when the exception word is also present, no alert is raised. A regression test over 47 real page templates in the repository confirmed this: only the body-keyword feature's own settings page hits, and adding an exception word makes it stop matching.

**Where to configure it**:
- Global: "**Global settings (全局设置)**" in the lower-left → "Body keywords": which built-in groups are enabled (each group expands to show **the exact words it contains**), globally appended words, and whether new sites have it on by default.
- Per site: "Monitoring settings (监测设置)" → "Body keywords": the switch, custom words, exception words and the hit-count threshold; this page lists the currently **effective built-in words** (read-only) and links straight to the global settings to change them.

**How alerts look**: the alerts page can filter by "body keyword"; the detail shows the matched word with a context snippet (40 characters before and after, whitespace collapsed) and notes "alerted after N consecutive failures".

## Inspection report and daily summary (v0.0.7)

"The **inspection report (巡检报表)**" (`/report`) in the left sidebar aggregates monitoring logs per site × day into a report you can review and archive:

| Area | Content |
| --- | --- |
| KPIs | Sites covered / availability / average response (with P95 and peak) / alert count / sites with certificates expiring soon |
| Daily summary | Per day: samples, reachable count, availability, average / P95 / peak, alert count, sites with data, abnormal sites; clicking any day switches the detail on the right |
| Site detail | Within the selected day, per site: samples, availability, average / P95, alert count, certificate days remaining, reporting probe, latest report; sites with no logs that day are listed too (shown as "no data") |
| Alert detail | Within the selected day: alert time, site, type, URI, description and probe — you can jump to the alerts page filtered by site |
| Export | **Excel** (four sheets: inspection overview / daily summary / site summary / alert detail) or **CSV** (same sections, with a UTF-8 BOM); the range and site filter match the page |

Statistical definitions:

- **Availability** = reachable samples / total samples; status codes `1~499` count as reachable, `0` (timeout/connection failure) and `5xx` count as unreachable.
- **Average / P95 / peak** only include responses that produced a duration; P95 is approximated from a 10ms-bucket histogram, matching the charts in the site drawer.
- System logs (control-group / Ping baseline anomalies) are probe-side network issues and are **not** included in site availability.
- A day with no logs shows 0, meaning "nothing sampled" — not that the site was down.
- The data comes from monitoring logs rather than the alert table, so clearing alerts or suppressing notifications does not change historical statistics.

Limits and implementation:

- At most **31 days** per run; the range scan is "sites × days × log lines", and a wider range is both slow and produces very large response bodies.
- Alert details are capped at 5000 rows per run; beyond that only the detail rows are truncated while alert counts are still computed over the full set.
- The backend lives in `master/report` (aggregation plus Excel/CSV generation) with the endpoints `GET /api/report/summary|day|export`; the statistics do not depend on the alert table.

## Certificate monitoring (v0.0.7)

Certificates are no longer just one lookup page under "Online tools → SSL certificate" but first-class citizens of the site-monitoring UI:

| Location | Content |
| --- | --- |
| Site list | A new **certificate column**: OK (N days left) / expiring / expired / not checked / no HTTPS; a new "certificate" filter to spot sites that need renewal at a glance; clicking the certificate column opens `/cert` |
| Site drawer | A permanent **certificate status bar** at the top: days remaining, expiry date, issuer, TLS version and a validity progress bar; "Check now" only redoes the TLS handshake to read the certificate and writes it back to the collection details, without a full site collection |
| Certificate page `/cert` | KPIs (sites with certificates / OK / expiring / expired / not checked), status filtering and search, sorting by days remaining; per-site "check now" and **check all** (background, 4 concurrent, progress polling); `?host=<hostID>` jumps straight to one site |
| Inspection report | The "certificates expiring soon" KPI and the certificate column in the site detail jump to the certificate page |

Data sources and judgement:

- **Probe Health samples**: every monitoring report carries `certDays` / `tlsVersion`, which the master writes into `WebsiteStatusTable`; the list and the certificate page prefer this **latest** data.
- **Site collection**: creating a monitor, a manual re-collection or "check now" writes `WebsiteInfo.SSLCertificateInfo` (issuer, subject, SAN, validity, algorithm and other full fields) and records `collectedAt`.
- The two sources are merged by timestamp: when the probe data is newer the remaining days come from the probe and the details are marked "may be stale"; when the collection is newer its expiry time wins. The site's "certificate expiry threshold" decides OK versus expiring, and expired is flagged separately in red.
- Certificate alerting is unchanged: `CheckCertificateAlert` still raises SSL alerts according to the site threshold, and certificate state does not affect site availability.

Endpoints and implementation:

- `GET /api/cert/list`, `POST /api/cert/check/:hostId`, `POST /api/cert/checkAll`, `GET /api/cert/task/:taskId`.
- Backend: `master/handler/cert.go` plus `master/certtask` (the in-memory batch task); checks reuse `dao.GetCertificateInfo` (a local TLS handshake on the master with a 10s timeout) and never touch other ports of the target site.
- Batch checks are fixed at 4 concurrent so that dozens of sites cannot serially exceed the HTTP timeout; HTTP-only sites are not checked and show "no HTTPS".

## Nmap deep scan (v0.0.8)

Online tools gained **`/tool/nmap`** (sidebar "Network" group), filling the gaps the existing port scan leaves: **service version detection, OS fingerprinting and NSE scripts**. This is not a rewritten port scan but nmap wired into the existing master/probe task framework as a "deep scan" capability:

- **Profiles**: `service` (-sV), `os` (-O), `script` (NSE), `full` (all three).
- **Technique**: `connect` (-sT, no root needed) by default; `syn` (-sS, requires root or CAP_NET_RAW, with an explicit message on failure).
- **Execution node**: the master host or a selected online probe; **with several probes, targets are rotated and sharded across nodes** and each host in the merged result is labelled with its source node.
- **Availability pre-check**: "Check nodes" on the page verifies whether nmap is installed on the master and on the online probes and which version it is; if the local host has none, the scan refuses to start and tells you to install it, avoiding swallowed tasks.
- **Security boundaries**:
  - The "I am authorised to test the target" box must be ticked;
  - NSE is off by default and needs `nmap.allowScripts` in `app.yaml`, and scripts must match a name allow-list;
  - Target formats are strictly validated (argument injection such as `-oN` is rejected);
  - **Intranet/loopback targets are allowed by default** (consistent with port/ICMP scans, `nmap.allowPrivateTargets: true`); setting it to `false` allows public targets only, and cloud metadata addresses are always rejected;
  - Arguments are passed to `exec` as an array with no shell concatenation; a timeout kills the nmap process.
- **Results**: host, port, state, service, product/version, CPE, OS guess and accuracy, NSE script output; displayed grouped by host. Reports persist to BoltDB (`nmap_run_table`, keeping the latest 50) and support **JSON / Markdown** export and history browsing.
- **Dependencies**: on the Go side `github.com/Ullaakut/nmap/v4@v4.0.1` (MIT), with the `go` directive of both modules aligned to `1.25.0`; the nmap binary itself is installed through the system package manager (the Docker image already bundles `nmap` + `nmap-scripts`) — the NPSL fingerprint database is not vendored into the repository.

Configuration (both sides' `conf/app.yaml`):

```yaml
nmap:
  binary: nmap          # executable path or command name
  allowScripts: false   # NSE is off by default
  allowPrivateTargets: true  # intranet/loopback allowed by default; set false for public targets only
  maxConcurrency: 2     # max concurrent nmap processes in one process
```

### nmap detection and installation

This approach needs a real nmap binary (`Ullaakut/nmap` is an exec wrapper, it does not embed a scanning engine). On startup the master/probe **looks it up automatically**:

1. `nmap.binary` in `app.yaml` (an absolute path is used as-is; a command name is resolved through PATH first);
2. common install locations per platform:
   - Linux: `/usr/bin/nmap`, `/usr/local/bin/nmap`, `/snap/bin/nmap`
   - macOS: `/opt/homebrew/bin/nmap`, `/usr/local/bin/nmap`
   - Windows: `C:\Program Files (x86)\Nmap\nmap.exe`, `C:\Program Files\Nmap\nmap.exe`, and so on
3. once found, the actual path is pinned and logged with its version at startup.

When it is not found: **the page's "node availability" states plainly that "no usable nmap was found", lists the paths it tried, and prints the install command for Linux / Windows / macOS**; the scan button also refuses to start with the same explanation. After installing, click "Check nodes" again (`?refresh=1` clears the lookup cache and re-searches) — no restart needed.

```bash
# Linux
sudo apt install -y nmap            # Debian/Ubuntu
sudo yum install -y nmap            # CentOS/RHEL
apk add nmap nmap-scripts           # Alpine

# macOS
brew install nmap

# Windows
# download the self-installer from https://nmap.org/download.html (tick Npcap during install)
# the default path is C:\Program Files (x86)\Nmap\nmap.exe, which this system finds automatically
winget install Insecure.Nmap
```

If it is installed somewhere else, write the absolute path in the matching `conf/app.yaml`:

```yaml
nmap:
  binary: "D:/tools/nmap/nmap.exe"   # or /opt/nmap/bin/nmap
```

A Docker deployment needs nothing extra (the image already has `nmap` + `nmap-scripts`, at the cost of a few dozen MB). `-sS`/`-O` need `NET_RAW` inside the container (already available since it runs as root by default).

## Subdomain discovery (v0.0.8)

A new online tool **`/tool/subdomain`** (sidebar "Domains and certificates" group). It is positioned as a **one-shot, ready-to-use** inventory of subdomain assets, not a replacement for an asset platform:

- **Discovery**: certificate transparency (CertSpotter by default, crt.sh as a fallback), HackerTarget, Wayback historical archives, dictionary enumeration (small/medium plus custom labels), web crawling (home page/robots/sitemap/JS/response headers/well-known), mail and SRV records (MX/SPF/MTA-STS/SRV); Common Crawl is an experimental source, off by default.
- **Validation**: A/AAAA/CNAME (CNAME-only still counts as present), random-label wildcard detection, and authoritative-NS rechecks when a passive source hit fails public resolution; then HTTP status/title/Server/CDN and TLS certificate fingerprints are collected.
- **Results**: classified as "alive / DNS-only / unresolvable", annotated with source, confidence, wildcard and first-seen; search, filtering by source/status, wildcard exclusion, and CSV/XLSX export.
- **Tasks**: quick (about 5-30 seconds, CT/dictionary/crawler) and standard (about 10 seconds to 3 minutes, adding Wayback and mail records depending on the network); concurrency, per-query timeout, total budget, candidate cap and HTTP verification cap are tunable; a failing source does not affect the others, and the progress panel shows the failure reason.
- **Persistence**: completed tasks and results are written to BoltDB (`subdomain_task_table` / `subdomain_history_table`), keeping the latest 50; historical tasks can be reopened/exported/deleted.
- **P1 enhancements**: tick alive subdomains in the results table to **add them to site monitoring in bulk** (existing ones are skipped automatically); tasks for the same root domain can be **compared with the previous run** (new/disappeared/HTTP/state changes); when the target is already monitored the platform's collected URLs/external links/JS are used as `site-data` seeds; advanced parameters support **permutations**, **recursive multi-level** expansion, **certificate SAN feedback** and **subdomain takeover detection**; **custom dictionaries** can be saved/edited/deleted and referenced by tasks.
- **Result judgement**: every result carries an **IP geolocation** and a lightweight **attribution score** (highly related / related / low confidence, based on platform/crawl evidence, same-IP root domain, certificate SAN, wildcards and so on); a CNAME pointing at a known SaaS that resolves to a placeholder page or is unreachable is flagged as **takeover risk** (flagged only, not exploited); results can be **ignored/annotated** and later tasks for the same root domain exclude them automatically.
- **Authorisation**: dictionary enumeration, web crawling, permutations and recursion actively request the target, so "I am authorised to test the target" must be ticked; passive-only sources do not require it.
- **Boundaries**: root domains are derived from the public suffix list; free APIs may rate-limit or time out; no subdomain-takeover exploitation, no scanning unauthorised third parties, and no bypassing logins/paywalls.

## UDP reporting reliability and graceful shutdown (v0.0.8)

Probes report monitoring results over UDP, and the master used to have only one 2048-entry queue that **dropped as soon as it was full**; stopping the process with `SIGTERM` had no shutdown path either, so queued data and BoltDB could be left half-written. In v0.0.8 this became:

**Tiered queues plus an on-disk spool**

| Tier | Content | Queue size | When the queue is full |
| --- | --- | --- | --- |
| High | `Alert` / `Error` lines (alerts, errors) | 1024 | Write to the spool, wait at most 2 seconds; drop only in extreme cases |
| Normal | `Info` lines (regular samples) | 4096 | Write to the spool; drop when the spool is full too |
| Low | `System` / dirty data | 512 | Dropped outright to protect the high-priority path |

- The worker always **takes from the high-priority queue first**, so alerts are never stuck behind regular samples.
- The spool is written as JSONL (body base64-encoded, keeping client IP/port/node name), rotates at 8MB per file, at most 64 files / 128MB; the oldest file is deleted beyond that.
- A background check runs every 3 seconds: when the in-memory queue is idle, spooled entries are pushed back into it; **on startup the master also automatically replays whatever was left unprocessed**.
- Reports that arrive while shutting down are written straight to disk (they do not enter the memory queue) and are recovered on the next start.

**Graceful shutdown**

`master` listens for `SIGINT` / `SIGTERM` and runs, in order:

1. Stop enqueuing into the UDP memory queue (later reports go straight to the spool);
2. `http.Server.Shutdown` (at most 15 seconds, waiting for in-flight requests);
3. Drain the memory queue → close the spool writer (fsync) → replay the spool (at most 10 seconds); on timeout the remaining items are written synchronously;
4. Close BoltDB and exit.

`docker stop` / `systemd stop` / `Ctrl+C` in a terminal all follow this path and no longer call `os.Exit` directly. On the probe side (the `udp_comm` client) the library still handles signals itself, and the master side does not depend on it.

**Observability**

- `GET /api/system/udp-queue` returns the receive/enqueue/drop/spool-write and replay counters, queue lengths, spool file and byte counts, and whether it is still receiving.
- A change summary is logged once a minute (nothing is printed when there were no drops/spool writes/replays, to avoid flooding).

**Configuration** (`master/conf/app.yaml`):

```yaml
udpSpoolDir: "./data/spool/udp/"
```

It defaults to the `data/` directory (the Docker volume `/app/data`), so backlog survives a container restart; pointing it outside the volume loses it on restart.

## Notification delivery and retry (v0.0.8)

Previously a failed email/Webhook send just wrote a log line and dropped the message — you could not tell whether it went out, and there was no way to compensate. In v0.0.8 it became "**persist the record first, deliver asynchronously, retry failures automatically**":

| Stage | Behaviour |
| --- | --- |
| Record persisted | Every email and Webhook delivery for an alert/recovery is first written to `notify_record_table` (channel, event, site, target, body, state, attempt count, failure reason, HTTP status code) |
| Automatic retry | After a failure it retries with **30s / 60s exponential backoff**, **3 times** by default; exhausted records are marked `failed` and can still be retried manually |
| Manual retry | Every failed/pending record on the "notification records" page has a "Retry" button that re-sends immediately (not counted against the automatic retries) |
| Restart recovery | On startup the master requeues records that are still `pending`, so a restart does not lose undelivered notifications |
| Webhook snapshot | The record stores the URL, method, headers and **rendered body** as they were, so a retry is unaffected by later config edits; bot business errors (non-zero errcode/code) also count as failures |
| Email | The record stores the subject and HTML body, and a retry sends with the **current SMTP configuration** (fixing the config and retrying is enough) |
| Pages | Sidebar "Notification records (通知记录)" (`/notify`): KPIs (total/succeeded/failed/pending), filtering by channel and state, search, details with the sent content and failure reason, clearing finished records; there is also an entry in the "Email and notifications" dialog |
| Retention | Notification records follow `alertSaveDay` cleanup; `pending` records are never deleted; "clear finished" is available manually |

Endpoints: `GET /api/notify/list`, `GET /api/notify/info/:id`, `POST /api/notify/retry/:id`, `POST /api/notify/clear`, `GET /api/notify/meta`.

Known boundaries:

- Email retries read the current configuration: if the SMTP settings themselves are wrong, retries keep failing until the settings are fixed.
- Custom headers stored in Webhook records are persisted with the record (sensitive, like the Webhook configuration itself); the list only shows a truncated target address.
- Automatic retries stop after 3 attempts and then depend on a manual "retry"; the retry queue is scheduled in memory and restored from the database after a restart.

## Configuration

Key entries in `master/conf/app.yaml`:

| Setting | Default | Description |
| --- | --- | --- |
| `httpServer.prod` | `18888` | Web and API port |
| `udpServer.prod` | `18889` | Probe communication port |
| `user` | `admin / 123` | Sign-in account, several can be configured; **change it before going live** |
| `jwt.secret` / `jwt.expire` | `website-monitor` / `86400` | Session signing secret and lifetime (seconds) |
| `logPath` | `./log/` | Monitoring log directory (split by day; note the trailing slash) |
| `connCode` / `connSecret` | `qwert` / `abc123!@` | UDP communication secret shared with probes; both ends must match |
| `builtinMonitor` | `true` | Whether the master's built-in probe is enabled |
| `dbPath` | `./data.db` | Database file location; a relative path is resolved once against the working directory and turned absolute, and `WM_DB_PATH` can override it |
| `dnsServers` | built-in list | Public DNS used by the "DNS lookup" online tool, each entry `ip|name`; leave empty for the default list, and validate changes with "check servers" on the tool page |

`monitor/conf/app.yaml`: `master`, `masterHTTP`, `clientName`, `connCode`, `connSecret` — five entries.
With Docker all of these can be overridden by environment variables; the variable table is in [DOCKER.en.md](./DOCKER.en.md#configuration).

## Probe config reconciliation (v0.0.8)

Site configuration is delivered via UDP notifications plus HTTP fetches, but a notification can be lost to a full queue, network jitter or a probe restart; relying on notifications alone produces mismatches — "the master has the site, the probe never loaded it" or "the site was deleted and the probe still monitors it". v0.0.8 added active reconciliation:

| Mechanism | Description |
| --- | --- |
| Config version | When the master serves `/data/all/website`, each site carries `configVersion` (a normalised sha256 of monitoring parameters + keyword rules + monitoring point) and `point` (the monitoring point); the probe stores the version and never recomputes it |
| Probe incremental reconciliation | On startup, on the `websiteAll` notification and every **5 minutes**: diff by `hostID + configVersion`; **unchanged sites keep their original schedule state** and only added/changed sites are rebuilt and removed ones dropped (no more full rebuild that made every site due at the same instant) |
| Active reporting | After reconciling, the probe posts `hostIDs/versions` plus the added/updated/removed/unchanged counts to `/data/reconcile`; a failed fetch is reported as an error too (throttled to 30s) |
| Master verdict | Recomputes the expected versions with the same rules and derives **in sync / pending / fetch failed / not reported**; missing, extra and version-mismatched hostIDs are all listed |
| Automatic correction | On drift it immediately pushes a full `websiteAll` reload to that probe (60s cool-down); the master also runs a per-minute sweep that detects stale reports/drift and re-notifies; if a UDP notification is lost, the probe's periodic reconciliation self-heals within 5 minutes at worst |
| Manual reconciliation | "Reconcile now" per row and "Reconcile all" on the Probes page actively trigger a full config reload |

The Probes page gained a "config sync" column: a state label, `loaded N / expected M`, missing/extra/changed counts and the latest report time; hovering shows the exact hostIDs and probe version.

Security boundary: `/data/reconcile`, like every other `/data/*` endpoint, requires `X-Monitor-Token`; the reported name is the probe's `clientName`, which must be unique within a master.

## Cross-timezone probe time semantics (v0.0.8)

Probes in several regions may run in different timezones. Alerts used to take the local time string reported by the probe as `Date`, while log files were named after the date the master received them, so across timezones or with delayed reports you got "log line time disagreeing with the file-name date" and "ambiguous alert/chart times".

How v0.0.8 handles it:

| Stage | Behaviour |
| --- | --- |
| Probe report | The metrics JSON gained `ts` (UTC Unix seconds) and `tzOffset` (minutes the local timezone is offset from UTC); the log line's `Time` still carries the local time string for compatibility with older masters |
| Master ingest | Prefer `ts` and normalise to **master server local time**; with only `tzOffset` and no `ts`, parse by the offset; with neither (an old probe) keep the previous behaviour |
| Log files | Named after the **normalised master-local date**, guaranteeing the in-line time and the file-name date agree; what is written is rewritten to the normalised time as well |
| Alerts | `AlertData` gained `timeUnix` (0 for old data); `Date` still stores the master-local string for older front ends; paging/order and expiry cleanup prefer `timeUnix` |
| Front end | The alerts page, dashboard alert times and the site drawer's logs/system logs render in the **browser's local timezone** when `timeUnix` is present, falling back to the original string otherwise |
| Charts/reports | Read the normalised log times, so samples from different timezones never land in the wrong date bucket |

Known boundaries:

- Historical logs and alerts have no `ts`, so the probe's original timezone cannot be recovered losslessly and they are still displayed with the original string.
- `ts` comes from the probe's own clock; a badly set probe clock (no NTP) still skews times, so keep NTP configured at deployment.
- Log files are organised by the master's timezone, so chart queries across timezones use the master's date boundaries, while the exact instants on the pages follow the browser timezone.

## System logs: control-group and baseline anomalies do not alert (v0.0.7)

The control group (`contrastUrl`) and Ping exist to tell whether the **probe's own egress network** is healthy; their anomalies describe the probe side and must not be blamed on the site. Therefore:

| Item | Behaviour |
| --- | --- |
| Does it alert | **No**: no alert row, no email, no Webhook, no change to site state |
| Where it is recorded | As `LogType=System` lines in the site's log file, browsable through a new "**system logs**" tab in the site drawer |
| Continuity | The message says "network baseline anomaly (consecutive N-th time)"; on recovery one more line says "network baseline restored (after N consecutive anomalies)" |
| Counting | At most 1 per site per monitoring round (Ping and the control group both failing in the same round count once); the counter resets after recovery |

Caveats:

- Site-level failure detection is unaffected: status codes, timeouts, slow responses, certificates and body keywords still alert under the original rules.
- When the control group and the site "slow down together", the site side already writes a "suspected network jitter" annotation without alerting — the two mechanisms complement each other.
- System logs are browsed day by day in the site drawer; it is the same file as the regular logs, just filtered to `System` lines.

## Data safety (v0.0.7)

All data lives in the single `data.db` file, so three things were done to avoid "the data looks lost":

1. **The database location never drifts**: the path is determined by `dbPath` in `app.yaml` (or `WM_DB_PATH`) and always resolved to an **absolute path**. A relative `./data.db` used to create a fresh empty database when started from another directory, which looked like data loss.
2. **Automatic backup at startup**: before every start the existing `data.db` is copied to `data.db.bak1`, with older copies rolling to `.bak2`…`.bak5` (5 kept). Accidental deletion or corruption can be rolled back directly.
3. **The startup log proves itself**: it prints the absolute database path, file size, backup list, site count and alert count. Seeing "0 sites" immediately reveals the wrong database.

### What if the data file is gone

`master/cmd/dbrecover` can rebuild site configuration from the monitoring logs (the `log/<hostID>_<date>.log` files keep the Host, monitoring URIs, control group and Ping targets):

```bash
cd master
go run ./cmd/dbrecover -dir .          # preview: list the sites that can be recovered
go run ./cmd/dbrecover -dir . -apply   # write them (existing sites are skipped, a backup is taken first)
```

What is recovered is **site entries** (Host / control group / Ping / slow-response threshold); information that is not in the logs (monitoring frequency, alert rule details, collected URL pool, monitoring points, alert history, email and Webhook configuration, API-testing and stress/penetration reports) cannot be rebuilt and must be reconfigured.

## Data and storage

```
data.db                            # BoltDB: sites, alert rules, alerts, requester (records/saved requests), API testing, stress testing, penetration testing, email and Webhook configuration
log/<hostID>_<YYYYMMDD>.log        # monitoring logs, split by site + day (logPath is configurable)
```

- BoltDB takes an **exclusive single-process** file lock: one `data.db` can only be opened by one master, so do not run several instances sharing a data directory.
- Backup: stop the master and archive `data.db` plus `log/`; with Docker you can simply run
  `docker compose exec master tar czf - -C /app/data . > wm-data.tar.gz`.
- Logs are not cleaned up automatically yet; delete historical files as needed or add a scheduled job.

## Directory structure

```
master/          # console: routers → handler → dao → entity, business (collection), udpServer, builtin (built-in probe)
master/apitest/  # API-testing execution engine: variable substitution, JSONPath, assertions, variable extraction, batch execution
master/runtask/  # stress/penetration "probe execution" task registry (master dispatch, probe callback, multi-node aggregation)
master/reqtask/  # requester "run on a chosen probe" in-memory tasks (master dispatch, probe callback)
master/porttask/ # port scan "local/selected probe" in-memory tasks (state and result polling)
master/scantask/ # in-memory tasks shared by ICMP scan / WWW service scan (different config and result types carried as Kind + any)
master/mactask/  # MAC address scan "local/selected probe" in-memory tasks
master/stressguard/ # false-alert silencing during stress tests (impact window + target-site identification)
master/ccpreflight/ # CC stress pre-flight: low-intensity requests, automatic stop on blocking, metric aggregation and reports
master/nmaptask/ # Nmap deep-scan tasks (local/probe state machine, cancellation, TTL)
monitor/nmapscan/ # Nmap scanning engine (-sV/-O/NSE, availability probing, multi-target sharding)
master/dnsx/     # lightweight DNS client (UDP/TCP, timeout control) used by online tools and site collection
master/iploc/    # IP geolocation: built-in offline database (data 2026.12, shipped with the binary) + configurable HTTP endpoint
master/icp/      # ICP filing-number extraction: home/section page fetching + footer location + regex normalisation + contact extraction
master/report/   # inspection report: scans monitoring logs per site × day, produces the daily summary, site summary and Excel/CSV export
master/certtask/ # in-memory task and progress for batch certificate checks (the master checks all HTTPS sites with 4 concurrent workers)
third_party/ipgeo-sdk/ # reader SDK for the built-in IP offline database (no third-party dependencies; sources in its README / NOTICE)
monitor/         # probe: business (monitoring loop and remote tasks), handler (notification/query callbacks)
monitor/stress/  # stress-test engine (shared by master and probes): concurrent workers, QPS limiting, metric aggregation
monitor/pentest/ # penetration-test engine (shared by master and probes): SQLi/XSS/sensitive paths/headers/CORS/method checks
monitor/stressmodel/ / pentestmodel/ # stress/penetration data models (shared; master/entity is an alias)
monitor/requester/ # requester HTTP executor (shared by master and probes)
monitor/portscan/ # TCP/UDP port-scan engine, shared by the master host and probes
monitor/icmpscan/ # ICMP Echo scanning engine (CIDR/ranges/lists, raw sockets)
monitor/wwwscan/  # WWW service scanning engine (HTTP/HTTPS fingerprinting on web ports)
monitor/macscan/  # LAN MAC address scanning (TCP probes to trigger ARP + reading the system neighbour table)
docker/          # container entrypoint scripts
Dockerfile       # multi-stage build with two targets, master / monitor
docker-compose.yml
DOCKER.md        # Docker deployment guide (Chinese)
DOCKER.en.md     # Docker deployment guide (English)
README.en.md     # this English README
TODOLIST.en.md   # English roadmap
design/          # UI design drafts
_doc/            # screenshots
```

## FAQ

- **A probe stays offline / cannot register**: check that the master's `18889/udp` is reachable, that `connCode/connSecret` match on both ends, and that `clientName` is ≤7 characters and not duplicated.
- **A site shows "waiting for probe"**: no probe is online, or the probe has not fetched the configuration yet; first confirm on the "Probes" page that a node is online. When a probe starts before the master's HTTP server it retries fetching the configuration itself, so a short wait is usually enough.
- **Why did the built-in probe stop sampling**: it yields while an external probe keeps reporting the site; but if an external probe is online yet not reporting (for example it never fetched the configuration), the built-in probe takes over so a site does not stay on "waiting for probe" forever. Set `builtinMonitor: false` to switch it off completely.
- **The chart/response time is empty**: the data comes from logs reported by probes — check that a probe is running, that the site has produced Health logs, and that the queried range contains data.
- **DNS lookups are slow or some servers always time out**: the tool page marks each server's status; delete the persistently failing addresses from `dnsServers` in `app.yaml` — one failing server does not block the page (1.5s per server, 8s total cap).
- **IP geolocation is inaccurate / I want another data source**: the built-in offline database is used by default (data updated to **December 2026**, shipped with the binary, no network needed); "IP geolocation settings (IP 属地设置)" (left sidebar "IP geolocation", the button next to the IP input, the avatar menu in the top-right, or `/tool/ip?ipset=1`) switches to Alibaba Cloud/Tencent Cloud/Baidu Cloud or a custom HTTP endpoint, with a test call available before saving and immediate effect afterwards; regenerate the offline database roughly every six to twelve months (see [`third_party/ipgeo-sdk/README.website-monitor.en.md`](./third_party/ipgeo-sdk/README.website-monitor.en.md)).
- **Where is the data and how do I back it up**: see "Data and storage" above.
- **The ICP filing number comes back empty**: this tool extracts it from **information published on the page** (footer/bottom/filing link), not from an MIIT query; when the number is an image or rendered by JS it cannot be read. Tick "deep crawl" to also fetch about/contact and similar section pages, or open the site footer manually. The result is a reference, not official verification.

More troubleshooting (ports, permissions, timezones, upgrades) is in [DOCKER.en.md](./DOCKER.en.md) and the in-app "Instructions" page.

## Development

```bash
# run each from the repository root (the master depends on the monitor source, so both must be from this repository)
(cd master  && go build ./... && go vet ./... && go test ./...)
(cd monitor && go build ./... && go vet ./... && go test ./...)
```

- Go version: `go.mod` declares 1.19, and the 1.25 toolchain was used for verification.
- The front end is server-side templates (`master/views`, delimiter `{[ ]}`) plus vanilla JS and Vue 3; all static assets are localised with no CDN dependency.
- The single style entry point is `master/static/css/theme.css`; new pages should reuse its design tokens and component classes.
- After changes, run `go vet ./...` once and confirm that pages such as `/instructions` and `/home` still render.

## Security and cautions

- The default account password, `jwt.secret` and `connCode/connSecret` are all example values and **must be changed before going live**.
- Port scans / SYN half-open scans / MAC address scans are network diagnostic tools that **can actively reach intranet/loopback targets** (they do not apply the requester, API-testing, stress-test or Webhook `allowPrivateTargets` SSRF restriction); restrict who can sign in and use them only inside trusted networks.
- The `/data/*` endpoints probes use to fetch configuration rely on a **shared secret** (the `X-Monitor-Token` header, taken as `dataToken` or `connSecret`) and do not authenticate individual probes. Anyone holding the secret can read site configuration and URL pools and can fetch pending requester / port-scan / MAC-scan / stress-test / penetration tasks by task ID; task IDs are random, but still deploy the master on an intranet or restrict sources at a reverse proxy, and rotate the secret periodically.
- The built-in penetration/scanning tools are only for **authorised** targets; be careful with online Ping, scanning and similar features in production.
- Monitoring is purely black-box: it only sends requests from outside and reads responses, and installs nothing on the target site.

## Changelog

**v0.0.8**

- Added **probe/master config reconciliation**: site configuration is delivered with a version number and monitoring point; the probe diffs incrementally on startup/notification/every 5 minutes (unchanged sites keep their schedule state) and actively reports the reconciliation result; the master derives in-sync/pending/fetch-failed, re-sends the full configuration on drift, and the Probes page gained a "config sync" column plus per-probe "reconcile now" and "reconcile all".
- Fixed the full-config notification "clear first, rebuild after" behaviour that made every site due at the same instant and produced a request spike; deleted sites now have their local URL/monitoring-point caches cleaned up.
- Added **cross-timezone probe time semantics**: probe metrics carry `ts`/`tzOffset`, the master normalises to server-local time before ingest and writes logs by the normalised date; alerts gained `timeUnix`, sorting/cleanup prefer the timestamp, and the alerts page/dashboard/site logs render in the browser timezone; old probes and old logs fall back to the original time string.
- Added **notification delivery and retry**: email/Webhook deliveries first persist a notification record, failures retry automatically with 30s/60s exponential backoff (3 times by default), manual retries and master-restart recovery are supported; a new "notification records" page (`/notify`) shows succeeded/failed/pending, attempt counts, failure reasons and the sent content.
- Online tools gained **subdomain discovery** (`/tool/subdomain`): certificate transparency (CertSpotter, crt.sh as fallback), dictionary enumeration, web crawling, Wayback archives and mail/SRV records aggregated across sources; discovery comes first, then validation (A/AAAA/CNAME, authoritative-NS rechecks for passive hits, random-label wildcard noise reduction), then HTTP/TLS fingerprints; results filter by source/liveness/confidence, export as CSV/XLSX, and have task history; completed tasks persist to BoltDB, so history survives a restart.
- Added the **CC stress pre-flight** (`/test/cc`, below penetration testing in the sidebar): low-intensity browser-like requests (random UA/Referer, `_cc` cache busting, optional TEST-NET XFF) observing 403/429/503 blocking, error rate and P95; it stops automatically on repeated blocking, with hard caps of 20 concurrency / 60s / 100 QPS; reports persist to BoltDB, keeping the latest 50.
- Online tools gained the **Nmap deep scan** (`/tool/nmap`, sidebar "Network" group): -sV service versions, -O OS fingerprints and an NSE script allow-list; local or probe execution, multi-probe target sharding with source nodes labelled; node availability pre-check, target-format and intranet-policy validation, NSE off by default, timeout kills the process; reports export as JSON/Markdown and keep the latest 50.
- Dependency alignment: both modules pull in `github.com/Ullaakut/nmap/v4@v4.0.1` (MIT), the `go` directives are explicitly `1.25.0`, and the toolchain is still 1.25.x.
- **UDP reporting reliability**: the report queue became three tiers (Alert/Error first), and a full queue writes an on-disk spool instead of dropping; the spool is capped at 128MB and replays automatically at startup and when idle; `GET /api/system/udp-queue` and a per-minute summary log were added.
- **Graceful shutdown**: the master handles SIGINT/SIGTERM — stop UDP enqueueing → HTTP shutdown → drain queue/write to disk → close the database — so `docker stop` no longer hard-exits.
- The version number moved to `v0.0.8`.

**v0.0.7**

- Stress tests / penetration tests support **execution on selected probes and concurrent multi-probe runs**: stress concurrency is split across nodes and penetration checks are rotated across nodes, with the master aggregating one report.
- The stress and penetration engines moved down into `monitor/`, shared by the master host and the probes.
- Online tools gained **TCP/UDP port scanning** (with multi-probe concurrent sharding and aggregation), **TCP SYN half-open scanning** (Linux + root/CAP_NET_RAW), **MAC address scanning** (LAN ARP/neighbour table), **ICMP scanning** (CIDR/range batch liveness probing) and **WWW service scanning** (service fingerprinting on web ports); the latter two can run on a selected probe.
- Port scanning dropped the 200-port cap, warning instead of blocking when a scan runs long; scan tools no longer apply the requester's intranet SSRF restriction.
- The stress-test chart shows per-second RPS and average duration on hover.
- UI: online tools became **grouped in the left sidebar with one URL per tool** (`/tool/tdk`, `/tool/portscan`…, groups collapsible); the right drawer got wider and the alert detail's "monitoring URI" wraps so it is fully visible; tool pages share the "scan/query" wording and a confirmation for dangerous actions.
- Alert noise reduction: **N consecutive failures before alerting, M consecutive successes before recovery, startup grace, jitter window**, all configurable per site.
- Site monitoring no longer selects a probe per site: **all probes monitor all sites**, and the built-in probe became a per-site fallback (yielding as soon as any external probe really reports that site); the "selected probe" field in "Monitoring settings" was removed.
- Added **body keyword alerts**: a page whose body contains sensitive words such as "database error / system exception / 502 Bad Gateway" alerts; only visible text is matched and exception words are supported.
- Added the **inspection report and daily summary**: availability / average and P95 response / alert count / certificates expiring soon aggregated per day, with site and alert details per date; site filtering and export to Excel (4 sheets: overview / daily summary / site summary / alert detail) and CSV, at most 31 days per run.
- Certificate monitoring moved into the main site-monitoring UI: **certificate column and filter in the site list**, a **certificate status bar with check-now at the top of the site drawer**, and a dedicated **`/cert`** certificate page (all-site certificate states, sorting by days remaining, per-site checks, check all); probe certificate metrics land in `WebsiteStatusTable` so the list reads them directly.

**v0.0.6**

- Collected URLs can be deleted individually and "re-collected" (with a collecting state).
- Stress-test error logs keep the raw error, count and second of occurrence; false monitoring alerts are silenced automatically during a stress test.
- Penetration-test reports can be exported as Markdown / JSON.
- When the site and the control group slow down together, only an annotation is logged and no alert is raised.

## Contributing

Since 2026-11-26 the architecture and requirements are set by a human and the implementation is carried out by AI. Issues and PRs are welcome; for the roadmap see [TODOLIST.en.md](./TODOLIST.en.md).

## License

[MIT](./LICENSE)
