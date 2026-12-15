package business

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"
	gt "github.com/mangenotwork/gathertool"
	udp "github.com/mangenotwork/udp_comm"
)

const (
	URIHealth    = "Health"
	URIRandom    = "Random"
	URIPoint     = "Point"
	URIProbe     = "Probe"
	LogTypeInfo  = "Info"
	LogTypeAlert = "Alert"
	LogTypeError = "Error"
	// LogTypeSystem 系统日志：不属于站点可用性问题的运行信息（对照组/Ping 基线异常等）。
	// 这类日志只落盘、由 master 展示，**不产生报警、不发通知**。
	LogTypeSystem    = "System"
	AlertTypeNone    = ""
	AlertTypeErr     = "err"
	AlertTypeCode    = "code"
	AlertTypeTimeout = "timeout"
	AlertTypeProbe   = "probe"
	AlertTypeKeyword = "keyword" // 正文命中敏感词
)

// ProbeVersion 探针版本号，随 master 的 v0.0.x 一起发布。
// 对账上报里带上版本，便于 master 区分「旧探针未上报」和「新探针配置不一致」。
const ProbeVersion = "v0.0.8"

var GlobalName = "监视器"

// defaultClient 初始化后只读，供通知新增的站点复用，避免每轮写 item.Conn
var defaultClient *udp.Client

// MonitorEnabled 是否执行监测（全局开关）。
// 外部探针与内置探针默认都开启；内置探针的「按站点接管」由 MonitorEnabledFor 判断。
var MonitorEnabled = func() bool { return true }

// MonitorEnabledFor 按站点判断是否执行监测（内置探针用它做「按站点兜底接管」）。
var MonitorEnabledFor = func(item *WebsiteItem) bool { return true }

// 限制同时进行的站点请求数，避免站点多时瞬间打满探针出口
var businessWorkers = make(chan struct{}, 64)

// 站点配置加载串行化 + 失败重试：
// 探针可能先于 master HTTP 就绪（同时启动、宿主机重启、master 重启中），
// 单次拉取失败就永久没有站点，会表现为「探针在线但从不发起监测请求」。
var (
	websiteLoaderMu      sync.Mutex
	websiteLoaderRunning bool
	websiteDataMu        sync.Mutex
)

// Initialize 拉取站点配置并启动每秒调度循环。
func Initialize(client *udp.Client) {
	defaultClient = client

	// 监测器获取 ip 地址信息
	GetMyIP()

	// 拉取 website 列表和监测点数据；失败会后台自动重试，不阻塞探针上线
	StartWebsiteAllLoader("初始化")

	go monitorLoop()
	go urlRefreshLoop()
	// 定时全量对账：即使 UDP 变更通知丢失，也能在 5 分钟内把本地配置纠回 master 状态
	go reconcileLoop()
}

// websiteReconcileInterval 探针定时全量对账周期。
// UDP 通知可能因队列满/网络抖动丢失；定时对账是最后一道一致性保障。
const websiteReconcileInterval = 5 * time.Minute

// reconcileLoop 定时触发全量配置对账。
func reconcileLoop() {
	timer := time.NewTimer(websiteReconcileInterval)
	defer timer.Stop()

	for range timer.C {
		timer.Reset(websiteReconcileInterval)
		log.Info("执行探针配置定时对账")
		StartWebsiteAllLoader("定时对账")
	}
}

// monitorLoop 每秒调度一轮监测：先看全局开关，再看站点级开关，
// 通过 businessWorkers 限制并发，避免站点多时瞬间打满探针出口。
func monitorLoop() {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()

	for range timer.C {
		timer.Reset(time.Second)

		if !MonitorEnabled() {
			continue
		}
		AllWebsiteData.Range(func(_, value any) bool {
			item, ok := value.(*WebsiteItem)
			if !ok || !MonitorEnabledFor(item) {
				return true
			}
			// 先抢并发槽位，再判断是否到期：
			// 槽位满时不消耗 RateItem，下一秒还能重试，不会丢一次监测。
			select {
			case businessWorkers <- struct{}{}:
				if !item.consumeDue() {
					<-businessWorkers
					return true
				}
				go func(it *WebsiteItem) {
					defer func() { <-businessWorkers }()
					Business(it)
				}(item)
			default:
				// 并发已满，本轮跳过
			}
			return true
		})
	}
}

// urlRefreshLoop 每 15 分钟刷新一次各站点的随机监测 URL 池。
func urlRefreshLoop() {
	timer := time.NewTimer(15 * time.Minute)
	defer timer.Stop()

	for range timer.C {
		timer.Reset(15 * time.Minute)
		log.Info("执行定期器，定时拉取监测网站url")

		AllWebsiteData.Range(func(_, value any) bool {
			if item, ok := value.(*WebsiteItem); ok {
				SetWebsiteUrlData(item.HostID)
			}
			return true
		})
	}
}

// Business 执行一轮站点监测。
// 用 Busy 做单站点互斥，RateItem 做频率计数；Ping/对照组只做诊断，
// 真正的可用性判定在 Health/Random/Point 三个阶段里完成。
func Business(item *WebsiteItem) {
	// 同一站点同一时间只允许一轮监测，避免并发重叠
	if !atomic.CompareAndSwapInt32(&item.Busy, 0, 1) {
		return
	}
	defer atomic.StoreInt32(&item.Busy, 0)
	defer func() {
		if r := recover(); r != nil {
			log.Error("监测异常: ", r)
		}
	}()

	item.applyDefaults()
	log.Info("执行 " + item.Host)

	mLog := newMonitorLog(item)
	item.runBaseline(mLog)
	item.runStages(mLog)
}

// applyDefaults 兜底监测频率与慢响应阈值，避免配置为 0 时行为异常。
func (item *WebsiteItem) applyDefaults() {
	if atomic.LoadInt64(&item.MonitorRate) <= 0 {
		atomic.StoreInt64(&item.MonitorRate, 30)
	}
	if item.WebsiteSlowResponseTime <= 0 {
		item.WebsiteSlowResponseTime = 3000
	}
}

// newMonitorLog 构造本轮共享的日志对象，各阶段只覆盖自己负责的字段。
func newMonitorLog(item *WebsiteItem) *MonitorLog {
	now := time.Now()
	offset := 0
	if _, sec := now.Zone(); sec != 0 {
		offset = sec / 60
	}
	return &MonitorLog{
		MonitorName: GlobalName,
		LogType:     LogTypeInfo,
		Time:        now.Format("2006-01-02 15:04:05"),
		TimeUnix:    now.Unix(),
		TZOffset:    offset,
		HostId:      item.HostID,
		Host:        item.Host,
		ContrastUri: item.ContrastUrl,
		Ping:        item.Ping,
		MonitorIP:   MyIP.IP,
		MonitorAddr: MyIP.Address,
	}
}

// runBaseline 执行 Ping 与对照组诊断。
//
// 基线异常（探针出口网络问题）不报警，只写一条「系统日志」：
//   - 连续异常时带上「连续第 N 次」，便于在系统日志里看出是否持续；
//   - 恢复正常时再写一条「已恢复（此前连续 N 次异常）」，让异常有始有终。
//
// 这样既不会用探针网络问题误报站点故障，也不会把信息丢掉。
func (item *WebsiteItem) runBaseline(mLog *MonitorLog) {
	item.baselineProblems = item.baselineProblems[:0]
	checked := false

	if strings.TrimSpace(item.Ping) != "" {
		checked = true
		_, _ = item.PingActive(mLog)
	}
	if strings.TrimSpace(item.ContrastUrl) != "" && !sameTarget(item.ContrastUrl, item.Host) {
		checked = true
		item.ContrastActive(mLog)
	}
	if !checked {
		return
	}

	prev := atomic.LoadInt32(&item.probeStreak)
	if len(item.baselineProblems) > 0 {
		next := atomic.AddInt32(&item.probeStreak, 1)
		mLog.LogType = LogTypeSystem
		mLog.UriType = URIProbe
		mLog.Uri = item.Host
		mLog.UriCode = 0
		mLog.UriMs = 0
		mLog.AlertType = AlertTypeNone
		mLog.Msg = fmt.Sprintf("网络基线异常（连续第 %d 次）：%s", next,
			strings.Join(item.baselineProblems, "；"))
		item.Put(item.mLogSerialize(mLog))
		return
	}

	// 本轮正常：若之前是连续异常，补一条恢复记录，避免系统日志只有"开始"没有"结束"
	if prev > 0 {
		atomic.StoreInt32(&item.probeStreak, 0)
		mLog.LogType = LogTypeSystem
		mLog.UriType = URIProbe
		mLog.Uri = item.Host
		mLog.UriCode = 0
		mLog.UriMs = 0
		mLog.AlertType = AlertTypeNone
		mLog.Msg = fmt.Sprintf("网络基线恢复正常（此前连续 %d 次异常）", prev)
		item.Put(item.mLogSerialize(mLog))
	}
}

// runStages 依次执行健康 URI、随机 URI 与监测点检查。
func (item *WebsiteItem) runStages(mLog *MonitorLog) {
	item.MonitorHealthUri(mLog)
	item.MonitorRandomUri(mLog)
	item.runPointStage(mLog)
}

// runPointStage 有监测点时按顺序轮转取一个执行，保证每个监测点都能被覆盖。
func (item *WebsiteItem) runPointStage(mLog *MonitorLog) {
	point, pointLen := GetWebSitePoint(item.HostID)
	log.Info("监测点个数 ==> ", pointLen)
	if pointLen == 0 {
		return
	}

	if item.LoopPoint >= pointLen {
		item.LoopPoint = 0
	}
	pointUrl := point[item.LoopPoint]
	item.LoopPoint++

	log.Info("本次监测的监测点是 = ", pointUrl)
	item.MonitorPointUri(mLog, pointUrl)
}

var (
	MasterHTTP = ""
	// DataToken 访问 master /data 接口的共享口令，通常与 connSecret 相同。
	DataToken           = ""
	GetAllWebsiteAPI    = "/data/all/website"
	GetWebsitePointAPI  = func(id string) string { return fmt.Sprintf("/data/website/point/%s", id) }
	GetWebsiteAPI       = func(id string) string { return fmt.Sprintf("/data/website/%s", id) }
	GetWebsiteAllUrlAPI = func(id string) string { return fmt.Sprintf("/data/allUrl/%s", id) }
)

// StartWebsiteAllLoader 后台加载站点配置，失败自动重试直到成功。
// 之所以不能只拉一次：探针和 master 同时启动时，master HTTP（Gin 模板加载较慢）
// 往往还没就绪，单次失败会让探针长时间在线却不监测任何站点。
func StartWebsiteAllLoader(reason string) {
	startWebsiteLoader(reason, GetWebsiteAll, time.Second, 30*time.Second)
}

func startWebsiteLoader(reason string, load func() error, firstDelay, maxDelay time.Duration) {
	websiteLoaderMu.Lock()
	if websiteLoaderRunning {
		websiteLoaderMu.Unlock()
		return
	}
	websiteLoaderRunning = true
	websiteLoaderMu.Unlock()

	go func() {
		defer func() {
			websiteLoaderMu.Lock()
			websiteLoaderRunning = false
			websiteLoaderMu.Unlock()
		}()

		delay := firstDelay
		for attempt := 1; ; attempt++ {
			err := load()
			if err == nil {
				log.Info("站点配置加载成功: ", reason, " 第", attempt, "次尝试")
				return
			}
			log.Error("站点配置加载失败，", delay, " 后重试: ", err)
			time.Sleep(delay)
			delay = nextLoadDelay(delay, maxDelay)
		}
	}()
}

func nextLoadDelay(delay, maxDelay time.Duration) time.Duration {
	delay *= 2
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

// masterGet 请求 master 的 /data 接口，自动带上探针共享口令。
// 口令缺失时也会请求，master 会返回 403 并在日志里提示配置问题。
func masterGet(url string) (*gt.Context, error) {
	var (
		ctx *gt.Context
		err error
	)
	if DataToken == "" {
		ctx, err = gt.Get(url)
	} else {
		ctx, err = gt.Get(url, gt.Header{"X-Monitor-Token": DataToken})
	}

	// 403 不是传输错误，但后续解析一定会失败；这里给出可定位的提示
	if err == nil && ctx != nil && ctx.StateCode == http.StatusForbidden {
		log.Error("master 拒绝 /data 请求(403)：请确认探针的 dataToken 或 connSecret 与 master 一致")
	}
	return ctx, err
}

// ReconcileStats 一次全量对账的增量统计。
type ReconcileStats struct {
	HostIDs    []string
	Versions   map[string]string
	Added      int
	Updated    int
	Removed    int
	Unchanged  int
	At         int64
	DurationMs int64
}

// GetWebsiteAll 从 master 拉取全部站点配置并做「增量对账」：
//   - 配置未变的站点保留原 WebsiteItem（不重置监测频率与基线连续计数）；
//   - 新增/配置变化的站点重建 item；
//   - master 已删除的站点从内存与 URL/监测点缓存中移除。
//
// 以前的实现是 EmptyAll + 全量重建：每次收到通知所有站点都立即到期，容易形成
// 监测请求突刺；通知丢失时也无从纠正。现在用配置版本做 diff，并把结果上报 master。
func GetWebsiteAll() error {
	stats, err := reconcileWebsiteAll()
	if err != nil {
		reportReconcile(stats, err)
		return err
	}
	reportReconcile(stats, nil)
	return nil
}

// reconcileWebsiteAll 拉取全量配置并与内存做 diff（调用方不需要持有 websiteDataMu）。
func reconcileWebsiteAll() (*ReconcileStats, error) {
	websiteDataMu.Lock()
	defer websiteDataMu.Unlock()

	start := time.Now()
	ctx, err := masterGet(MasterHTTP + GetAllWebsiteAPI)
	if err != nil {
		log.Error(err)
		return nil, err
	}

	list := make([]*Website, 0)
	if err = AnalysisData(ctx.Json, &list); err != nil {
		log.Error(err)
		return nil, err
	}

	cfgByHost := make(map[string]*Website, len(list))
	for _, v := range list {
		if v == nil || v.HostID == "" {
			continue
		}
		cfgByHost[v.HostID] = v
	}

	stats := &ReconcileStats{
		HostIDs:  make([]string, 0, len(cfgByHost)),
		Versions: make(map[string]string, len(cfgByHost)),
		At:       time.Now().Unix(),
	}

	for hostID, cfg := range cfgByHost {
		stats.HostIDs = append(stats.HostIDs, hostID)
		stats.Versions[hostID] = cfg.ConfigVersion

		oldAny, exists := AllWebsiteData.Load(hostID)
		if exists {
			old, _ := oldAny.(*WebsiteItem)
			if old != nil && sameWebsiteConfig(old.Website, cfg) {
				stats.Unchanged++
				// 配置未变也要把监测点刷新（点变更可能被通知丢失）
				storeProbePoint(hostID, cfg.Point)
				continue
			}
			stats.Updated++
		} else {
			stats.Added++
		}

		item := &WebsiteItem{Website: cfg, RateItem: 0, Conn: nil, LoopPoint: 0}
		item.Add()

		if cfg.Point != nil {
			storeProbePoint(hostID, cfg.Point)
		} else {
			// 兼容未下发 point 的旧 master
			GetWebsitePoint(hostID)
		}
		// 新站或配置变化时重新拉 URL 池；未变站点保留已有池，避免每次对账打 master
		SetWebsiteUrlData(hostID)
	}

	// 删除 master 已不存在的站点；顺带清理 URL/监测点缓存，避免旧站点残留占用
	AllWebsiteData.Range(func(key, _ any) bool {
		hostID, ok := key.(string)
		if !ok {
			return true
		}
		if _, exists := cfgByHost[hostID]; exists {
			return true
		}
		AllWebsiteData.Delete(hostID)
		WebsitePointDataMap.Delete(hostID)
		WebsiteUrlDataMap.Delete(hostID)
		stats.Removed++
		return true
	})

	stats.DurationMs = time.Since(start).Milliseconds()
	log.InfoF("配置对账完成: 新增 %d, 更新 %d, 删除 %d, 未变 %d, 耗时 %dms",
		stats.Added, stats.Updated, stats.Removed, stats.Unchanged, stats.DurationMs)
	return stats, nil
}

// sameWebsiteConfig 判断探针内存里的配置与 master 最新配置是否等价。
// 优先用 master 下发的 ConfigVersion；旧 master 没版本号时退回 JSON 指纹。
func sameWebsiteConfig(old, next *Website) bool {
	if old == nil || next == nil {
		return false
	}
	if old.ConfigVersion != "" && next.ConfigVersion != "" {
		return old.ConfigVersion == next.ConfigVersion
	}
	oldBody, oldErr := json.Marshal(old)
	nextBody, nextErr := json.Marshal(next)
	return oldErr == nil && nextErr == nil && string(oldBody) == string(nextBody)
}

// storeProbePoint 把下发配置里的监测点写入内存表。
func storeProbePoint(hostID string, points []string) {
	if points == nil {
		return
	}
	cp := append([]string(nil), points...)
	WebsitePointDataMap.Store(hostID, &WebSitePoint{HostID: hostID, URL: cp})
}

// ReconcileReport 探针上报给 master 的对账结果（HTTP /data/reconcile）。
type ReconcileReport struct {
	Probe       string            `json:"probe"`
	Version     string            `json:"version"`
	HostIDs     []string          `json:"hostIDs"`
	Versions    map[string]string `json:"versions"`
	Count       int               `json:"count"`
	At          int64             `json:"at"`
	IntervalSec int64             `json:"intervalSec"`
	Added       int               `json:"added"`
	Updated     int               `json:"updated"`
	Removed     int               `json:"removed"`
	Unchanged   int               `json:"unchanged"`
	DurationMs  int64             `json:"durationMs"`
	Error       string            `json:"error,omitempty"`
}

// reportReconcile 把对账结果（或拉取失败原因）上报 master；失败只记日志，不影响监测。
// 失败上报做 30s 节流：探针拉取 master 失败时会快速重试，避免把 master 日志刷爆。
func reportReconcile(stats *ReconcileStats, loadErr error) {
	now := time.Now().Unix()
	if loadErr != nil && !allowReconcileErrorReport(now) {
		return
	}

	payload := &ReconcileReport{
		Probe:       probeClientName(),
		Version:     ProbeVersion,
		IntervalSec: int64(websiteReconcileInterval / time.Second),
		At:          now,
	}

	if stats != nil {
		payload.HostIDs = stats.HostIDs
		payload.Versions = stats.Versions
		payload.Count = len(stats.HostIDs)
		payload.At = stats.At
		payload.Added, payload.Updated, payload.Removed, payload.Unchanged =
			stats.Added, stats.Updated, stats.Removed, stats.Unchanged
		payload.DurationMs = stats.DurationMs
	} else {
		// 拉取失败时把当前内存里的站点一起报上去，master 能看到「最后成功加载的状态」
		ids, versions := snapshotLoadedConfig()
		payload.HostIDs = ids
		payload.Versions = versions
		payload.Count = len(ids)
	}

	if loadErr != nil {
		payload.Error = loadErr.Error()
	}

	if err := masterPostJSON("/data/reconcile", payload); err != nil {
		log.Warn("上报配置对账失败: ", err)
	}
}

var lastReconcileErrorReport int64

// allowReconcileErrorReport 限制对账失败上报频率。
func allowReconcileErrorReport(now int64) bool {
	prev := atomic.LoadInt64(&lastReconcileErrorReport)
	if prev > 0 && now-prev < 30 {
		return false
	}
	atomic.StoreInt64(&lastReconcileErrorReport, now)
	return true
}

// snapshotLoadedConfig 读取当前内存站点与配置版本（用于失败上报/排障）。
func snapshotLoadedConfig() ([]string, map[string]string) {
	ids := make([]string, 0)
	versions := make(map[string]string)
	AllWebsiteData.Range(func(_, value any) bool {
		item, ok := value.(*WebsiteItem)
		if !ok || item == nil || item.Website == nil {
			return true
		}
		ids = append(ids, item.HostID)
		versions[item.HostID] = item.ConfigVersion
		return true
	})
	return ids, versions
}

// probeClientName 对账上报使用的探针名称：必须与 master 在线表里的 clientName 一致。
func probeClientName() string {
	if defaultClient != nil {
		if name := strings.TrimSpace(defaultClient.GetName()); name != "" {
			return name
		}
	}
	return strings.TrimSpace(GlobalName)
}

// masterPostJSON 向 master 的 /data 接口 POST JSON（带探针共享口令）。
func masterPostJSON(path string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, MasterHTTP+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if DataToken != "" {
		req.Header.Set("X-Monitor-Token", DataToken)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		// 最多读少量响应体用于排障
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("master 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

// GetWebsite 拉取单个站点配置并更新内存。
func GetWebsite(hostID string) {
	websiteDataMu.Lock()
	defer websiteDataMu.Unlock()

	ctx, err := masterGet(MasterHTTP + GetWebsiteAPI(hostID))
	if err != nil {
		log.Error(err)
		return
	}

	data := &Website{}
	log.Info(ctx.Json)

	err = AnalysisData(ctx.Json, &data)
	if err != nil {
		log.Error(err)
		return
	}

	log.Info(data)
	item := &WebsiteItem{Website: data, RateItem: 0, Conn: nil, LoopPoint: 0}
	item.Add()

	if data.Point != nil {
		storeProbePoint(data.HostID, data.Point)
	} else {
		// 兼容旧 master：单独拉监测点
		GetWebsitePoint(data.HostID)
	}
	// 单站配置变化后重新拉 URL 池，保证随机监测覆盖最新页面
	SetWebsiteUrlData(data.HostID)
}

// DelWebsite 从内存移除站点。
func DelWebsite(hostID string) {
	websiteDataMu.Lock()
	defer websiteDataMu.Unlock()

	AllWebsiteData.Delete(hostID)
	WebsitePointDataMap.Delete(hostID)
	WebsiteUrlDataMap.Delete(hostID)
}

// GetWebsitePoint 拉取单个站点的监测点。
func GetWebsitePoint(hostID string) {
	ctx, err := masterGet(MasterHTTP + GetWebsitePointAPI(hostID))
	if err != nil {
		log.Error(err)
		return
	}

	data := &WebSitePoint{}
	err = AnalysisData(ctx.Json, &data)
	if err != nil {
		log.Error(err)
		return
	}

	log.Info(data)
	WebsitePointDataMap.Store(hostID, data)
}

// IPInfo 探针自身 IP 与属地。
type IPInfo struct {
	IP      string
	Address string
}

var MyIP *IPInfo
var MyIPOnce sync.Once

// GetMyIPInfoUrls 探针发现自身公网 IP 的候选接口。
// 只取 IP，地址由 master 统一解析（master 有内置离线库/可配置接口）。
var GetMyIPInfoUrls = []struct {
	URL  string
	Path string
}{
	{URL: "https://ipinfo.io/json", Path: "/ip"},
	{URL: "http://ip-api.com/json/?fields=status,query", Path: "/query"},
	{URL: "https://www.ip.cn/api/index?ip=&type=0", Path: "/ip"},
	{URL: "https://api.ipify.org?format=json", Path: "/ip"},
}

// GetMyIP 返回探针 IP 信息（只查询或初始化一次）。
func GetMyIP() *IPInfo {
	// master 内置监测器会预置本机地址，避免启动时请求外部 IP 接口
	if MyIP != nil {
		return MyIP
	}
	MyIPOnce.Do(func() {
		MyIP = getIPAddr()
	})
	return MyIP
}

// getIPAddr 依次尝试多个公网 IP 接口；属地留空由 master 解析。
func getIPAddr() *IPInfo {
	for _, ep := range GetMyIPInfoUrls {
		ctx, err := gt.Get(ep.URL)
		if err != nil || ctx == nil {
			continue
		}
		ip, err := gt.JsonFind2Str(ctx.Json, ep.Path)
		if err != nil || strings.TrimSpace(ip) == "" {
			continue
		}
		log.Info("获取到公网IP= ", ip)
		return &IPInfo{IP: strings.TrimSpace(ip)}
	}
	log.Warn("未能获取探针公网 IP，可检查出网/代理设置")
	return &IPInfo{}
}

// GetMasterHTTP 返回 master 的 HTTP 地址。
func GetMasterHTTP() string {
	url, err := conf.YamlGetString("masterHTTP")
	if err != nil {
		log.Error(err)
	}
	return url
}

// AnalysisBody 校验 master 响应并取出 data 字段。
func AnalysisBody(jsonStr string) (any, error) {
	body := &ginHelper.ResponseJson{}
	err := json.Unmarshal([]byte(jsonStr), &body)
	if err != nil {
		return nil, err
	}

	// master 业务接口失败时也会返回 200 + code!=0，不能当成空数据成功处理，
	// 否则 GetWebsiteAll 会把本地站点列表清空。
	if body.Code != 0 {
		return nil, fmt.Errorf("master 接口返回错误: code=%d msg=%s", body.Code, body.Msg)
	}
	if body.Date == nil {
		return nil, fmt.Errorf("master 接口未返回 data")
	}

	return body.Date, nil
}

// AnalysisData 解析 master 响应到目标结构，code!=0 或 data 为空时报错。
func AnalysisData(jsonStr string, data any) error {
	body, err := AnalysisBody(jsonStr)
	if err != nil {
		return err
	}

	bodyStr, err := json.Marshal(body)
	if err != nil {
		log.Error(err)
		return err
	}

	err = json.Unmarshal(bodyStr, &data)
	if err != nil {
		log.Error(err)
		return err
	}

	return nil
}

// MonitorLog 监测日志
type RequestMetrics struct {
	DNSMs      int64  `json:"dnsMs"`
	ConnectMs  int64  `json:"connectMs"`
	TLSMs      int64  `json:"tlsMs"`
	TTFBMs     int64  `json:"ttfbMs"`
	TotalMs    int64  `json:"totalMs"`
	Size       int64  `json:"size"`
	Redirects  int    `json:"redirects"`
	CertDays   int    `json:"certDays"`
	TLSVersion string `json:"tlsVersion"`
	Proto      string `json:"proto"`
	ErrorKind  string `json:"errorKind,omitempty"`

	// 跨时区时间语义：TimeUnix 是本次采样的 UTC Unix 秒，TZOffset 是探针本地时区相对 UTC 的分钟数。
	// master 入库时优先按 TimeUnix 归一化，老探针没有这两个字段时回退到原 Time 字符串。
	TimeUnix int64 `json:"ts,omitempty"`
	TZOffset int   `json:"tzOffset,omitempty"`

	// 正文关键词：命中信息随 metrics 一起上报，避免改动日志行的字段个数。
	Keyword *KeywordHit `json:"keyword,omitempty"`

	// ContentType 响应内容类型，用于判断正文能否做关键词匹配。
	ContentType string `json:"contentType,omitempty"`

	// BodySample 是响应体前 keywordSampleBytes 的原始内容，只在内存里用于匹配，
	// 序列化时不导出。
	BodySample    string `json:"-"`
	BodyTruncated bool   `json:"-"`
}

// MonitorLog 一条待上报的监测日志。
type MonitorLog struct {
	LogType         string // Info  Alert Error
	Time            string
	HostId          string
	Host            string
	UriType         string // 监测的URI类型 Health:根URI,健康URI  Random:随机URI  Point:监测点URI
	Uri             string // URI
	UriCode         int    // URI响应码
	UriMs           int64  // URI响应时间
	ContrastUri     string // 对照组URI
	ContrastUriCode int    // 对照组URI响应码
	ContrastUriMs   int64  // 对照组URI响应时间
	Ping            string
	PingMs          int64
	Msg             string
	AlertType       string // code  timeout
	MonitorName     string // 监测器名称
	MonitorIP       string // 监测器 ip地域信息
	MonitorAddr     string
	Metrics         *RequestMetrics

	// TimeUnix/TZOffset 是跨时区时间语义的规范化字段，序列化时写入 metrics JSON。
	TimeUnix int64
	TZOffset int
}

// Struct2Buf 把结构体按小端二进制序列化。
func Struct2Buf(any2 any) []byte {
	buf := new(bytes.Buffer)
	err := binary.Write(buf, binary.LittleEndian, any2)
	if err != nil {
		log.Error(err)
	}

	return buf.Bytes()
}

const (
	monitorRequestTimeout = 10 * time.Second
	monitorMaxBodyBytes   = 8 << 20 // 最多读 8MB 响应体，避免大文件拖慢探针
	monitorUserAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	monitorRetryDelay     = 300 * time.Millisecond
)

var monitorHTTPClient = &http.Client{
	Timeout: monitorRequestTimeout,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		// 监控需要每次重新经历 DNS/TCP/TLS，不能复用连接，否则耗时分解全是 0
		DisableKeepAlives: true,
		ForceAttemptHTTP2: true,
	},
}

// request 对超时/连接错误/5xx 做一次短退避重试，4xx 不重试。
func request(url string) (int, int64, *RequestMetrics, error) {
	return requestWithCapture(url, false)
}

// requestWithCapture 同 request，但 captureBody=true 时额外保留响应体前
// keywordSampleBytes 字节，供正文关键词匹配使用（关闭关键词时不采样，零额外开销）。
func requestWithCapture(url string, captureBody bool) (int, int64, *RequestMetrics, error) {
	var code int
	var ms int64
	var metrics *RequestMetrics
	var err error

	for attempt := 0; attempt < 2; attempt++ {
		code, ms, metrics, err = requestOnceCapture(url, captureBody)
		if err == nil && code > 0 && code < 500 {
			return code, ms, metrics, nil
		}
		if code >= 400 && code < 500 {
			return code, ms, metrics, err // 4xx 是明确结果，不重试
		}
		if attempt == 0 {
			time.Sleep(monitorRetryDelay)
		}
	}
	return code, ms, metrics, err
}

// requestOnce 执行一次站点请求，并通过 httptrace 拆分各阶段耗时。
// 不用 gathertool：它在读 Body 时会忽略 io.ErrUnexpectedEOF，
// 服务端 Content-Length 未写满就断开时会被误判为正常（老 bug）。
// traceTimings 收集一次请求各阶段的时间点与耗时。
// 放在结构体里是为了把 httptrace 的回调从 requestOnce 中抽离，便于阅读与复用。
type traceTimings struct {
	dnsStart, connectStart, tlsStart, firstByte time.Time
	dnsMs, connectMs, tlsMs                     int64
}

// trace 返回绑定到 t 的 httptrace 回调。
func (t *traceTimings) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { t.dnsStart = time.Now() },
		DNSDone: func(httptrace.DNSDoneInfo) {
			if !t.dnsStart.IsZero() {
				t.dnsMs += time.Since(t.dnsStart).Milliseconds()
			}
		},
		ConnectStart: func(_, _ string) { t.connectStart = time.Now() },
		ConnectDone: func(_, _ string, _ error) {
			if !t.connectStart.IsZero() {
				t.connectMs += time.Since(t.connectStart).Milliseconds()
			}
		},
		TLSHandshakeStart: func() { t.tlsStart = time.Now() },
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			if !t.tlsStart.IsZero() {
				t.tlsMs += time.Since(t.tlsStart).Milliseconds()
			}
		},
		GotFirstResponseByte: func() { t.firstByte = time.Now() },
	}
}

// ttfb 返回首字节耗时；没拿到首字节时退回总耗时。
func (t *traceTimings) ttfb(start time.Time, cost time.Duration) int64 {
	if t.firstByte.IsZero() {
		return cost.Milliseconds()
	}
	return t.firstByte.Sub(start).Milliseconds()
}

// fill 把各阶段耗时写入指标。
func (t *traceTimings) fill(m *RequestMetrics) {
	m.DNSMs, m.ConnectMs, m.TLSMs = t.dnsMs, t.connectMs, t.tlsMs
}

// fillTLSCert 记录证书剩余天数与 TLS 版本，HTTP 站点自动跳过。
func fillTLSCert(m *RequestMetrics, resp *http.Response) {
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return
	}
	leaf := resp.TLS.PeerCertificates[0]
	m.CertDays = int(time.Until(leaf.NotAfter).Hours() / 24)
	m.TLSVersion = tlsVersionName(resp.TLS.Version)
}

// requestOnce 执行一次站点请求，并通过 httptrace 拆分各阶段耗时。
// 不用 gathertool：它在读 Body 时会忽略 io.ErrUnexpectedEOF，
// 服务端 Content-Length 未写满就断开时会被误判为正常（老 bug）。
func requestOnce(rawUrl string) (int, int64, *RequestMetrics, error) {
	return requestOnceCapture(rawUrl, false)
}

// requestOnceCapture 是 requestOnce 的实现；captureBody 时保留响应体前 N 字节。
func requestOnceCapture(rawUrl string, captureBody bool) (int, int64, *RequestMetrics, error) {
	timing := &traceTimings{}
	ctx := httptrace.WithClientTrace(context.Background(), timing.trace())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawUrl, nil)
	if err != nil {
		return 0, 0, &RequestMetrics{ErrorKind: "request"}, err
	}
	req.Header.Set("User-Agent", monitorUserAgent)
	req.Header.Set("Referer", rawUrl)

	redirects := 0
	client := *monitorHTTPClient
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		redirects = len(via)
		if len(via) >= 10 {
			return http.ErrUseLastResponse
		}
		return nil
	}

	start := time.Now()
	resp, err := client.Do(req)
	cost := time.Since(start)
	if err != nil {
		m := &RequestMetrics{
			TTFBMs:    cost.Milliseconds(),
			TotalMs:   cost.Milliseconds(),
			Redirects: redirects,
			ErrorKind: "other",
		}
		timing.fill(m)
		if isTimeoutError(err) {
			m.ErrorKind = "timeout"
		}
		return 0, 0, m, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	ttfb := timing.ttfb(start, cost)
	m := &RequestMetrics{
		TTFBMs:      ttfb,
		Redirects:   redirects,
		Proto:       resp.Proto,
		ContentType: resp.Header.Get("Content-Type"),
	}
	timing.fill(m)
	fillTLSCert(m, resp)

	written, readErr := copyResponseBody(resp.Body, m, captureBody)
	m.Size = written
	m.TotalMs = time.Since(start).Milliseconds()

	if readErr != nil {
		log.Error("读取响应体失败: ", readErr)
		return resp.StatusCode, ttfb, m, readErr
	}

	return resp.StatusCode, ttfb, m, nil
}

// copyResponseBody 读完响应体并统计长度。
// captureBody=true 时把前 keywordSampleBytes 字节留在 metrics 里，供关键词匹配；
// 无论是否采样都要读完（不读完会妨碍连接复用与错误判定）。
func copyResponseBody(body io.Reader, m *RequestMetrics, captureBody bool) (int64, error) {
	if !captureBody {
		return io.Copy(io.Discard, io.LimitReader(body, monitorMaxBodyBytes))
	}

	buf := bytes.NewBuffer(make([]byte, 0, keywordSampleBytes))
	written, err := io.Copy(io.MultiWriter(io.Discard, &limitedWriter{buf: buf, max: keywordSampleBytes}),
		io.LimitReader(body, monitorMaxBodyBytes))
	if buf.Len() > 0 {
		m.BodySample = buf.String()
		m.BodyTruncated = written > int64(buf.Len())
	}
	return written, err
}

// limitedWriter 最多写入 max 字节，超出部分静默丢弃（不返回错误，避免中断 Copy）。
type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if remain := w.max - w.buf.Len(); remain > 0 {
		if len(p) > remain {
			_, _ = w.buf.Write(p[:remain])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	return len(p), nil
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS1.3"
	case tls.VersionTLS12:
		return "TLS1.2"
	case tls.VersionTLS11:
		return "TLS1.1"
	case tls.VersionTLS10:
		return "TLS1.0"
	}
	return fmt.Sprintf("0x%x", v)
}

// isTimeoutError 统一判断超时，兼容 context deadline、net.Error 和 Client.Timeout
func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
