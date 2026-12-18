package nmapscan

import (
	"context"
	"runtime"
	"strings"
	"testing"
)

// Discover 未配置具体路径时应给出尝试过的路径（PATH/常见安装目录），供页面提示。
func TestDiscoverReportsTriedPaths(t *testing.T) {
	old := Binary
	t.Cleanup(func() {
		Binary = old
		ResetDiscovery()
	})

	ResetDiscovery()
	Binary = "definitely-not-nmap-binary-xyz"
	d := Discover()
	if d.Found {
		t.Fatalf("不存在的命令不应被找到: %+v", d)
	}
	if d.Configured != "definitely-not-nmap-binary-xyz" {
		t.Fatalf("configured=%q", d.Configured)
	}
	if len(d.Tried) == 0 {
		t.Fatal("应记录尝试过的路径")
	}
	hasConfigured := false
	for _, p := range d.Tried {
		if strings.Contains(p, "definitely-not-nmap-binary-xyz") {
			hasConfigured = true
		}
	}
	if !hasConfigured {
		t.Fatalf("尝试列表应包含配置值: %+v", d.Tried)
	}
}

// 配置为存在的可执行文件时应直接使用该路径。
func TestDiscoverUsesConfiguredPath(t *testing.T) {
	old := Binary
	t.Cleanup(func() {
		Binary = old
		ResetDiscovery()
	})

	ResetDiscovery()
	Binary = "/bin/sh"
	if runtime.GOOS == "windows" {
		Binary = "C:/Windows/System32/cmd.exe"
	}
	d := Discover()
	if !d.Found || d.Binary == "" {
		t.Fatalf("存在的可执行文件应被采用: %+v", d)
	}
	if d.Binary != Binary {
		t.Fatalf("binary=%q want %q", d.Binary, Binary)
	}
}

// 找不到 nmap 时 Scan 必须给出安装提示，而不是裸的 exec 错误。
func TestScanMissingBinaryHints(t *testing.T) {
	old := Binary
	t.Cleanup(func() {
		Binary = old
		ResetDiscovery()
	})

	ResetDiscovery()
	Binary = "definitely-not-nmap-binary-xyz"
	cfg := &Config{Targets: []string{"127.0.0.1"}, Profile: ProfileService,
		Technique: TechniqueConnect, TimeoutMs: 30000}
	res := Scan(context.Background(), cfg)
	if res.Error == "" {
		t.Fatal("缺少 nmap 时应返回明确错误")
	}
	if !strings.Contains(res.Error, "已尝试") {
		t.Fatalf("错误应包含尝试过的路径: %q", res.Error)
	}
	if len(res.Hints) == 0 || !strings.Contains(res.Hints[0], "nmap") {
		t.Fatalf("应附带安装说明: %+v", res.Hints)
	}
}

// InstallHint 必须覆盖当前平台且包含可执行命令/下载地址。
func TestInstallHintPerPlatform(t *testing.T) {
	hint := InstallHint()
	if hint == "" {
		t.Fatal("安装说明为空")
	}
	switch runtime.GOOS {
	case "windows":
		if !strings.Contains(hint, "nmap.org") || !strings.Contains(hint, `\Nmap`) {
			t.Fatalf("Windows 说明异常: %q", hint)
		}
	case "darwin":
		if !strings.Contains(hint, "brew install nmap") {
			t.Fatalf("macOS 说明异常: %q", hint)
		}
	default:
		if !strings.Contains(hint, "apt") && !strings.Contains(hint, "yum") && !strings.Contains(hint, "apk") {
			t.Fatalf("Linux 说明异常: %q", hint)
		}
	}
}
