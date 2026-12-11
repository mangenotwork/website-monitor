// Package stressguard 记录本进程正在运行的压力测试，让监测上报判断
// “这段时间的慢/超时是否由我们自己发起压测造成”，从而避免压测误报成站点故障。
//
// 影响范围刻意收窄：
//   - 压测目标站点（host 相同）：任何探针上报的报警都会静默，因为目标是故意被打压的；
//   - master 内置探针：与压测共享本机 CPU/带宽，超时/连接类报警静默，
//     但状态码类报警（站点明确返回 4xx/5xx）保留，避免掩盖真实故障；
//   - 其他站点 + 外部探针：完全不受影响，监测照常报警。
package stressguard

import (
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

// grace 压测结束后继续静默的时间。
// 压测结束时可能还有监测请求在途，结果晚几秒才上报；如果没有这段缓冲，
// 这些“压测尾样本”仍会触发误报。
var grace = 15 * time.Second

type run struct {
	host    string
	started time.Time
	endedAt time.Time
	endOnce sync.Once
}

var (
	mu   sync.Mutex
	runs = make(map[string]*run)
)

// Begin 登记一个正在运行的压测任务（id 需唯一），targetURL 用于识别受影响站点。
// 返回结束函数，可重复调用；结束后记录会保留 grace 窗口再清理。
func Begin(id, targetURL string) func() {
	if id == "" {
		return func() {}
	}

	r := &run{host: NormalizeHost(targetURL), started: time.Now()}
	mu.Lock()
	runs[id] = r
	mu.Unlock()

	return func() {
		r.endOnce.Do(func() {
			mu.Lock()
			r.endedAt = time.Now()
			mu.Unlock()
		})
	}
}

// Impact 描述压测对一次监测上报的影响。
type Impact struct {
	Reason string // 展示用原因；为空表示不受影响
	All    bool   // true 表示该站点的所有报警都应静默（压测目标站点）
}

// Analyze 判断压测是否影响本次上报；不受影响时返回零值。
func Analyze(probeName, probeIP, siteHost string) Impact {
	active, hosts := snapshot()
	if !active {
		return Impact{}
	}

	host := NormalizeHost(siteHost)
	for _, h := range hosts {
		if h != "" && host != "" && strings.EqualFold(h, host) {
			return Impact{Reason: "压测目标站点", All: true}
		}
	}

	if IsBuiltinProbe(probeName, probeIP) {
		return Impact{Reason: "压测占用 master 资源"}
	}
	return Impact{}
}

// IsBuiltinProbe 判断上报者是否为 master 内置探针。
// 内置探针日志里的 MonitorName 是「内置探针」，UDP 客户端名是 builtin。
func IsBuiltinProbe(name, ip string) bool {
	switch strings.TrimSpace(name) {
	case "内置探针", "builtin":
		return true
	}
	return strings.TrimSpace(name) == "" && strings.TrimSpace(ip) == "127.0.0.1"
}

// Active 返回当前是否有压测处于影响窗口内（含结束后的 grace）。
func Active() bool {
	active, _ := snapshot()
	return active
}

// snapshot 清理过期记录并返回影响窗口内的目标 host 列表。
func snapshot() (bool, []string) {
	now := time.Now()
	mu.Lock()
	defer mu.Unlock()

	active := false
	hosts := make([]string, 0, len(runs))
	for id, r := range runs {
		if !r.endedAt.IsZero() && now.Sub(r.endedAt) > grace {
			delete(runs, id)
			continue
		}
		active = true
		if r.host != "" {
			hosts = append(hosts, r.host)
		}
	}
	return active, hosts
}

// NormalizeHost 提取 URL 的 host（小写，省略 http/https 默认端口，非默认端口保留），
// 用于比较压测目标与站点是否同一地址。支持完整 URL、带路径的地址，以及 "a.com" 这类不带协议的写法。
func NormalizeHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return normalizeURLHost(u)
	}
	if u, err := url.Parse("http://" + raw); err == nil && u.Host != "" {
		return normalizeURLHost(u)
	}
	return strings.ToLower(raw)
}

// normalizeURLHost 统一 host 形态：IPv6 去方括号、默认端口省略、非默认端口保留。
// 这样 https://a.com:443 与 https://a.com 会被视为同一目标，
// 而 https://a.com:8443 仍与 https://a.com 区分开。
func normalizeURLHost(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		return host
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		return host
	}
	return net.JoinHostPort(host, port)
}
