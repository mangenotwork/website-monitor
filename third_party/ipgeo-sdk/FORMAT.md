# ipgeo.ipdb 资源文件格式（v1）

单文件、只读、可直接内存加载的 IP 资源格式。由 `ipgeod tool sdk` 生成，
由本目录的 Go 库读取。所有整数 **大端序（big-endian）**；地址键使用网络字节序
（IPv4 4 字节，IPv6 16 字节）；所有区间 **有序且互不重叠**。

## 1. 整体布局

```
+----------------+  0
| 固定头 128B     |
+----------------+  128
| meta JSON      |  （UTF-8，长度见头部 bundleLen 字段）
+----------------+  align8(128 + bundleLen)
| section 0      |
| section 1      |
| ...            |
+----------------+
```

## 2. 固定头（128 字节）

| 偏移 | 长度 | 类型 | 含义 |
|---|---|---|---|
| 0 | 8 | bytes | 魔数 `IPGEOSDK` |
| 8 | 2 | uint16 | 格式版本（当前 1） |
| 10 | 2 | uint16 | flags（保留，0） |
| 12 | 2 | uint16 | 头部长度（128） |
| 14 | 2 | uint16 | meta 长度 |
| 16 | 4 | uint32 | 生成时间（Unix 秒） |
| 20 | 4 | uint32 | 保留 |
| 24 | 96 | 12×{uint32 offset, uint32 count} | 段表（offset 相对文件起点，count 为元素数） |

## 3. 段表

| id | 名称 | 元素步长 | 元素布局 | 说明 |
|---|---|---|---|---|
| 0 | strings | 变长 | `uint16 len` + UTF-8 字节 | 字符串池；索引 0 恒为空串 |
| 1 | records | 16 | `cc u32, province u32, city u32, isp u32` | ip2region 区域元组（值为字符串池下标） |
| 2 | v4 region | 12 | `start u32, end u32, payload u32` | ip2region v4 世界区间；payload = records 下标 |
| 3 | v6 region | 36 | `start[16], end[16], payload u32` | ip2region v6，仅中国区（CN/HK/MO/TW） |
| 4 | v4 country | 12 | `start, end, payload u32` | DB-IP v4 国家区间；payload = 字符串下标 |
| 5 | v4 cn province | 12 | `start, end, payload u32` | DB-IP v4 中国省级区间；payload = 字符串下标 |
| 6 | v6 /32 country | 8 | `key u32, payload u32` | IPv6 前 32 位 → 国家（DB-IP 多数票） |
| 7 | china v4 | 8 | `start u32, end u32` | china-operator-ip ∪ APNIC CN |
| 8 | isp v4 | 12 | `start, end, payload u32` | 分运营商段；payload = 组合标签字符串下标（如“电信/联通”） |
| 9 | china v6 | 32 | `start[16], end[16]` | 同上，IPv6 |
| 10 | isp v6 | 36 | `start[16], end[16], payload u32` | 同上，IPv6 |

## 4. 查询语义

IPv4：
1. `v4 region` 二分得到 ip2region 记录；
2. `v4 country` 二分得到 DB-IP 国家；`v4 cn province` 得到 DB-IP 中国省；
3. `china v4` 命中或任一库国家属于 CN/HK/MO/TW → 走境内规则，否则境外；
4. `isp v4` 提供运营商标签（优先于 ip2region 的 ISP）。

IPv6：
1. `v6 region`（仅中国区）得到省市；
2. `v6 /32 country` 得到境外国家；
3. `china v6` 判定中国归属。

境内裁决（与 server 的 `internal/adjudicate` 离线路径一致）：
- 两库省份一致 → `level=province, confidence=90`，有市则 `level=city`；
- 两库省份冲突 → 取 ip2region、清空市、`confidence=70`、`conflict` 标志；
- 单库有省 → `confidence=75`（若有市则 90）；
- 只有“是中国” → `level=country, confidence=60`。

境外裁决：
- DB-IP 国家优先，与 ip2region 一致且 ip2region 有市 → `level=city, confidence=88`；
- 两库国家冲突 → 取 DB-IP、清空市、`confidence=60`、`conflict`；
- 只有国家 → `level=country, confidence=95`（IPv6 /32 路径为 95）。

保留/私有/CGNAT 地址直接返回 `unknown` + 对应标志，不查表。

## 5. 兼容性约定

- 读取器遇到未知的 `formatVersion` 会直接报错，不会误读；
- 新增段只允许追加 id，已有 id 的语义与步长不可变；
- 生成器与读取器的段 id / 步长常量分别在 `cmd/ipgeod/tool_sdk.go` 与
  `sdk/format.go` 中，修改时必须同步更新本文件与两处常量。
