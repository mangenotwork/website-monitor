//go:build !linux

package portscan

import (
	"runtime"
	"strings"
	"time"
)

// scanSYN 在非 Linux 平台上明确返回不支持：发送原始 TCP SYN 需要 Linux 原始套接字
// 与 root/CAP_NET_RAW，Windows/macOS 的用户态实现不可靠，交给 Linux 探针执行更合适。
func scanSYN(cfg *Config) *Result {
	res := &Result{StartedAt: time.Now().UnixMilli(), Ports: make([]*PortResult, 0), Protocol: ProtocolSYN}
	if cfg != nil {
		res.Host = strings.TrimSpace(cfg.Host)
	}
	res.Error = "当前平台（" + runtime.GOOS + "）不支持 TCP SYN 半开扫描：需要 Linux 执行节点并具备 root/CAP_NET_RAW；" +
		"可改用 TCP 端口扫描，或把执行节点指定为 Linux 探针"
	res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
	return res
}
