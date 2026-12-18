# Subdomain discovery tool (v0.0.8): plan pool and selection recommendations

[简体中文](./subdomain-tool-plan.md) | **English**

> Status: proposal review draft, **contains no code changes**.  
> Input: the 4 routes you proposed (online APIs / brute-force enumeration / DNS resolution / crawler scraping).  
> Output: additional plan pool, comparison matrix, recommended combination, delivery form, and the questions that need your decision.  
> Note: the third-party APIs/services mentioned here are examples only; quotas, availability and terms are subject to real testing before integration.

## 0. Conclusion first

1. **All 4 of your routes are kept**, but they do not solve the same problem:
   - Online APIs and crawlers lean "passive/side-channel": they are responsible for speed and breadth;
   - Brute-force enumeration and DNS resolution lean "active/mainline": they are responsible for new assets and accuracy;
   - Passive-only misses new subdomains that have not been indexed; active-only misses assets in history/internal/certificates.
2. **The 6 directions most worth adding** (ordered by cost-performance):
   - **Continuous use of CT certificate transparency** (not just a one-off crt.sh query, but treating it as a data source + incremental monitoring);
   - **Web archives / public crawlers** (Wayback CDX, Common Crawl, urlscan; free and no key required);
   - **Own DNS provider APIs** (the most accurate source for your own domains, zero false positives);
   - **Reuse of in-platform data** (certificates, external links, JS, ICP, keywords of already-monitored sites);
   - **Search and code-hosting dorks** (`site:`, GitHub/GitLab, to dig out internal/pre-prod domains);
   - **Attribution scoring + subdomain takeover detection** (turning "a pile of domains was found" into "which are usable, which are risky").
3. **Not recommended for v0.0.8**: ASN large CIDR scanning, NSEC3 walking, App reverse engineering, the whole commercial passive DNS suite. These are either heavy, expensive, or carry high false-positive/compliance risk, and suit v0.1.x.
4. **Recommendation: v0.0.8 should do the "standard tier", but in two batches**:
   - First batch MVP: free sources + wordlist + DNS validation + crawler + archive + result export;
   - Second batch enhancements: own DNS API + CT incremental + internal data + mail/SRV records + permutations + one-click onboarding.

---

## 1. Your 4 plans: positioning, strengths, and pitfalls that must be handled

| No. | Plan | What it really solves | Strengths | Pitfalls that must be handled |
|---|---|---|---|---|
| A1 | Online APIs (third-party passive APIs) | Get data that others have already collected/observed | Fast, zero probing, can get historical subdomains | Free APIs are unstable/rate-limited/need a key; data goes stale; a single source misses things; an API failure must not bring down the whole task |
| A2 | Brute-force enumeration (wordlist × DNS) | Actively discover subdomains that are neither indexed nor in certificates | Controllable, can run offline, reproducible | The wordlist sets the ceiling; wildcard resolution causes a lot of false positives; DNS rate limits/IP bans; takes long; must query all three record types A/AAAA/CNAME |
| A3 | DNS resolution | Validate whether a candidate really exists | Low cost, accurate | Treating it only as "validation" wastes its protocol-layer capabilities: direct authoritative NS queries, NSEC, AXFR, SRV/mail records can all be used for discovery (see group C) |
| A4 | Crawler scraping | Find the domains "the business actually uses" from pages/JS/responses | Zero third-party dependency, can find internal/API domains | JS rendering/anti-crawling/login walls; only covers the reachable part from entry points; must limit depth/page count/size; don't treat third-party external domains as subdomains |

**Summary**: A1+A4 are "passive/side-channel", A2+A3 are "active/mainline". Real coverage comes from the combination, not from any single point.

---

## 2. Additional plan pool

### B. Passive/side-channel data sources (send no packets or very few)

| No. | Plan | What it does | Value | Pitfalls and cost |
|---|---|---|---|---|
| B1 | CT certificate transparency (in-depth usage) | Fetch certificate SAN/CN from crt.sh / certspotter / CT logs; can subscribe to the certstream real-time stream | Covers many subdomains that "appear only in certificates"; enables continuous monitoring of new certificates | crt.sh often returns 502/is slow, needs retry/caching/dedup by cert ID; wildcard certificates only give `*.example.com`, which must be expanded again with a wordlist |
| B2 | Passive DNS / historical DNS | SecurityTrails, VirusTotal, Farsight DNSDB, ThreatBook (微步)/QiAnXin (奇安信), etc. | Can get historical subdomains that have been deleted/renamed | Most are paid/rate-limited; many historical records are already dead, so liveness validation is mandatory |
| B3 | Web archives / public crawlers | Wayback CDX, Common Crawl index, urlscan.io, archive.today | Free, no key (CDX/CC), can get hosts from historical page URLs | Data lags; many old pages; CDX results can be huge, so limit with `collapse`/host filtering; urlscan search may need a key |
| B4 | Search engine and code-hosting dorks | `site:*.example.com`, Bing/Baidu/Yandex; GitHub/GitLab/grep.app/Sourcegraph for CI, Dockerfile, nginx.conf, README, test scripts | Can dig out internal/pre-prod domains, SaaS configuration, accidentally committed certificates/keys | Search engines anti-crawl/incomplete results; code search needs a token; may hit someone else's project with the same name, so attribution judgement is mandatory |
| B5 | Cyberspace mapping platforms | FOFA / Quake / Hunter / ZoomEye / Shodan / Censys / BinaryEdge / Netlas | Direct search by domain/cert/icon/JARM syntax, broad coverage | Almost all require a key/quota; coverage differs a lot between domestic and overseas platforms; results need attribution filtering |
| B6 | Fingerprint correlation (lateral expansion) | favicon mmh3, JARM, certificate SHA256/SPKI, HTTP body/title hash, Google Analytics/AdSense ID, TXT verification token | Can find same-organization assets that are "neither in certificates nor in wordlists" | Shared templates/CDNs cause false positives; medium-to-high implementation cost; needs manual confirmation |
| B7 | IP neighbor-site reverse lookup | reverse IP services, Bing `ip:`, Shodan hostname, PTR, direct TLS handshake on an IP to get the default certificate SAN | Virtual hosts on shared IPs, forgotten old sites | Neighbor sites on CDN/cloud IPs are unrelated to the target, so false positives are high; actively scanning IPs requires rate limiting |
| B8 | ASN / WHOIS organization dimension | Find other CIDRs of the organization via ASN, then reverse-map domains via PTR/TLS certificates; reverse WHOIS to find other domains of the same registrant | Self-hosted enterprise assets (non-SaaS) | High volume, slow, easily blocked; only suitable for deep mode; cloud provider ASNs are meaningless |
| B9 | Own DNS provider APIs | Pull zone records via Cloudflare / Alibaba Cloud (阿里云) / DNSPod / Tencent Cloud (腾讯云) DNS APIs | The most accurate source for your own domains, zero false positives, includes internal records | Requires user authorization/API key; only covers that zone; keys must be stored encrypted |
| B10 | In-platform data reuse + self-built passive DNS | Certificates of monitored sites, URL collection results, external links, JS resources, ICP, TDK/keywords, historical DNS query results | Unique, zero external dependency; can correlate the same company's assets across sites | Data fields must be added first (see 5.7); the privacy boundary must be written clearly; results need deduplication and expiry |

**Key notes**

- **The two usages of B1 must be kept separate**:
  - "Query once" is just one source of A1;
  - "Continuous data source" treats CT as asset monitoring: daily incremental pull + certstream real-time filtering + new certificates written to the database + diff alerts. The latter is the point that sets it apart from ordinary subdomain tools.
- **B3 is the cheapest high-coverage supplement**: Wayback CDX and Common Crawl are both free and need no key, and are especially good at recovering "old domains in historical pages". Note that CDX must have its return volume limited (`collapse=urlkey`, `fl=original`, filter by host), and Common Crawl collection names change, so take the latest index.
- **B9 is the right posture for "own assets"**: if this platform's main users are site owners, DNS provider APIs are more accurate than any brute-force. Do 1-2 providers first (Cloudflare + Alibaba/DNSPod), don't integrate four at once.
- **B10 is the platform's unique advantage**: the existing `WebSiteUrl` already has `AllUri/ExtLink/JsLink`, and `WebsiteInfo` has certificates, ICP, TDK; extracting these hosts as seeds is closer to users' real assets than external APIs. But existing certificates only store the single `DNSName` value, with no SAN list, so reverse lookup via historical certificates requires extending the fields first.

### C. Active DNS protocol-layer techniques (a deeper form of A3)

| No. | Plan | What it does | Value | Pitfalls and cost |
|---|---|---|---|---|
| C1 | DNSSEC NSEC/NSEC3 walking | NSEC walks the chain directly; NSEC3 precomputes wordlist hashes and then queries NSEC3 records | Can get the whole zone (when the target has DNSSEC enabled and no blacklist) | Few targets, complex implementation; NSEC3 has salt/iteration counts; recommend deep mode |
| C2 | AXFR zone transfer + CHAOS version probing | Send `AXFR` to the authoritative NS; identify BIND via `version.bind` | One shot gets everything when misconfigured, extremely low cost | The vast majority refuse; don't retry at high frequency; low success rate, but trying once per domain is worth it |
| C3 | Direct authoritative NS queries + multi-perspective resolution | Don't ask local recursion/public caches, ask the authoritative NS directly; compare across multiple probes/regions/public DNS | Avoids caches and ISP hijacking; detects split-horizon (different internal vs external resolution); distributed probes can bypass single-IP rate limits | Authoritative NS may rate-limit/ban; must control QPS; must handle DNSSEC/EDNS |
| C4 | Mail/service discovery record derivation | MX, SPF (`a:`/`mx:`/`include:`/`exists:`), DMARC, DKIM selector, MTA-STS, BIMI, TLS-RPT, SRV (`_sip`/`_xmpp`/`_ldap`/`_kerberos`/`_autodiscover`/`_caldav`) | Directly exposes `mail`, `autodiscover`, `sso`, `vpn` and other subdomains; most enumerators don't do this | TXT multi-string/quotes must be parsed correctly; DKIM selectors must be guessed; SRV hit rate depends on the target |
| C5 | Wildcard resolution detection and false-positive reduction (required) | Resolve a random label × N times, record the returned IP/content; if a candidate matches the wildcard, mark it "suspected wildcard resolution" | Decides whether the results are usable | Wildcard behavior differs across NS/regions; CDN returns different IPs; must compare "content fingerprints", not just IPs |
| C6 | DoH/DoT resolution channel + AAAA | Batch-resolve via Cloudflare/Google DoH; must query AAAA | Bypasses local port 53 blocking; covers IPv6-only assets | DoH also has QPS limits; reachability differs domestically; it is only a channel and does not change discovery logic |

**Key notes**

- **C3 is the key to performance and accuracy**: the existing `master/dnsx` defaults to "one server × one query", and the tool page fans out to 17 servers for comparison. Enumeration cannot fan out to 17 servers for every candidate, otherwise a 10k wordlist is amplified into 170k queries. The right approach: batch on 1-2 trusted resolvers + re-check hits/uncertain items with the authoritative NS.
- **C5 must be done**: without wildcard resolution detection, a subdomain tool's result table will be full of false positives where "any name resolves".
- **C1/C2 are not recommended as the v0.0.8 mainline**: C2 can be an easter egg of "try once per task"; C1 has a high implementation cost, so do it when there is clear demand.

### D. Application-layer content mining (a deeper form of A4)

| No. | Plan | What it does | Value | Pitfalls and cost |
|---|---|---|---|---|
| D1 | JS/frontend assets | API base, internal domains, comments, source maps, third-party SDK configuration inside bundles | Can find domains that are really in use, such as `api.`, `static.` | Minification/obfuscation; source maps are not always there; must limit size |
| D2 | Response headers and well-known | CSP's `report-uri`/`connect-src`, CORS, `Link`, `Location`, `Alt-Svc`, `/.well-known/security.txt`, `openid-configuration`, SAML metadata, `mta-sts.txt`, `change-password` | Often literally contains internal domains/SSO domains | Header values must be parsed, not string-matched; some are third-party domains |
| D3 | Site files plus errors/redirects | `robots.txt`'s `Sitemap:`, `sitemap.xml`, `ads.txt`/`app-ads.txt`, `crossdomain.xml`, `humans.txt`, 404/redirect pages, canonical/hreflang, `dns-prefetch`/`preconnect`, HTML comments, Swagger/OpenAPI `servers` | Covers `report.`, `sso.`, `api.`, `static.`, etc. | Must filter by host; don't collect third-party CDN/advertising domains |
| D4 | Mobile/App static analysis | Domains and API base inside APK/IPA | Covers API domains unique to the App | Needs samples/upload/decompilation, heavy; compliance-sensitive; recommend a later version |

**Key notes**

- The crawler part should not only scrape `<a href>`. Truly high-value information often sits in: `dns-prefetch/preconnect`, CSP, `security.txt`, `openid-configuration`, Swagger, HTML comments, `sitemap`. These are "zero-cost, high-hit" locations.
- For JS files set caps (2MB per file, total page count/total file count), and only extract hosts, do not execute JS.

### E. Candidate generation strategies (to improve wordlist hit rate)

| No. | Plan | What it does | Value | Pitfalls and cost |
|---|---|---|---|---|
| E1 | Naming pattern learning + permutations | Learn patterns from discovered labels (env-service/region-env), generate `dev-api`, `api-dev`, `api.prod`, `api1`, `api-old`, etc. (alterx/dnsgen idea) | Higher hit rate than a static wordlist; can find new environments of the same pattern | Combinatorial explosion, must be limited/budgeted; needs deduplication and priority |
| E2 | Semantic/LLM wordlist generation | Generate candidates from site titles/keywords/company names/product names/pinyin/industry terms, then combine with environment/role words | Works well for Chinese sites/brand words; usable as a wordlist source | LLM cost/hallucination; generated words must be filtered by length/charset; page content may contain prompt injection, so it may only be treated as data with a constrained output format |
| E3 | Recursive/iterative discovery | Use discovered subdomains as new seeds (especially multi-level subdomains: `dev.api.example.com`) | Can dig up second/third-level subdomains | Hierarchy explosion; limit depth (2-3 levels recommended) and total volume |
| E4 | Cloud/SaaS naming conventions | S3/OSS buckets, GitHub Pages, Vercel/Netlify, Heroku, Azure default domains, identified together with CNAME suffixes | Can find subdomains "hosted on the cloud" and takeover risk | Crosses into third-party assets, so attribution must be careful; candidates/marks only |

### F. Validation, attribution, and productization (not "discovery", but what decides usability)

| No. | Plan | What it does | Value | Pitfalls and cost |
|---|---|---|---|---|
| F1 | Multi-protocol liveness validation | DNS (A/AAAA/CNAME) → TCP → TLS (certificate/SAN/expiry) → HTTP (status code/title/Server/CDN/redirect) | Turns "resolves" into "alive, and what it is" | Limit redirects/timeouts/size; don't put pressure on the target |
| F2 | Subdomain takeover detection | Dangling CNAME pointing at an unclaimed S3/GitHub Pages/Heroku/Azure/Shopify, etc.; dangling NS | High-value risk discovery | Mark only, never exploit; requires a vendor fingerprint library; false positives need manual confirmation |
| F3 | Attribution scoring | Same certificate organization/same favicon/same GA/same IP neighbor/same registrant → confidence; third-party SaaS/unrelated neighbor sites get down-weighted | Solves "too many results, don't know which belong to the target" | Rules must be explainable; shared templates/CDNs cause false positives |
| F4 | Result model / diff / export | Store results per task; new/alive/dead; firstSeen/lastSeen; source; confidence; diff by domain; CSV/XLSX export | Makes the tool reusable and deliverable | Storage and retention policy; sensitive internal domains need export control |
| F5 | Closing the loop into monitoring | One-click add selected results to site monitoring; scheduled rescan; new-subdomain alerts; certificate monitoring; asset list | Forms a loop with the "website monitoring (网站监测)" platform, which is the biggest differentiation | Must handle site already exists/probe failure/probe selection |
| F6 | Distributed probes + budget/rate limiting | Run enumeration on designated probes (multiple egress IPs, multi-region DNS perspectives); per-source QPS, total request count, time budget, failure degradation | Improves stability, bypasses single-IP rate limits | Probes need a new executor and `/data` reporting; tasks/results must be persistable |

---

## 3. Comparison matrix (for decision-making)

Legend: coverage ★★★ high / ★★ medium / ★ low; cost low/medium/high; compliance risk low/medium/high; stage 1=MVP, 2=standard, 3=deep, 4=later.

### 3.1 Your 4 routes + group B

| No. | Coverage | Cost | Dependency | False positives | Compliance | Stage |
|---|---|---|---|---|---|---|
| A1 Online APIs | ★★★ (depends on source) | low-medium | free + key | low | low | 1 |
| A2 Brute-force enumeration | ★★ | medium | none | medium (wildcard resolution) | medium | 1 |
| A3 DNS resolution/validation | validation type | low | none | low | low | 1 |
| A4 Crawler | ★★ | medium | none | low-medium | medium | 1 |
| B1 CT deep/incremental | ★★★ | low-medium | free (key optional) | low | low | 1 (query) / 2 (incremental, real-time) |
| B2 Passive DNS | ★★★ | low | paid/key | low-medium (historical expiry) | low | 3 |
| B3 Archive/public crawlers | ★★ | low | free | low-medium | low | 1-2 |
| B4 Search/code dorks | ★★ | low-medium | free + key | medium | low-medium | 2 |
| B5 Mapping platforms | ★★★ | medium | paid/key | medium | low-medium | 3 |
| B6 Fingerprint correlation | ★★ | high | free/paid | medium-high | low | 3 |
| B7 IP neighbor sites | ★ | medium | free + key | high | medium | 3 |
| B8 ASN/WHOIS | ★★ | high | free + paid | medium | high | 4 |
| B9 Own DNS API | ★★★ (own domains only) | low | key | very low | low | 1-2 |
| B10 Internal data | ★★ | medium | none | low | low | 2 |

### 3.2 Groups C/D/E/F

| No. | Coverage/effect | Cost | Dependency | False positives | Compliance | Stage |
|---|---|---|---|---|---|---|
| C1 NSEC/NSEC3 | ★ (but complete) | high | none | low | low | 4 |
| C2 AXFR | ★ | low | none | low | medium | 2-3 (try once) |
| C3 Direct authoritative query/multi-perspective | improves accuracy/speed | medium | none | low | low | 2 (can be merged into 1) |
| C4 Mail/SRV | ★★ | low | none | low | low | 2 |
| C5 Wildcard detection | reduces false positives (required) | low | none | — | low | 1 |
| C6 DoH/AAAA | supplementary channel | low-medium | free | low | low | 2 |
| D1 JS assets | ★★ | medium | none | low | medium | 2 |
| D2 Headers/well-known | ★★ | low | none | low | low | 2 |
| D3 Files/error pages | ★★ | low | none | low | low | 1-2 |
| D4 App reverse engineering | ★★ | high | none | low | high | 4 |
| E1 Permutations | ★★ | low-medium | none | medium | low | 2 |
| E2 LLM wordlist | ★★ | medium | key | medium | low | 3 |
| E3 Recursive discovery | ★★ | low | none | medium | low | 2 |
| E4 Cloud/SaaS naming | ★ | low | none | medium | low-medium | 3 |
| F1 Multi-protocol validation | required | medium | none | low | low | 1 |
| F2 Takeover detection | risk discovery | medium | none | medium | medium | 3 |
| F3 Attribution scoring | reduces false positives | medium | none | — | low | 2-3 |
| F4 Results/diff/export | product essential | low | none | — | low | 1 |
| F5 Onboarding/scheduling/alerts | differentiation | medium | none | — | low | 2 |
| F6 Distributed/budget | stability | medium-high | none | — | low | 2 |

---

## 4. Recommended combination (three tiers, for you to choose)

### Tier A: lightweight MVP (recommended for the first batch of v0.0.8)

**Goal: within one week, produce a "usable subdomain tool", without integrating paid sources.**

- **A1 free online sources**: crt.sh + certspotter + HackerTarget (failure downgrade, result caching).
- **A2 wordlist enumeration**: built-in small (~1k) / medium (~10k) wordlists; concurrency 100-200, 1.5s per query, total volume/duration budget.
- **A3 DNS validation**: A/AAAA/CNAME; wildcard resolution detection; re-check hits with the authoritative NS.
- **A4 Crawler**: reuse the existing site URL collection results + fetch homepage/robots/sitemap/JS + response headers/well-known.
- **B3 Archive**: Wayback CDX + Common Crawl (free).
- **C5 wildcard detection, F1 liveness validation, F4 result table/diff/CSV-XLSX export**.

**Deliverables**: `/tool/subdomain` page, task progress, result table (source/liveness/HTTP/certificate/IP), export.  
**Rough estimate**: 3-5 person-days (excluding UI polish and testing).

### Tier B: standard (recommended as the target form for v0.0.8)

On top of A, add:

- **B1 CT incremental**: cache by root, daily increments, certificate SAN reverse lookup;
- **B9 Own DNS API**: first integrate 1-2 of Cloudflare + Alibaba/DNSPod;
- **B10 Internal data**: certificates/external links/JS/ICP/keywords of monitored sites as seeds;
- **C4 mail/SRV records**, **C6 AAAA/DoH**;
- **D1/D2/D3 crawler deepening**;
- **E1 permutations**, **E3 recursion (limit 2 levels)**;
- **F3 attribution scoring**, **F5 one-click onboarding + scheduled rescan + new-subdomain alerts**;
- optional **F6 distributed probes** (if multiple egress points are required from the first release).

**Rough estimate**: 6-10 person-days.  
**Recommendation**: if v0.0.8 still has tasks such as nmap, CC stress testing, SQLi/XSS, prioritize A + B1/B9/B10/F5 and put the rest in v0.0.9/v0.1.x.

### Tier C: deep (v0.1.x)

- **B2 commercial passive DNS**, **B4 search/code dorks**, **B5 mapping platforms**, **B6 fingerprint clustering**, **B7 IP neighbor sites**, **B8 ASN/WHOIS**;
- **C1 NSEC3**, **C2 AXFR**, **D4 App**, **E2 LLM wordlist**, **E4 cloud/SaaS naming**, **F2 subdomain takeover**;
- **B1 real-time CT alerts** (certstream filtering + new certificate alerts).

**Principle**: all of these are made as "switch + key configuration", off by default; without a key/quota they don't appear or are greyed out, to avoid shipping a pile of sources that can't be used.

### Not recommended for now

- Full ASN CIDR scanning: high volume, slow, easily blocked, high compliance risk.
- NSEC3 walking: complex to implement, few targets hit.
- App reverse engineering: sample acquisition/decompilation/copyright issues are heavy.
- The whole commercial passive DNS suite: validate demand with free sources first, then enable by key.

---

## 5. Delivery form (design only, no code)

### 5.1 Entry point and page

- New tool page `/tool/subdomain`, placed in the sidebar "Domains and certificates (域名与证书)" group (next to `/tool/whois`, `/tool/icp`, `/tool/ssl`).
- Page sections:
  1. **Target and authorization (目标与授权)**: domain/URL input, normalized root domain, authorization confirmation (required for active enumeration/crawler);
  2. **Data sources (数据源)**: card-style switches showing "free/needs key/configured/unavailable", supporting single-source testing;
  3. **Wordlist and generation (字典与生成)**: small/medium/custom upload; permutations switch; recursion depth; max candidates;
  4. **Advanced (高级)**: resolvers, execution probe, concurrency, timeout, total budget (QPS/request count/duration);
  5. **Progress (进度)**: per-source "done/failed/skipped/time taken/candidate count", a single source failing does not block;
  6. **Result table (结果表)**: host, source tags, DNS, IP, HTTP status/title/Server/CDN, certificate, confidence, firstSeen/lastSeen, actions (add to monitoring/copy/export);
  7. **Diff page (差异页)**: compare with the previous task for the same root, new/disappeared/alive changes;
  8. **History (历史任务)**: list, rerun, delete, export.

### 5.2 Backend modules

- `master/subdomain`: engine + data source adapters + candidate generation + validation;
- `master/handler/subdomain.go`: parameter validation, task start/status/cancel/export/onboarding;
- `master/dao/subdomain.go`: task and result persistence (Bolt);
- `master/routers`: register `/api/tool/subdomain/*`;
- Task management: use the existing `master/scantask` with a `KindSubdomain` added, or a standalone `subdomain.TaskManager` (standalone recommended, because results and diffs must be persisted).

### 5.3 Data source adapter interface (suggested)

```go
// Illustrative only, no code will land
type Candidate struct {
    Host   string
    Source string
    // Optional: bring DNS/HTTP evidence back directly to reduce secondary queries
}

type Source interface {
    Name() string
    Passive() bool          // Whether it is a passive source (sends no packets to the target)
    RequiresKey() bool
    Run(ctx context.Context, req *Request) ([]Candidate, error)
}
```

- Each source has its own timeout, its own failures, its own quota; **one source failing must not bring down the task**.
- Source results all enter the `Candidate` pool, then get deduplicated, validated, scored.
- Source health check: `GET /api/tool/subdomain/sources` returns availability / whether a key is configured / the last error; the page provides a "test source (测试源)" button.

### 5.4 Tasks and budget

```go
type Budget struct {
    QPS          int           // Max DNS/HTTP requests per second
    MaxDNS       int           // Total DNS queries
    MaxHTTP      int           // Total HTTP validations
    MaxPages     int           // Crawler page count
    Timeout      time.Duration // Total duration
    MaxCandidates int          // Candidate cap (prevents permutation explosion)
}
```

- Defaults should be conservative (e.g. concurrency 100, QPS 50, total duration 10 minutes); the page can adjust them but with a cap.
- On 429/403 automatically slow down/stop that source; don't take the target down for the sake of coverage.

### 5.5 Data model (suggested)

```go
type SubdomainTask struct {
    ID        string
    Root      string
    Mode      string   // passive/active/full
    Sources   []string
    Wordlist  string
    Probe     string   // empty = master
    Status    string
    Progress  map[string]SourceProgress
    Counts    TaskCounts
    CreatedAt int64
    FinishedAt int64
    Error     string
}

type SubdomainHost struct {
    Root       string
    Host       string
    Sources    []string
    FirstSeen  int64
    LastSeen   int64
    DNS        DNSRecord   // A/AAAA/CNAME/MX/TXT
    IPs        []string
    HTTP       HTTPFinger  // status/title/server/cdn
    Cert       CertFinger  // subject/issuer/SAN/notAfter
    Takeover   Takeover    // provider/evidence
    Confidence int         // 0-100
    Tags       []string    // new/alive/dead/wildcard/cdn/internal
    State      string
}
```

- Tables: `subdomain_task_table`, `subdomain_host_table`; hosts use `root|host` as the key, which makes cross-task deduplication and diff easy; the task table keeps history.
- Retention policy: tasks/results are cleaned by day count; exported sensitive internal domains are the user's own responsibility.

### 5.6 Draft API

| Method | Path | Description |
|---|---|---|
| POST | `/api/tool/subdomain/start` | Start a task (root, sources, wordlist, budget, probe, confirmAuthorized) |
| GET | `/api/tool/subdomain/task/:id` | Status/progress/counts |
| POST | `/api/tool/subdomain/cancel/:id` | Cancel |
| GET | `/api/tool/subdomain/result?taskId=&filter=` | Result paging/filtering |
| GET | `/api/tool/subdomain/diff?root=` | Diff against the last task |
| GET | `/api/tool/subdomain/export?taskId=&format=csv\|xlsx` | Export |
| GET | `/api/tool/subdomain/sources` | Source list/health/whether a key is needed |
| POST | `/api/tool/subdomain/source/test` | Single-source test |
| POST | `/api/tool/subdomain/add-monitor` | Add selected results to site monitoring |
| GET | `/api/tool/subdomain/history?root=` | History tasks |

### 5.7 Integration with existing code (verified against the repository)

- **`master/dnsx`**: currently only supports A/AAAA/CNAME, and `Resolve` judges "CNAME only, no A/AAAA" as `StatusError`. In subdomain enumeration, CNAME-only is also an existing asset, so this judgement cannot be reused directly; you need to extend record types (TXT/MX/SRV/NSEC3) or switch to `Query` to query each type.
- **`dao.rootDomain`**: only hardcodes 14 second-level suffixes (`com.cn`, `co.uk`, etc.), truncating the rest at the last two segments. `www.example.com.br` would be truncated to `com.br`, and `foo.github.io` also goes wrong. The subdomain tool must use eTLD+1, so the recommendation is to use `golang.org/x/net/publicsuffix` directly (`x/net v0.10.0` is already in `master/go.mod`) or maintain a PSL table.
- **`entity.SSLCertificateInfo`**: only has the single `DNSName` value, no SAN list; to use historical certificates for "SAN reverse lookup/same-certificate correlation", the fields must be extended first.
- **`entity.WebSiteUrl`**: already has `AllUri/ExtLink/JsLink/ImgLink`, and can be used directly as crawler seeds and as a source of external-link hosts.
- **`scantask`**: already has local/probe task modes for `KindIcmp`/`KindWWW`; a subdomain task is better served by a standalone manager (results/diffs must be persisted), but its "notify probe → pull config from /data → POST result" pattern can be reused.
- **Export**: `github.com/xuri/excelize/v2` is already a direct require, and `master/report` already has the CSV/XLSX export pattern, so reuse it directly.
- **Secrets**: `iploc` already has AES-GCM configuration encryption and masked display; API keys can reuse the same `SetConfigSecret` approach.
- **Page**: tools are separate routes (`/tool/portscan`, `/tool/icmp`, etc.), and the subdomain tool should also be a separate page; don't stuff a lot of logic into the existing `tool.html` single page.

### 5.8 Security and compliance

- Active enumeration/crawler/takeover detection: `confirmAuthorized` is mandatory (refer to the confirmation mechanism used in penetration testing), and the authorization time must be recorded in results/logs.
- Passive sources: also hint "only public data is queried", comply with each API's ToS; don't bypass login/paywalls.
- Rate limiting: per-source QPS, total request count, total duration; auto slowdown/stop on 429/403; random delay + custom UA.
- No exploitation: takeover detection only marks evidence, does not register/claim; no directory brute-forcing, no WAF bypassing.
- API key: encrypted storage, masked on the page, never printed in logs; custom API addresses must pass SSRF validation.
- Results: internal domains may be sensitive; export/sharing is the user's responsibility, and task results are cleaned per the retention policy.

---

## 6. The 6 questions that need your decision

| No. | Question | Options | My recommendation |
|---|---|---|---|
| D1 | Product positioning | A. Serve only "your own sites" (authorization + own DNS API)<br>B. Also allow passive queries on third-party domains<br>C. Do both, with mandatory authorization in active mode | C (lenient passive, strict active) |
| D2 | Which tier for v0.0.8 | A lightweight / B standard / C deep | B, but split into "first batch/second batch" |
| D3 | Whether to integrate paid sources | None / 1-2 (FOFA, Quake, Shodan, SecurityTrails, VirusTotal) | Not yet; validate with free sources; enable when keys exist |
| D4 | Execution location | master local only / support designated probes in the first release | Local first, probes as the second batch (F6) |
| D5 | Whether to do continuous monitoring | One-off tasks only / scheduled rescan + new-subdomain alerts + real-time CT stream | At least "scheduled rescan + new-subdomain alerts"; real-time CT can come later |
| D6 | Result loop | Export only / one-click add to site monitoring + certificate monitoring | Do one-click onboarding; this is the platform's differentiation |
| D7 | Wordlist strategy | Built-in only / allow upload / add LLM generation | Built-in + upload; LLM later (E2) |

---

## 7. Acceptance criteria and testing suggestions

**Functionality**
- For a self-built test domain (containing A, AAAA, CNAME-only, wildcard resolution, SRV, mail, DNSSEC subdomains), it can discover and correctly classify them;
- Compared with public results such as crt.sh / subfinder, coverage is not lower than their union (minor source differences allowed);
- The result table can filter by source/liveness/confidence, and can export CSV/XLSX;
- Tasks can be cancelled, a single source failing doesn't affect the whole, failure reasons are visible;
- A second scan of the same root can diff correctly (new/disappeared);
- Selected results can be added to site monitoring, without duplicate additions.

**Performance**
- 10k wordlist + 3 record types completes under a conservative budget (actual time depends on the resolvers and network, no hard commitment);
- Wildcard-resolution domains won't produce a large number of false positives;
- Auto slowdown on 429/403, without taking the target down.

**Security**
- Unauthorized targets cannot start active mode;
- API keys never appear in logs/API responses in plaintext;
- Custom API addresses cannot reach intranet/metadata addresses (SSRF validation).

**Testing suggestions**
- A self-built fake DNS server (refer to the injection approach in `dnsx_test.go`) + httptest mock data sources;
- Use a temporary `conf/app.yaml` to disable `builtinMonitor`, to avoid built-in probes interfering with E2E;
- Frontend: use jsdom to verify page mounting, progress, result table, export buttons;
- Real E2E: use a self-built test domain, don't stress-test unauthorized third-party domains.

---

## 8. Reference tools (borrow ideas, don't copy code)

- Passive source aggregation: subfinder, assetfinder, findomain;
- Active/comprehensive: amass, theHarvester, SpiderFoot, recon-ng;
- High-speed DNS: massdns, puredns, dnsx;
- Permutations: alterx, dnsgen;
- HTTP fingerprinting: httpx;
- Takeover detection: the takeover template idea in nuclei;
- Ports/services: naabu (can connect with the nmap embedding in v0.0.8).

---

## 9. One-sentence recommendation

**For v0.0.8, first do the "pluggable data sources + DNS validation + result onboarding" standard tier: free sources (CT/archive/crawler/wordlist) as the foundation, own DNS API and internal data for differentiation, paid mapping/passive DNS behind key switches later.** This keeps the release from being dragged into "big and complete", while leaving plenty of extension room for the asset mapping of v0.1.x.

---

## 10. Final recommendation for the online-tools edition (added 2026-12-16)

> Your clarification is: **add a "subdomain discovery (子域名探索)" tool inside "online tools (在线工具)", not build a standalone asset mapping platform**.  
> This section narrows things down again under the constraints of online tools; the earlier sections remain as the plan pool.

### 10.1 First, draw the boundary: online tools ≠ asset platform

| Dimension | Online tools (what we do this time) | Asset platform (for later) |
|---|---|---|
| Usage | Enter a domain → click start → wait for results → export/onboard | Scheduled tasks, continuous monitoring, asset inventory |
| Duration | Seconds to a few minutes | Hours, long-running |
| Prerequisites | **Runs even without any key configured** | Can integrate paid sources/keys/own DNS |
| Results | The result table of a single task | Cross-task history, diff, alerts, graphs |
| Execution location | master local | Distributed probes, multiple egress points |
| False-positive requirement | Must be low (users see it on the spot) | Can be reviewed in the background |

**Conclusion**: online tools keep only the capabilities that "can finish computing this time and produce results even without a key configured"; don't stuff heavy, slow, key-requiring, or sample-requiring capabilities in here, otherwise the first-use experience will be very poor.

### 10.2 Plan combinations suitable for these online tools

#### P0: must-do for the v0.0.8 first release

| Feature | Corresponding plans | Why it suits online tools |
|---|---|---|
| Certificate transparency passive collection | A1 + B1 (query capability only) | Free, fast, high coverage; CertSpotter by default, crt.sh as backup (that API often returns 502/404) |
| Wordlist enumeration + DNS validation | A2 + A3 + C3 + C5 | The tool's core "active discovery"; must include wildcard resolution detection |
| Web crawler scraping | A4 + D1 + D2 + D3 | Can find the `api/static/report/sso` that the business really uses; can reuse the existing collection capability |
| Free archive sources | B3 | Wayback CDX + Common Crawl, free, no key needed, supplements historical domains |
| Mail/SRV records | C4 | Cheap to implement, directly hits `mail/autodiscover/sso`, very suitable for "one-click discovery" |
| Liveness validation and fingerprinting | F1 | The result table must have status code/title/certificate/CDN, otherwise users can't judge |
| Result table/export | F4 | An online tool's deliverable is "viewable, filterable, exportable" |

#### P1: recommended in the same version or right after

| Feature | Corresponding plans | Notes |
|---|---|---|
| Confidence/attribution | F3 (lightweight rules) | Sort by source weight + wildcard penalty + HTTP evidence, without heavy fingerprint clustering |
| One-click add to monitoring | F5 | Add selected results to site monitoring, forming the platform loop |
| Permutations | E1 | Enable with limits, improving wordlist hit rate while avoiding combinatorial explosion |
| Recursive discovery | E3 | Limited to 2 levels, only expanded for already-discovered multi-level subdomains |
| Subdomain takeover detection | F2 | As an optional switch; only marks dangling CNAMEs, does not exploit |
| Auto-importing monitored site data | B10 (lightweight) | If the input domain is already under monitoring, automatically treat collected URLs/certificates as seeds, with zero external dependency |

#### P2: not suitable for the first release, leave extension slots

| Plan | Why it doesn't suit online tools |
|---|---|
| B9 own DNS provider API | Requires account authorization/configuration, an "asset platform" capability; can become a settings item later |
| B2 commercial passive DNS | Requires a key/paid, low free quota, can't be the default experience |
| B4 search/code dorks | Search engines anti-crawl/unstable results, code search needs a token; better suited to semi-automatic investigation |
| B5 cyberspace mapping | Almost all require a key/quota, result attribution is noisy |
| B6 fingerprint clustering | Requires building an index/large numbers of external queries, heavy; online tools can't wait |
| B7 IP neighbor sites / B8 ASN | Slow, high false positives, high compliance risk |
| C1 NSEC3 / C2 AXFR | Few targets/low success rate; C2 can be an easter egg of "try once in passing", not a mainline |
| D4 App reverse engineering | Requires samples/decompilation, completely unsuitable for online tools |
| E2 LLM wordlist | Cost/hallucination/prompt injection, not for now |
| F6 distributed probes | Requires probe executors and data reporting, a later capability |
| Real-time CT stream / scheduled rescan | Not a "one-off task", belongs to asset monitoring; don't stuff it into the tool page |

### 10.3 If you could only pick one plan

**Pick CT certificate transparency (crt.sh + certspotter)**: free, needs no key, highest coverage, lightest to implement; the most solid first cornerstone for an online tool.  
But CT alone looks "thin", so the actual first-release recommendation is to do these 5 things together: **CT + wordlist + DNS validation + crawler + archive**; missing any one of them noticeably hurts the experience.

### 10.4 Suggested tool page interactions

- **Input (输入)**: domain / URL / `www` subdomain are all accepted; normalized uniformly to the root, and the page shows "will explore `example.com`".
- **Mode (模式)**:
  - Quick (快速), the default: CT + small wordlist + homepage/robots/sitemap, about 5-30 seconds;
  - Standard (标准): CT + medium wordlist + crawler + Wayback + mail/SRV, about 10 seconds-3 minutes;
  - Deep (深度): plus permutations + recursion (limit 2 levels) + takeover detection, longer, with an explicit warning.
- **Data sources (数据源)**: card-style switches, only "free, no key" sources enabled by default; sources needing a key are greyed out with the hint "enable after configuration".
- **Advanced**: wordlist (built-in small/medium/custom), concurrency, single-query timeout, total duration, max candidates; "probe selection" doesn't appear in v1.
- **Progress (进度)**: per-source "done/failed/skipped/time taken/candidate count", a single source failing does not block.
- **Results (结果)**:
  - KPIs: total / alive / DNS only / suspected wildcard / new;
  - Columns: host, sources, A/AAAA/CNAME, IP/location, HTTP status, title, Server/CDN, certificate, confidence, first seen;
  - Filters: alive only, by source, has HTTP, non-CDN, exclude wildcard resolution;
  - Actions: copy, export CSV/XLSX, add to monitoring.
- **History (历史)**: task list for the same root, can rerun/view/delete; diff can go in P1.

### 10.5 Suggested scope and effort for v0.0.8

- **P0 first release**: the 7 items above, rough estimate **4-6 person-days** (including page, APIs, export, basic tests; excluding polish).
- **P1 enhancements**: confidence, one-click onboarding, permutations, recursion, takeover switch, rough estimate **+3-5 person-days**.
- **P2**: wait for v0.0.9/v0.1.x, enable item by item by key/demand.

**Recommendation**: for v0.0.8, make P0 solid first; within P1, prioritize "one-click onboarding + confidence", since these two best reflect the platform's value; takeover detection and recursion can be deferred.

### 10.6 Technical landing points (integration with existing code)

- Page: `/tool/subdomain`, sidebar "Domains and certificates" group; a separate template, not stuffed into the existing `tool.html` single page.
- Backend: `master/subdomain` (engine + data source adapters), `master/handler/subdomain.go`, `master/dao/subdomain.go`, `master/routers` registering `/api/tool/subdomain/*`.
- Tasks: a standalone `subdomain.TaskManager` (results and history must be persisted), no need to force-fit `scantask`.
- DNS: extend `master/dnsx` with TXT/MX/SRV queries beyond A/AAAA/CNAME; fix the "CNAME-only judged as error" semantics; batch only on 1-2 trusted resolvers, and re-check hits with the authoritative NS.
- root: use `golang.org/x/net/publicsuffix` (`x/net v0.10.0` already in go.mod) to replace `dao.rootDomain`'s 14 hardcoded suffixes.
- Crawler: reuse the existing URL collection approach, but tool tasks must not write `WebSiteUrl`, to avoid polluting site data; limit page count/size/timeout.
- Export: reuse the CSV/XLSX pattern of `excelize` and `report`.
- Onboarding: call the existing site-add API; the default monitoring configuration must be explicit (to avoid one-click adding a pile of sites "with no alert rules configured").
- Not doing: probe execution, real-time CT stream, scheduled rescan, paid sources, own DNS API (these go into the asset platform version).

### 10.7 One-sentence conclusion

**Online tools "subdomain discovery (子域名探索)" first release = CT + wordlist enumeration + DNS validation (including wildcard resolution) + crawler + free archives + mail/SRV + result table/export; confidence, one-click onboarding, permutations, recursion go in the second batch; paid sources, own DNS API, ASN, NSEC3, App, probes, real-time CT are all deferred.**

