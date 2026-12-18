# 内置 IP 属地离线库（ipgeo-sdk）

**简体中文** | [English](./README.website-monitor.en.md)

本目录是 [IPlocation](https://github.com/mangenotwork/IPlocation) 项目中 `sdk/` 的**内置副本**，
供 website-monitor 的 `master/iploc` 包使用：默认用它解析 IP 属地，不联网、无配额。

- 代码：`ipgeo.go` / `format.go` / `lookup.go`（模块 `github.com/ipgeo/ipgeo-sdk`，零第三方依赖）
- 数据：**不在此目录**，已放到 [`master/iploc/data/ipgeo.ipdb`](../../master/iploc/data/ipgeo.ipdb)，
  由 master 通过 `go:embed` 打进二进制；数据与代码分开放，便于单独更新数据文件。
- 模块替换：`master/go.mod` 里 `replace github.com/ipgeo/ipgeo-sdk => ../third_party/ipgeo-sdk`。

## 数据版本

| 项 | 值 |
|---|---|
| 数据更新至 | **2026 年 12 月**（`meta.version = 2026.12.08`） |
| 覆盖 | 境内省级/市级 + 运营商；境外国家级（IPv4 可带城市，IPv6 仅国家） |
| 体积 | 约 14 MB（随 master 二进制分发，运行时整文件加载） |

更新策略：**建议每半年到一年重新生成一次**。运营商 IP 段与境外数据变化后，旧库会出现
“地址漂移/查不到”的情况；如果业务对精度要求高，直接在页面「IP 属地设置」里换成
阿里云 / 腾讯云 / 百度云或自建 HTTP 接口，不必等待离线库更新。

## 重新生成数据

在 IPlocation 仓库根目录执行（需要先准备 `data/bundle/CURRENT`）：

```bash
go run ./cmd/ipgeod tool sdk --bundle data/bundle/CURRENT --out sdk/data/ipgeo.ipdb
```

然后把生成的 `ipgeo.ipdb` 覆盖到本项目的 `master/iploc/data/ipgeo.ipdb`，
并同步更新 `master/iploc/config.go` 中的 `OfflineDataVersion` 与本文件的版本表，重新编译 master。

## 许可与署名

代码 MIT（见 [LICENSE](./LICENSE)），数据遵循上游许可，分发时必须保留：

```
IP data by DB-IP (https://db-ip.com) — CC BY 4.0
ip2region (https://github.com/lionsoul2014/ip2region) — Apache-2.0
china-operator-ip (https://github.com/gaoyifan/china-operator-ip) — MIT
RIR delegation statistics from APNIC (https://ftp.apnic.net/stats/apnic/)
```

详细字段与语义见 [FORMAT.md](./FORMAT.md) 与 [NOTICE](./NOTICE)。
