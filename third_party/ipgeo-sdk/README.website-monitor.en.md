# Built-in IP Geolocation Offline Database (ipgeo-sdk)

[简体中文](./README.website-monitor.md) | **English**

This directory is a **built-in copy** of `sdk/` from the [IPlocation](https://github.com/mangenotwork/IPlocation) project,
used by the `master/iploc` package of website-monitor: by default, it resolves IP geolocation with no network access and no quota.

- Code: `ipgeo.go` / `format.go` / `lookup.go` (module `github.com/ipgeo/ipgeo-sdk`, zero third-party dependencies)
- Data: **not in this directory**; it has been placed at [`master/iploc/data/ipgeo.ipdb`](../../master/iploc/data/ipgeo.ipdb),
  and is embedded into the binary by master via `go:embed`; data and code are kept separate so the data file can be updated on its own.
- Module replacement: `replace github.com/ipgeo/ipgeo-sdk => ../third_party/ipgeo-sdk` in `master/go.mod`.

## Data Version

| Item | Value |
|---|---|
| Data updated through | **December 2026** (`meta.version = 2026.12.08`) |
| Coverage | Within China: province/city level + carriers; outside China: country level (IPv4 may include city, IPv6 country only) |
| Size | About 14 MB (distributed with the master binary; the whole file is loaded at runtime) |

Update strategy: **regenerating every six months to a year is recommended**. After carrier IP ranges and overseas data change, the old database will exhibit
"address drift / lookups that return nothing"; if the business requires high accuracy, switch directly to
Alibaba Cloud / Tencent Cloud / Baidu Cloud or a self-hosted HTTP interface on the "IP Geolocation Settings" page, without waiting for an offline database update.

## Regenerating the Data

Run from the root of the IPlocation repository (requires `data/bundle/CURRENT` to be prepared first):

```bash
go run ./cmd/ipgeod tool sdk --bundle data/bundle/CURRENT --out sdk/data/ipgeo.ipdb
```

Then overwrite this project's `master/iploc/data/ipgeo.ipdb` with the generated `ipgeo.ipdb`,
and update `OfflineDataVersion` in `master/iploc/config.go` and the version table in this file accordingly, then recompile master.

## License and Attribution

The code is MIT (see [LICENSE](./LICENSE)); the data follows the upstream licenses, and the following must be retained when distributing:

```
IP data by DB-IP (https://db-ip.com) — CC BY 4.0
ip2region (https://github.com/lionsoul2014/ip2region) — Apache-2.0
china-operator-ip (https://github.com/gaoyifan/china-operator-ip) — MIT
RIR delegation statistics from APNIC (https://ftp.apnic.net/stats/apnic/)
```

For detailed fields and semantics, see [FORMAT.md](./FORMAT.md) and [NOTICE](./NOTICE).
