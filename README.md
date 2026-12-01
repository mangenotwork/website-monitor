# website-monitor
网站监测平台。支持分布式监控与测试web项目,拥有接口测试,压力测试,渗透测试,请求调试功能,内置dns查询,证书查询,Whois查询,Ping,扫描等工具

![](./_doc/_img/wm_home.png)

![](./_doc/_img/wm_m.png)

![](./_doc/_img/wm_tool.png)

## 告知:  从20261126开始，AI介入迭代开发
后续的迭代由人来制定和设计架构，AI负责执行，协同突破难题，对这个项目感兴趣的朋友可以提PR也可以提需求

## 注意
监测只作为客观巡查网站的稳定性，内置各种探测工具，渗透工具请勿在生产环境使用。

## Docker 部署
`master` 与 `monitor` 都提供了镜像构建与 compose 编排，一条命令起一套环境：

```bash
docker compose up -d --build
# 管理端 http://<宿主机IP>:18888 ，默认账号 admin / 123
```

- 只构建镜像：`docker build --target master -t website-monitor/master:latest .`（`--target monitor` 同理）
- 数据（BoltDB + 监测日志）落在命名卷 `master-data`，容器重建、镜像升级都不丢
- 配置默认由环境变量注入，也可以挂载 `conf/app.yaml` 完全接管
- 探针可多副本、可跨主机：`docker compose up -d --scale monitor=3`

完整说明（环境变量、多地域探针、端口、权限、升级、排错）见 [DOCKER.md](./DOCKER.md)。

## Master
- 提供Web管理界面
- 管理监测器
- 存储监测数据
- 分析监测数据，监测报警
- 网站信息采集 todo


## Monitor
- 接受通知执行监测任务
- 上报监测数据
- 接受通知执行工具任务 todo
- 具有伸缩性 todo
- 压力测试节点 todo
- 渗透测试节点 todo


## 场景
- Master 一对多 Monitor
- 分布式监测
- Monitor可部署在多个地域或多个运营商节点上实现对站点多地域监测
- Master可通知多个Monitor发起大量请求可对网站实现压力测试场景
- 自定义请求逻辑实现接口测试
- 其他工具，如DNS查询等等
- 渗透测试，如Sql注入排查，Xss注入排查
- Uri采集，外链采集等网站探索功能


## 监测
所有监测都是基于黑盒的


## 优势
- 网站监测报警
- 使用上手快
- 功能覆盖面广
- 工具实用性高
- 能实现性能测试，渗透测试


### 渗透
- CGI扫描
- 
