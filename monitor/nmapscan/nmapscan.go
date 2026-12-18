// Package nmapscan 封装 Nmap 深度扫描：服务版本识别（-sV）、操作系统指纹（-O）
// 与 NSE 脚本（白名单），master 本机与探针共用。
//
// 设计约束：
//   - 只通过 exec 调用本机 nmap 二进制，不内嵌 nmap 指纹库（避免 NPSL 合规问题）；
//   - 参数全部用参数数组传入，不做 shell 拼接；
//   - 默认 -sT（connect，免 root）；-sS/-O 需要 CAP_NET_RAW，失败时给出明确提示；
//   - NSE 默认关闭，且只允许脚本名白名单。
package nmapscan

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	nmap "github.com/Ullaakut/nmap/v4"
)

// 全局配置：启动时由 master / monitor 从 app.yaml 注入。
var (
	// Binary nmap 可执行文件路径。
	Binary = "nmap"
	// AllowScripts 是否允许 NSE 脚本；默认关闭。
	AllowScripts = false
	// MaxConcurrency 单进程并发 nmap 进程上限（多目标分片时生效）。
	MaxConcurrency = 2
	// AllowPrivateTargets 是否允许扫描内网/回环目标。
	// nmap 与端口扫描/ICMP 扫描同类，默认允许内网（自建资产、内网巡检是主要场景）；
	// 可用 app.yaml 的 nmap.allowPrivateTargets: false 收紧。云元数据地址始终拒绝。
	AllowPrivateTargets = true
)

// ErrNotAvailable 节点没有安装 nmap（或路径不可执行）。
var ErrNotAvailable = errors.New("节点未安装 nmap 或路径不可用")

// ErrPrivilege 特权扫描（-sS / -O）缺少权限。
var ErrPrivilege = errors.New("当前节点缺少原始套接字权限（需要 root 或 CAP_NET_RAW）")

// Profile 扫描档位。
const (
	ProfileService = "service" // -sV
	ProfileOS      = "os"      // -O
	ProfileScript  = "script"  // NSE 脚本
	ProfileFull    = "full"    // -sV + -O + NSE
)

// Technique 扫描技术。
const (
	TechniqueConnect = "connect" // -sT，免 root
	TechniqueSYN     = "syn"     // -sS，需要 CAP_NET_RAW
)

// Config 一次深度扫描配置。
type Config struct {
	Targets        []string `json:"targets"`
	Ports          string   `json:"ports"`
	Profile        string   `json:"profile"`
	Technique      string   `json:"technique"`
	Scripts        []string `json:"scripts,omitempty"`
	TimeoutMs      int64    `json:"timeoutMs"`
	CapabilityOnly bool     `json:"capabilityOnly,omitempty"`
}

// ScriptItem 一条 NSE 脚本输出。
type ScriptItem struct {
	ID     string `json:"id"`
	Output string `json:"output"`
}

// PortItem 一个端口结果。
type PortItem struct {
	Port      int          `json:"port"`
	Proto     string       `json:"proto"`
	State     string       `json:"state"`
	Service   string       `json:"service,omitempty"`
	Product   string       `json:"product,omitempty"`
	Version   string       `json:"version,omitempty"`
	ExtraInfo string       `json:"extraInfo,omitempty"`
	CPEs      []string     `json:"cpes,omitempty"`
	Scripts   []ScriptItem `json:"scripts,omitempty"`
}

// HostItem 一台主机结果。
type HostItem struct {
	Address   string     `json:"address"`
	Hostnames []string   `json:"hostnames,omitempty"`
	OS        string     `json:"os,omitempty"`
	Accuracy  int        `json:"accuracy,omitempty"`
	Ports     []PortItem `json:"ports"`
	Node      string     `json:"node,omitempty"` // 多探针汇总时的来源节点
}

// Result 扫描结果（不暴露 nmap XML 结构）。
type Result struct {
	Targets    []string   `json:"targets"`
	Args       string     `json:"args,omitempty"`
	Hosts      []HostItem `json:"hosts"`
	Warnings   []string   `json:"warnings,omitempty"`
	Version    string     `json:"version,omitempty"`
	Binary     string     `json:"binary,omitempty"` // 实际使用的 nmap 路径
	Hints      []string   `json:"hints,omitempty"`  // 失败时的安装/修复提示
	StartedAt  int64      `json:"startedAt"`
	DurationMs int64      `json:"durationMs"`
	Error      string     `json:"error,omitempty"`
}

// Available 探测 nmap 是否可用，返回版本行。
// 会先在各平台常见安装路径里查找（Windows 安装包默认不在 PATH），
// 找到后把 Binary 固定为实际路径；找不到返回 ErrNotAvailable。
func Available(ctx context.Context) (string, error) {
	_, version, err := ProbeVersion(ctx)
	return version, err
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// Validate 校验配置；不依赖 nmap 是否安装，便于单测。
func Validate(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("扫描配置为空")
	}
	if cfg.CapabilityOnly {
		return nil
	}
	if len(cfg.Targets) == 0 {
		return fmt.Errorf("目标不能为空")
	}
	if len(cfg.Targets) > 64 {
		return fmt.Errorf("单次目标过多（最多 64 个）")
	}
	for _, t := range cfg.Targets {
		if err := validateTarget(t); err != nil {
			return err
		}
	}
	switch cfg.Profile {
	case ProfileService, ProfileOS, ProfileScript, ProfileFull:
	case "":
		return fmt.Errorf("扫描档位不能为空")
	default:
		return fmt.Errorf("未知扫描档位: %s", cfg.Profile)
	}
	switch cfg.Technique {
	case TechniqueConnect, TechniqueSYN:
	case "":
		return fmt.Errorf("扫描技术不能为空")
	default:
		return fmt.Errorf("未知扫描技术: %s", cfg.Technique)
	}
	if cfg.Ports != "" {
		if err := validatePorts(cfg.Ports); err != nil {
			return err
		}
	}
	profileHasScript := cfg.Profile == ProfileScript || cfg.Profile == ProfileFull
	if profileHasScript {
		if !AllowScripts {
			return fmt.Errorf("NSE 脚本默认关闭，请先在 app.yaml 开启 nmap.allowScripts 并确认已获授权")
		}
		for _, s := range cfg.Scripts {
			if !validScriptName(s) {
				return fmt.Errorf("非法脚本名: %s", s)
			}
		}
	}
	if cfg.TimeoutMs == 0 {
		cfg.TimeoutMs = DefaultTimeoutMs
	}
	if cfg.TimeoutMs < MinTimeoutMs || cfg.TimeoutMs > MaxTimeoutMs {
		return fmt.Errorf("超时需在 %d-%d ms 之间", MinTimeoutMs, MaxTimeoutMs)
	}
	return nil
}

// 超时范围。
const (
	DefaultTimeoutMs int64 = 5 * 60 * 1000
	MinTimeoutMs     int64 = 10 * 1000
	MaxTimeoutMs     int64 = 30 * 60 * 1000
)

func validateTarget(raw string) error {
	t := strings.TrimSpace(raw)
	if t == "" {
		return fmt.Errorf("目标不能为空")
	}
	if len(t) > 253 {
		return fmt.Errorf("目标过长: %s", t)
	}
	// 防止把 -oN / --script 这类参数当目标传入；允许 IP、CIDR、域名、区间与逗号列表。
	if strings.HasPrefix(t, "-") {
		return fmt.Errorf("非法目标: %s", t)
	}
	allowed := func(r rune) bool {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return true
		}
		switch r {
		case '.', '-', ':', '/', '[', ']', ',', '_':
			return true
		}
		return false
	}
	for _, r := range t {
		if !allowed(r) {
			return fmt.Errorf("目标包含非法字符: %s", t)
		}
	}
	return nil
}

func validatePorts(raw string) error {
	p := strings.TrimSpace(raw)
	if p == "" {
		return nil
	}
	if len(p) > 256 {
		return fmt.Errorf("端口表达式过长")
	}
	for _, r := range p {
		switch {
		case r >= '0' && r <= '9', r == ',', r == '-':
		case r == 'T', r == 'U', r == 'S', r == ':', r == ' ':
		// 允许 "T:80,443" 这类协议前缀
		default:
			return fmt.Errorf("端口表达式包含非法字符: %s", p)
		}
	}
	return nil
}

func validScriptName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.', r == '/', r == '*':
		default:
			return false
		}
	}
	if strings.HasPrefix(name, "-") {
		return false
	}
	return true
}

// Scan 执行一次扫描。
func Scan(ctx context.Context, cfg *Config) *Result {
	res := &Result{StartedAt: time.Now().Unix(), Hosts: []HostItem{}}
	if cfg != nil {
		res.Targets = append([]string(nil), cfg.Targets...)
	}
	if err := Validate(cfg); err != nil {
		res.Error = err.Error()
		return res
	}
	// 定位可用 nmap（PATH / 常见安装路径）；找不到直接给出安装提示，避免把 exec 错误
	// 原样抛给页面（Windows 上会是一句 "executable file not found"）。
	d := Discover()
	if !d.Found {
		res.Error = "节点未安装 nmap 或路径不可用（已尝试: " + strings.Join(d.Tried, ", ") + "）"
		res.Hints = []string{InstallHint()}
		res.DurationMs = durationMs(res.StartedAt)
		return res
	}
	if cfg.CapabilityOnly {
		res.Binary = d.Binary
		version, err := Available(ctx)
		if err != nil {
			res.Error = err.Error()
			res.Hints = []string{InstallHint()}
			res.DurationMs = durationMs(res.StartedAt)
			return res
		}
		res.Version = version
		res.DurationMs = durationMs(res.StartedAt)
		return res
	}
	res.Binary = d.Binary

	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond
	scanCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	options := buildOptions(cfg)
	scanner, err := nmap.NewScanner(options...)
	if err != nil {
		res.Error = classifyError(err, "").Error()
		res.DurationMs = durationMs(res.StartedAt)
		return res
	}

	run, runErr := scanner.Run(scanCtx)
	if runErr != nil {
		res.Error = classifyError(runErr, "").Error()
		// exec 层失败（找不到/无权限）时补上安装与权限提示，避免页面只有一行英文错误。
		if errors.Is(runErr, ErrNotAvailable) || errors.Is(runErr, ErrPrivilege) {
			res.Hints = append(res.Hints, InstallHint())
		}
		res.DurationMs = durationMs(res.StartedAt)
		return res
	}
	if run != nil {
		res.Args = strings.Join(scanner.Args(), " ")
		res.Warnings = append(res.Warnings, run.Warnings()...)
		convert(run, res)
	}
	res.DurationMs = durationMs(res.StartedAt)
	return res
}

func buildOptions(cfg *Config) []nmap.Option {
	// Discover 已把 Binary 固定成实际可执行路径；这里再兜底一次，便于单测直接调用 buildOptions。
	bin := strings.TrimSpace(Binary)
	if bin == "" {
		bin = "nmap"
	}
	options := []nmap.Option{
		nmap.WithBinaryPath(bin),
		nmap.WithTargets(cfg.Targets...),
		nmap.WithTimingTemplate(nmap.TimingAggressive),
	}
	if cfg.Ports != "" {
		for _, part := range strings.Split(cfg.Ports, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				options = append(options, nmap.WithPorts(part))
			}
		}
	}
	if cfg.Technique == TechniqueSYN {
		options = append(options, nmap.WithSYNScan())
	} else {
		options = append(options, nmap.WithConnectScan())
	}
	switch cfg.Profile {
	case ProfileService:
		options = append(options, nmap.WithServiceInfo())
	case ProfileOS:
		options = append(options, nmap.WithOSDetection())
	case ProfileScript:
		options = append(options, scriptOption(cfg))
	case ProfileFull:
		options = append(options,
			nmap.WithServiceInfo(),
			nmap.WithOSDetection(),
			scriptOption(cfg),
		)
	}
	return options
}

func scriptOption(cfg *Config) nmap.Option {
	if len(cfg.Scripts) > 0 {
		return nmap.WithScripts(cfg.Scripts...)
	}
	return nmap.WithDefaultScript()
}

// convert 把库结果转换成项目自有模型。
func convert(run *nmap.Run, res *Result) {
	for _, host := range run.Hosts {
		item := HostItem{Address: hostAddress(host), Ports: make([]PortItem, 0, len(host.Ports))}
		for _, hn := range host.Hostnames {
			if hn.Name != "" {
				item.Hostnames = append(item.Hostnames, hn.Name)
			}
		}
		if len(host.OS.Matches) > 0 {
			item.OS = host.OS.Matches[0].Name
			item.Accuracy = host.OS.Matches[0].Accuracy
		}
		for _, port := range host.Ports {
			pi := PortItem{
				Port:      int(port.ID),
				Proto:     port.Protocol,
				State:     port.State.State,
				Service:   port.Service.Name,
				Product:   port.Service.Product,
				Version:   port.Service.Version,
				ExtraInfo: port.Service.ExtraInfo,
			}
			if len(port.Service.CPEs) > 0 {
				pi.CPEs = make([]string, 0, len(port.Service.CPEs))
				for _, c := range port.Service.CPEs {
					pi.CPEs = append(pi.CPEs, string(c))
				}
			}
			for _, sc := range port.Scripts {
				pi.Scripts = append(pi.Scripts, ScriptItem{ID: sc.ID, Output: sc.Output})
			}
			item.Ports = append(item.Ports, pi)
		}
		res.Hosts = append(res.Hosts, item)
	}
}

func hostAddress(host nmap.Host) string {
	for _, a := range host.Addresses {
		if a.AddrType == "ipv4" || a.AddrType == "ipv6" {
			return a.Addr
		}
	}
	if len(host.Addresses) > 0 {
		return host.Addresses[0].Addr
	}
	if len(host.Hostnames) > 0 {
		return host.Hostnames[0].Name
	}
	return ""
}

func durationMs(startedAt int64) int64 {
	if startedAt <= 0 {
		return 0
	}
	return time.Since(time.Unix(startedAt, 0)).Milliseconds()
}

func classifyError(err error, stderr string) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error() + " " + stderr)
	switch {
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(msg, "deadline exceeded"):
		return fmt.Errorf("扫描超时，可缩小端口范围或提高超时")
	case strings.Contains(msg, "executable file not found"), strings.Contains(msg, "not found in $path"):
		return ErrNotAvailable
	case strings.Contains(msg, "operation not permitted"), strings.Contains(msg, "root privileges"):
		return ErrPrivilege
	case strings.Contains(msg, "invalid target"), strings.Contains(msg, "failed to resolve"):
		return fmt.Errorf("目标无效或无法解析: %s", firstLine(stderr))
	default:
		if stderr != "" {
			return fmt.Errorf("nmap 执行失败: %s", firstLine(stderr))
		}
		return fmt.Errorf("nmap 执行失败: %s", firstLine(err.Error()))
	}
}

// EstimateWorstMs 估算最坏耗时，用于任务 TTL。
func EstimateWorstMs(cfg *Config) int64 {
	base := int64(60 * 1000)
	n := int64(len(cfg.Targets))
	if n > 4 {
		n = 4
	}
	base += n * 30 * 1000
	switch cfg.Profile {
	case ProfileOS:
		base += 120 * 1000
	case ProfileService:
		base += 60 * 1000
	case ProfileScript, ProfileFull:
		base += 180 * 1000
	}
	if cfg.TimeoutMs > base {
		base = cfg.TimeoutMs
	}
	return base
}
