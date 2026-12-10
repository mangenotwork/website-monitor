package dao

import (
	"strings"
	"testing"
)

// 带协议/端口/路径的输入必须先归一化，ICMP 只能打 IP。
func TestPingNormalizesURLInput(t *testing.T) {
	for _, in := range []string{
		"http://127.0.0.1:8080/x?y=1",
		"127.0.0.1",
	} {
		out := Ping(in)
		if out == nil {
			t.Fatalf("%q 返回 nil", in)
		}
		if out.Target != "127.0.0.1" {
			t.Fatalf("%q 归一化后的 target 异常: %q", in, out.Target)
		}
		if out.IP != "127.0.0.1" {
			t.Fatalf("%q 实际探测 IP 异常: %q", in, out.IP)
		}
		if out.Error != "" {
			t.Fatalf("%q 不应有解析错误: %s", in, out.Error)
		}
		if len(out.List) != 4 {
			t.Fatalf("%q 应执行 4 次探测，实际 %d", in, len(out.List))
		}
		for _, row := range out.List {
			if row.Item < 1 || row.Item > 4 {
				t.Fatalf("序号异常: %+v", row)
			}
			if row.Err == "" && row.Ms == "" {
				t.Fatalf("成功结果缺少耗时: %+v", row)
			}
		}
	}
}

// 域名输入要解析成 IP 再探测（localhost 一定能解析）。
func TestPingResolvesDomain(t *testing.T) {
	out := Ping("http://localhost:8080/path")
	if out == nil {
		t.Fatal("返回 nil")
	}
	if out.Target != "localhost" {
		t.Fatalf("target=%q", out.Target)
	}
	if out.IP == "" || out.IP == "localhost" {
		t.Fatalf("没有解析出 IP: %+v", out)
	}
	if out.Error != "" {
		t.Fatalf("不应有解析错误: %s", out.Error)
	}
}

// 无法解析的域名 / 空输入要给出明确原因，而不是静默失败。
func TestPingInvalidInput(t *testing.T) {
	cases := []string{"", "https://", "not-exist-wm.invalid"}
	for _, in := range cases {
		out := Ping(in)
		if out == nil {
			t.Fatalf("%q 返回 nil", in)
		}
		if out.Error == "" {
			t.Fatalf("%q 应给出失败原因: %+v", in, out)
		}
		if len(out.List) != 0 {
			t.Fatalf("%q 解析失败时不应有探测记录: %+v", in, out.List)
		}
	}
}

// IPv6 目标要明确提示不支持，避免出现看不懂的 socket 错误。
func TestPingIPv6Unsupported(t *testing.T) {
	out := Ping("http://[::1]:8080/")
	if out == nil {
		t.Fatal("返回 nil")
	}
	if out.IP != "::1" {
		t.Fatalf("IPv6 归一化异常: %+v", out)
	}
	if !strings.Contains(out.Error, "IPv6") {
		t.Fatalf("应提示暂不支持 IPv6: %q", out.Error)
	}
}
