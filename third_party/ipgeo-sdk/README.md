# ipgeo-sdk — 静态 IP 资源 + 零依赖 Go 库

> **本目录是内置副本**：website-monitor 的 `master/iploc` 默认使用它解析 IP 属地。
> 数据文件已移到 `master/iploc/data/ipgeo.ipdb`（随 master 二进制分发），
> 当前数据更新至 **2026 年 12 月**，建议每半年到一年更新一次。
> 宿主机项目的接入说明、版本表与更新步骤见
> [README.website-monitor.md](./README.website-monitor.md)。

给其他项目用的**单文件** IP 属地库：把 ip2region、DB-IP City Lite、china-operator-ip、
APNIC 公开统计合并成一个 `.ipdb` 文件，配一个只依赖标准库的 Go 读取库。
不联网、不需要服务、不需要配置，`Open()` 一次即可。

- 文件：`sdk/data/ipgeo.ipdb`（约 7 MB，由 `ipgeod tool sdk` 生成）
- 依赖：**零第三方依赖**（`net/netip`、`os`、`encoding/binary`、`encoding/json`）
- 内存：整文件加载，约 7 MB；查询无锁、并发安全、无分配
- 粒度：境内省级/市级 + 运营商，境外国家级（IPv4 可带城市，IPv6 仅国家）

## 1. 目录

```
sdk/
  go.mod              独立模块 github.com/ipgeo/ipgeo-sdk
  ipgeo.go            类型、Open、Lookup、Meta
  format.go           文件格式读取（头/段/字符串池/二分）
  lookup.go           地址分类 + 离线裁决（与服务端规则一致）
  FORMAT.md           .ipdb 二进制格式规范
  data/ipgeo.ipdb     静态资源（生成物，已随仓库提供）
  ipgeo_test.go       单测 + 基准
```

## 2. 使用

```go
import (
    "net/netip"

    "github.com/ipgeo/ipgeo-sdk"
)

func main() {
    db, err := ipgeo.Open("data/ipgeo.ipdb")
    if err != nil {
        panic(err)
    }
    defer db.Close()

    r := db.Lookup(netip.MustParseAddr("220.181.38.148"))
    fmt.Println(r.Country, r.Province, r.City, r.ISP, r.Level, r.Confidence)
    // CN 北京市  <空>  电信 province 90

    if r2, err := db.LookupString("8.8.8.8"); err == nil {
        fmt.Println(r2) // 8.8.8.8 US/Mountain View (city, conf=88)
    }
}
```

未发布到公网模块代理时，用本地 `replace`：

```
require github.com/ipgeo/ipgeo-sdk v0.0.0
replace github.com/ipgeo/ipgeo-sdk => /path/to/IPlocation/sdk
```

需要把数据嵌入二进制（不落盘）时：

```go
//go:embed ipgeo.ipdb
var ipdb []byte

db, err := ipgeo.OpenBytes(ipdb)
```

## 3. API

| 符号 | 说明 |
|---|---|
| `Open(path string) (*DB, error)` | 打开资源文件（整文件读入内存） |
| `OpenBytes(raw []byte) (*DB, error)` | 从已加载字节打开（`embed` 场景） |
| `(*DB) Lookup(netip.Addr) Result` | 查询；无锁、并发安全、零分配 |
| `(*DB) LookupString(string) (Result, error)` | 严格解析后查询 |
| `(*DB) Meta() Meta` / `Version() string` | 数据版本与统计 |
| `(*DB) Size() int` / `Close() error` | 内存占用；关闭（幂等） |
| `Result` | `IP, Country, Province, City, ISP, Level, Confidence, Flags` |
| `Level` | `LevelUnknown / LevelCountry / LevelProvince / LevelCity` |
| `Flags` | `FlagPrivate / FlagCGNAT / FlagReserved / FlagConflict` |

`Flags` 是位掩码（无分配），用 `r.Flags.Has(ipgeo.FlagCGNAT)` 判断。

## 4. 数据覆盖与语义

| 场景 | 数据来源 | 输出 |
|---|---|---|
| 是否中国 | china-operator-ip `china-rir46` ∪ APNIC CN | 决定走境内/境外规则 |
| 境内省份/城市 | ip2region v4/v6 | 中文省名 + 城市 |
| 境内运营商 | china-operator-ip 分运营商段 | 电信/联通/移动/教育网/科技网/鹏博士 |
| 境内省级交叉校验 | DB-IP v4 中国省区间 | 一致 90 分，冲突 70 分 + `conflict` |
| 境外国家 | DB-IP v4 区间 / IPv6 `/32` 多数票 | ISO 代码 |
| 境外城市 | ip2region（仅 IPv4） | 英文城市名，参考级 |

与服务端（`internal/adjudicate` 的离线路径）保持同一套优先级与置信度：

```
境内：两库省份一致 90 → 单库 75/90 → 冲突 70 → 仅"是中国" 60
境外：两库一致 88/95 → 冲突 60（清空城市）→ 未知 0
私有/CGNAT/保留：直接 unknown + 标志，不查表
```

**与在线服务的差异**（刻意为之，见第 6 节）：
- 不含 overlay 校正层、不跑旁证（RDAP/RIPEstat/Cymru），结果是纯离线快照；
- 境外城市取自 ip2region（服务端用 DB-IP 城市），个别地址城市名会不同；
- IPv6 只输出国家级（境外）或省市级（中国区）。

## 5. 重新生成数据

资源文件由仓库根目录的服务工程生成（生成器复用服务端的数据解析器）：

```bash
# 需要先有 data/bundle/CURRENT（见仓库根 README 的数据更新章节）
go run ./cmd/ipgeod tool sdk --bundle data/bundle/CURRENT --out sdk/data/ipgeo.ipdb
```

生成过程约 1–3 分钟（要遍历 DB-IP 的 600 万+ IPv4 网络与 IPv6 网络树），
输出会打印每张表的条目数与文件大小。

## 6. 设计取舍

- **为什么转成自有格式而不是直接读 xdb/mmdb**：SDK 若解析 xdb+mmdb 需要数百行解析器
  且极易在极端数据上出错；生成时一次性转换，运行时只做定长二分查找，简单、快、可测。
- **为什么单文件**：便于 `embed`、便于随二进制分发、避免路径/权限问题。
- **为什么 IPv6 只到 /32 国家**：DB-IP 的 IPv6 城市级网络有 2600 万条，直接打包会让文件
  膨胀到数百 MB；按 /32 多数票压缩后仅 30 万条、约 2.4 MB，国家精度足够。
- **为什么保留 ip2region 全量 v4**：它是境内省市的唯一中文来源，也顺带提供境外城市兜底。

## 7. 许可与署名

代码 MIT（见仓库根 `LICENSE`）；数据遵循各自上游许可，分发时必须保留：

```
IP data by DB-IP (https://db-ip.com) — CC BY 4.0
ip2region (https://github.com/lionsoul2014/ip2region) — Apache-2.0
china-operator-ip (https://github.com/gaoyifan/china-operator-ip) — MIT
RIR delegation statistics from APNIC (https://ftp.apnic.net/stats/apnic/)
```

格式细节见 [FORMAT.md](FORMAT.md)。
