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
	"github.com/mangenotwork/common/utils"
	gt "github.com/mangenotwork/gathertool"
	udp "github.com/mangenotwork/udp_comm"
)

const (
	URIHealth        = "Health"
	URIRandom        = "Random"
	URIPoint         = "Point"
	URIProbe         = "Probe"
	LogTypeInfo      = "Info"
	LogTypeAlert     = "Alert"
	LogTypeError     = "Error"
	AlertTypeNone    = ""
	AlertTypeErr     = "err"
	AlertTypeCode    = "code"
	AlertTypeTimeout = "timeout"
	AlertTypeProbe   = "probe"
)

var GlobalName = "监视器"

// defaultClient 初始化后只读，供通知新增的站点复用，避免每轮写 item.Conn
var defaultClient *udp.Client

// MonitorEnabled 是否执行监测（全局开关）。
// 外部探针与内置探针默认都开启；内置探针的「按站点接管」由 MonitorEnabledFor 判断。
var MonitorEnabled = func() bool { return true }

// MonitorEnabledFor 按站点判断是否执行监测（用于探针分配与内置探针的按站点接管）。
var MonitorEnabledFor = func(item *WebsiteItem) bool { return true }

// DisableAssignmentFilter 内置探针需要加载全部站点，才能按站点判断是否作为兜底执行。
var DisableAssignmentFilter = false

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

func Initialize(client *udp.Client) {
	defaultClient = client

	// 监测器获取ip地址信息
	GetMyIP()

	// 拉取website列表和监测点数据；失败会后台自动重试，不阻塞探针上线
	StartWebsiteAllLoader("初始化")

	// 启动监测
	go func() {
		timer := time.NewTimer(time.Second * 1) //初始化定时器
		for {
			select {
			case <-timer.C:
				if !MonitorEnabled() {
					timer.Reset(time.Second * 1)
					continue
				}
				AllWebsiteData.Range(func(key, value any) bool {
					website := value.(*WebsiteItem)
					if !MonitorEnabledFor(website) {
						return true
					}
					go func(item *WebsiteItem) {
						select {
						case businessWorkers <- struct{}{}:
							defer func() { <-businessWorkers }()
							Business(item) // 单站点内部用 Busy 防重入
						default:
							// 并发已满，下一轮再试
						}
					}(website)
					return true
				})
				timer.Reset(time.Second * 1)
			}
		}
	}()

	// 启动定时器 15分钟一次，定时拉取监测网站url
	go func() {
		timer := time.NewTimer(time.Minute * 15) //初始化定时器
		for {
			select {
			case <-timer.C:
				log.Info("执行定期器，定时拉取监测网站url")
				AllWebsiteData.Range(func(key, value any) bool {
					website := value.(*WebsiteItem)
					SetWebsiteUrlData(website.HostID)
					return true
				})
				timer.Reset(time.Minute * 15)
			}
		}
	}()
}

/*
Business

	每一轮监测会先进行确认当前网络，再执行三次请求监测

	确认网络
	1. ping设置的ip,响应时间大于 1000ms 视为网络不好本轮不执行监测
	2. 请求对照组，响应时间大于设置的时间 视为网络不好本轮不执行监测

	三次请求监测
	1. 监测host确认网站是否存活
	2. 监测网站采集到的url随机选择一个进行监测，如果是新添加的网站采集url会延后; 如果存在强行休息1s再执行
	3. 监测设置的网站监测点依次进行监测; 如果存在强行休息1s再执行
*/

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

	if item.MonitorRate <= 0 {
		item.MonitorRate = 30
	}
	if item.WebsiteSlowResponseTime <= 0 {
		item.WebsiteSlowResponseTime = 3000
	}

	item.RateItem--
	if item.RateItem > 0 {
		return
	}

	// 计算频率复位
	item.RateItem = item.MonitorRate
	if item.RateItem <= 0 {
		item.RateItem = 30
	}
	log.Info("执行 " + item.Host)

	mLog := &MonitorLog{
		MonitorName: GlobalName,
		LogType:     "Info",
		Time:        utils.NowDate(),
		HostId:      item.HostID,
		Host:        item.Host,
		ContrastUri: item.ContrastUrl,
		Ping:        item.Ping,
		MonitorIP:   MyIP.IP,
		MonitorAddr: MyIP.Address,
	}

	// Ping / 对照组只作为网络环境诊断，失败不再阻断站点监测，
	// 否则探针网络异常会掩盖目标站点的真实可用性。
	if strings.TrimSpace(item.Ping) != "" {
		_, _ = item.PingActive(mLog)
	}
	if strings.TrimSpace(item.ContrastUrl) != "" && !sameTarget(item.ContrastUrl, item.Host) {
		item.ContrastActive(mLog)
	}

	// 监测生命URI
	item.MonitorHealthUri(mLog)

	// 随机URI监测
	item.MonitorRandomUri(mLog)

	// 判断是否执行监测点监测
	point, pointLen := GetWebSitePoint(item.HostID)
	log.Info("监测点个数 ==> ", pointLen)
	if pointLen > 0 {
		log.Info("执行监测点监测")
		if item.LoopPoint >= pointLen {
			item.LoopPoint = 0
		}

		pointUrl := point[item.LoopPoint]
		item.LoopPoint++
		log.Info("本次监测的监测点是 = ", pointUrl)
		item.MonitorPointUri(mLog, pointUrl)
	}
}

var (
	MasterHTTP          = ""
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

func GetWebsiteAll() error {
	websiteDataMu.Lock()
	defer websiteDataMu.Unlock()

	log.Info("启动获取 website ")
	ctx, err := gt.Get(MasterHTTP + GetAllWebsiteAPI)
	if err != nil {
		log.Error(err)
		return err
	}

	list := make([]*Website, 0)
	err = AnalysisData(ctx.Json, &list)
	if err != nil {
		log.Error(err)
		return err
	}

	// 清空 websiteItem
	EmptyAllWebsiteData()
	for _, v := range list {
		if !DisableAssignmentFilter && !v.Assigned(GlobalName) {
			continue
		}

		log.Info("v = ", v)
		item := &WebsiteItem{Website: v, RateItem: 0, Conn: nil, LoopPoint: 0}
		item.Add()

		// 获取监测点
		GetWebsitePoint(v.HostID)

		// 获取所有url
		SetWebsiteUrlData(v.HostID)

	}
	return nil
}

func GetWebsite(hostID string) {
	ctx, err := gt.Get(MasterHTTP + GetWebsiteAPI(hostID))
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

	if !DisableAssignmentFilter && !data.Assigned(GlobalName) {
		DelWebsite(hostID)
		return
	}

	log.Info(data)
	item := &WebsiteItem{Website: data, RateItem: 0, Conn: nil, LoopPoint: 0}
	item.Add()

	// 获取监测点
	GetWebsitePoint(data.HostID)
}

func DelWebsite(hostID string) {
	AllWebsiteData.Delete(hostID)
}

func GetWebsitePoint(hostID string) {
	ctx, err := gt.Get(MasterHTTP + GetWebsitePointAPI(hostID))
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

type IPInfo struct {
	IP      string
	Address string
}

const GetMyIPInfoUrl = "https://www.ip.cn/api/index?ip=&type=0"

var MyIP *IPInfo
var MyIPOnce sync.Once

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

func getIPAddr() *IPInfo {
	ctx, _ := gt.Get(GetMyIPInfoUrl)
	ip, _ := gt.JsonFind2Str(ctx.Json, "/ip")
	address, _ := gt.JsonFind2Str(ctx.Json, "/address")
	log.Info("获取到ip属地= ", address)

	return &IPInfo{
		IP:      ip,
		Address: address,
	}
}

func GetMasterHTTP() string {
	url, err := conf.YamlGetString("masterHTTP")
	if err != nil {
		log.Error(err)
	}
	return url
}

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
}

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
}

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
	var code int
	var ms int64
	var metrics *RequestMetrics
	var err error

	for attempt := 0; attempt < 2; attempt++ {
		code, ms, metrics, err = requestOnce(url)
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
func requestOnce(rawUrl string) (int, int64, *RequestMetrics, error) {
	var dnsStart, connectStart, tlsStart, firstByte time.Time
	var dnsMs, connectMs, tlsMs int64

	trace := &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { dnsStart = time.Now() },
		DNSDone: func(httptrace.DNSDoneInfo) {
			if !dnsStart.IsZero() {
				dnsMs += time.Since(dnsStart).Milliseconds()
			}
		},
		ConnectStart: func(_, _ string) { connectStart = time.Now() },
		ConnectDone: func(_, _ string, _ error) {
			if !connectStart.IsZero() {
				connectMs += time.Since(connectStart).Milliseconds()
			}
		},
		TLSHandshakeStart: func() { tlsStart = time.Now() },
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			if !tlsStart.IsZero() {
				tlsMs += time.Since(tlsStart).Milliseconds()
			}
		},
		GotFirstResponseByte: func() { firstByte = time.Now() },
	}

	ctx := httptrace.WithClientTrace(context.Background(), trace)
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
			DNSMs: dnsMs, ConnectMs: connectMs, TLSMs: tlsMs,
			TTFBMs: cost.Milliseconds(), TotalMs: cost.Milliseconds(),
			Redirects: redirects, ErrorKind: "other",
		}
		if isTimeoutError(err) {
			m.ErrorKind = "timeout"
		}
		return 0, 0, m, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	ttfb := cost.Milliseconds()
	if !firstByte.IsZero() {
		ttfb = firstByte.Sub(start).Milliseconds()
	}
	m := &RequestMetrics{
		DNSMs: dnsMs, ConnectMs: connectMs, TLSMs: tlsMs,
		TTFBMs: ttfb, Redirects: redirects,
		Proto: resp.Proto,
	}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		leaf := resp.TLS.PeerCertificates[0]
		m.CertDays = int(time.Until(leaf.NotAfter).Hours() / 24)
		m.TLSVersion = tlsVersionName(resp.TLS.Version)
	}

	written, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, monitorMaxBodyBytes))
	m.Size = written
	m.TotalMs = time.Since(start).Milliseconds()

	if readErr != nil {
		log.Error("读取响应体失败: ", readErr)
		return resp.StatusCode, ttfb, m, readErr
	}

	return resp.StatusCode, ttfb, m, nil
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
