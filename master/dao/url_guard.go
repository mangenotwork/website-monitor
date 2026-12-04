package dao

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// ErrUnsafeURL 目标地址不允许访问（内网/回环/元数据地址等）。
var ErrUnsafeURL = errors.New("目标地址不允许访问")

// allowPrivateTargets 为 true 时允许访问内网地址（自建内网监测场景）。
// 默认关闭，避免 SSRF 探测内网与云元数据。
var allowPrivateTargets int32

// SetAllowPrivateTargets 设置是否允许访问内网目标，仅供启动时调用。
func SetAllowPrivateTargets(allow bool) {
	if allow {
		atomic.StoreInt32(&allowPrivateTargets, 1)
		return
	}
	atomic.StoreInt32(&allowPrivateTargets, 0)
}

// AllowPrivateTargets 返回当前是否允许内网目标。
func AllowPrivateTargets() bool {
	return atomic.LoadInt32(&allowPrivateTargets) == 1
}

// CheckURLAllowed 校验用户可控的 URL 是否可以由 master 主动请求。
// 规则：只允许 http/https；禁止回环、内网、链路本地（含 169.254.169.254）、组播、未指定地址。
// 域名会先解析再逐个 IP 校验，避免用域名绕过。
func CheckURLAllowed(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%w: 地址为空", ErrUnsafeURL)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: 地址格式错误", ErrUnsafeURL)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: 仅支持 http/https", ErrUnsafeURL)
	}

	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: 缺少主机名", ErrUnsafeURL)
	}

	if ip := net.ParseIP(host); ip != nil {
		return checkIPAllowed(ip)
	}

	// 解析域名，任一结果落在受限网段就拒绝（部分抵御 DNS rebinding）
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("%w: 域名解析失败", ErrUnsafeURL)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("%w: 域名无解析结果", ErrUnsafeURL)
	}
	for _, addr := range addrs {
		if err := checkIPAllowed(addr.IP); err != nil {
			return err
		}
	}
	return nil
}

func checkIPAllowed(ip net.IP) error {
	if ip == nil {
		return fmt.Errorf("%w: 无法识别的主机", ErrUnsafeURL)
	}
	// 云元数据地址无论配置如何都禁止
	if ip.Equal(net.ParseIP("169.254.169.254")) {
		return fmt.Errorf("%w: 云元数据地址", ErrUnsafeURL)
	}
	if AllowPrivateTargets() {
		return nil
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return fmt.Errorf("%w: 内网或保留地址 %s", ErrUnsafeURL, ip.String())
	}
	return nil
}
