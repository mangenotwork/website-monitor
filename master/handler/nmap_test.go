package handler

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"website-monitor/master/entity"
	"website-monitor/master/nmaptask"
	"website-monitor/monitor/nmapscan"
)

func TestParseNmapParamRequiresAuthorization(t *testing.T) {
	ctx, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"1.1.1.1","profile":"service","confirmAuthorized":false}`)
	if _, _, err := parseNmapParam(ctx); err == nil {
		t.Fatal("未确认授权应拒绝")
	}
}

func TestParseNmapParamDefaults(t *testing.T) {
	ctx, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"1.1.1.1,8.8.8.8","confirmAuthorized":true}`)
	cfg, monitors, err := parseNmapParam(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(monitors) != 0 {
		t.Fatalf("默认应本机执行: %v", monitors)
	}
	if cfg.Profile != entity.NmapProfileService || cfg.Technique != entity.NmapTechniqueConnect {
		t.Fatalf("默认档位/技术异常: %+v", cfg)
	}
	if cfg.TimeoutMs != nmapscan.DefaultTimeoutMs {
		t.Fatalf("默认超时异常: %d", cfg.TimeoutMs)
	}
	if len(cfg.Targets) != 2 || cfg.Targets[0] != "1.1.1.1" {
		t.Fatalf("目标拆分异常: %+v", cfg.Targets)
	}
}

func TestParseNmapParamRejectsBadValues(t *testing.T) {
	cases := []string{
		`{"targets":"","confirmAuthorized":true}`,
		`{"targets":"-oN","confirmAuthorized":true}`,
		`{"targets":"1.1.1.1;rm -rf","confirmAuthorized":true}`,
		`{"targets":"1.1.1.1","profile":"fast","confirmAuthorized":true}`,
		`{"targets":"1.1.1.1","technique":"udp","confirmAuthorized":true}`,
		`{"targets":"1.1.1.1","ports":"80;rm","confirmAuthorized":true}`,
		`{"targets":"1.1.1.1","timeoutMs":1000,"confirmAuthorized":true}`,
		`{"targets":"1.1.1.1","monitors":["a","b","c","d","e"],"confirmAuthorized":true}`,
	}
	for _, body := range cases {
		ctx, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan", body)
		if _, _, err := parseNmapParam(ctx); err == nil {
			t.Fatalf("非法参数应拒绝: %s", body)
		}
	}
}

// 内网目标默认允许（与端口扫描/ICMP 一致）；负载测试目标 10.0.40.9 必须能通过。
func TestParseNmapParamAllowsPrivateByDefault(t *testing.T) {
	old := nmapscan.AllowPrivateTargets
	oldAllowScripts := nmapscan.AllowScripts
	t.Cleanup(func() {
		nmapscan.AllowPrivateTargets = old
		nmapscan.AllowScripts = oldAllowScripts
	})

	nmapscan.AllowPrivateTargets = true
	nmapscan.AllowScripts = false
	ctx, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"10.0.40.9,127.0.0.1,192.168.1.0/24","confirmAuthorized":true}`)
	cfg, _, err := parseNmapParam(ctx)
	if err != nil {
		t.Fatalf("默认应允许内网目标: %v", err)
	}
	if len(cfg.Targets) != 3 || cfg.Targets[0] != "10.0.40.9" {
		t.Fatalf("目标异常: %+v", cfg.Targets)
	}

	// 显式收紧后拒绝内网，但元数据地址始终拒绝。
	nmapscan.AllowPrivateTargets = false
	ctx2, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"10.0.40.9","confirmAuthorized":true}`)
	if _, _, err := parseNmapParam(ctx2); err == nil || !strings.Contains(err.Error(), "nmap.allowPrivateTargets") {
		t.Fatalf("收紧后应拒绝且提示正确开关: %v", err)
	}

	ctx3, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"169.254.169.254","confirmAuthorized":true}`)
	if _, _, err := parseNmapParam(ctx3); err == nil {
		t.Fatal("云元数据地址必须始终拒绝")
	}
}

func TestParseNmapParamPrivateTargetsConfig(t *testing.T) {
	old := nmapscan.AllowPrivateTargets
	t.Cleanup(func() { nmapscan.AllowPrivateTargets = old })

	nmapscan.AllowPrivateTargets = false
	ctx, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"127.0.0.1,192.168.1.0/24","confirmAuthorized":true}`)
	if _, _, err := parseNmapParam(ctx); err == nil {
		t.Fatal("收紧后内网目标应被拒绝")
	}

	// 元数据地址始终拒绝
	ctx2, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"169.254.169.254","confirmAuthorized":true}`)
	if _, _, err := parseNmapParam(ctx2); err == nil {
		t.Fatal("云元数据地址必须始终拒绝")
	}
}

func TestParseNmapParamScripts(t *testing.T) {
	oldAllow := nmapscan.AllowScripts
	t.Cleanup(func() { nmapscan.AllowScripts = oldAllow })

	nmapscan.AllowScripts = false
	ctx, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"1.1.1.1","profile":"full","confirmAuthorized":true}`)
	if _, _, err := parseNmapParam(ctx); err == nil || !strings.Contains(err.Error(), "NSE") {
		t.Fatalf("NSE 关闭时应拒绝 script/full: %v", err)
	}

	nmapscan.AllowScripts = true
	ctx2, _ := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"1.1.1.1","profile":"script","scripts":["http-title"],"confirmAuthorized":true}`)
	cfg, _, err := parseNmapParam(ctx2)
	if err != nil {
		t.Fatalf("开启后应允许: %v", err)
	}
	if len(cfg.Scripts) != 1 || cfg.Scripts[0] != "http-title" {
		t.Fatalf("脚本异常: %+v", cfg.Scripts)
	}
}

func TestNmapStartRejectsWhenBinaryMissing(t *testing.T) {
	old := nmapscan.Binary
	nmapscan.Binary = "definitely-not-nmap-binary"
	t.Cleanup(func() { nmapscan.Binary = old })

	ctx, rec := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"1.1.1.1","profile":"service","confirmAuthorized":true}`)
	NmapStart(ctx)
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应不是 JSON: %v %s", err, rec.Body.String())
	}
	if out.Code == 0 {
		t.Fatal("nmap 缺失时本机扫描应被拒绝")
	}
	if !strings.Contains(out.Msg, "不可用") && !strings.Contains(out.Msg, "nmap") {
		t.Fatalf("错误信息应可定位: %q", out.Msg)
	}
}

func TestNmapCapabilityLocalMissing(t *testing.T) {
	old := nmapscan.Binary
	nmapscan.Binary = "definitely-not-nmap-binary"
	nmapscan.ResetDiscovery()
	t.Cleanup(func() {
		nmapscan.Binary = old
		nmapscan.ResetDiscovery()
	})

	ctx, rec := subdomainTestCtx(t, "GET", "/api/tool/nmap/capability", `{}`)
	NmapCapability(ctx)
	var out struct {
		Code int `json:"code"`
		Data struct {
			Items        []NmapCapabilityItem `json:"items"`
			Found        bool                 `json:"found"`
			Tried        []string             `json:"tried"`
			InstallHints map[string]string    `json:"installHints"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应不是 JSON: %v %s", err, rec.Body.String())
	}
	if len(out.Data.Items) == 0 || out.Data.Items[0].Available {
		t.Fatalf("本机 nmap 缺失应标记不可用: %+v", out.Data.Items)
	}
	if out.Data.Items[0].Error == "" {
		t.Fatal("不可用时应带回原因")
	}
	if out.Data.Found {
		t.Fatal("found 应为 false")
	}
	// 必须给出三平台安装说明，页面据此展示。
	for _, k := range []string{"linux", "windows", "macos", "current"} {
		if strings.TrimSpace(out.Data.InstallHints[k]) == "" {
			t.Fatalf("缺少 %s 安装说明: %+v", k, out.Data.InstallHints)
		}
	}
	if !strings.Contains(out.Data.InstallHints["linux"], "apt") {
		t.Fatalf("Linux 说明异常: %q", out.Data.InstallHints["linux"])
	}
	if !strings.Contains(out.Data.InstallHints["windows"], "nmap.org") {
		t.Fatalf("Windows 说明异常: %q", out.Data.InstallHints["windows"])
	}
	if !strings.Contains(out.Data.InstallHints["macos"], "brew") {
		t.Fatalf("macOS 说明异常: %q", out.Data.InstallHints["macos"])
	}
}

// 启动扫描时找不到 nmap：错误消息要包含已尝试路径与安装说明，便于用户直接照做。
func TestNmapStartMissingBinaryShowsInstallHints(t *testing.T) {
	old := nmapscan.Binary
	nmapscan.Binary = "definitely-not-nmap-binary"
	nmapscan.ResetDiscovery()
	t.Cleanup(func() {
		nmapscan.Binary = old
		nmapscan.ResetDiscovery()
	})

	ctx, rec := subdomainTestCtx(t, "POST", "/api/tool/nmap/scan",
		`{"targets":"1.1.1.1","profile":"service","confirmAuthorized":true}`)
	NmapStart(ctx)
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应不是 JSON: %v %s", err, rec.Body.String())
	}
	if out.Code == 0 {
		t.Fatal("nmap 缺失时本机扫描应被拒绝")
	}
	if !strings.Contains(out.Msg, "已尝试") {
		t.Fatalf("错误应包含尝试过的路径: %q", out.Msg)
	}
	if !strings.Contains(out.Msg, "nmap") || !strings.Contains(out.Msg, "安装") {
		t.Fatalf("错误应包含安装说明: %q", out.Msg)
	}
}

func TestNmapShardTargets(t *testing.T) {
	shards := nmapShardTargets([]string{"a", "b", "c", "d", "e"}, 2)
	if len(shards) != 2 || len(shards[0]) != 3 || len(shards[1]) != 2 {
		t.Fatalf("分片异常: %+v", shards)
	}
	if shards[0][0] != "a" || shards[0][1] != "c" || shards[1][0] != "b" {
		t.Fatalf("轮转分片错误: %+v", shards)
	}
}

func TestNmapMergeGroup(t *testing.T) {
	cfg := &entity.NmapConfig{Targets: []string{"1.1.1.1"}, Profile: entity.NmapProfileService,
		Technique: entity.NmapTechniqueConnect, TimeoutMs: 60000}

	t1 := nmapTasks.Create("probe-1", cfg, 5*time.Minute)
	res1 := &entity.NmapResult{Targets: []string{"1.1.1.1"}, Hosts: []entity.NmapHost{{Address: "1.1.1.1"}},
		Warnings: []string{"warning-1"}}
	if _, err := nmapTasks.Complete(t1.ID, "probe-1", res1); err != nil {
		t.Fatal(err)
	}

	cfg2 := *cfg
	cfg2.Targets = []string{"2.2.2.2"}
	t2 := nmapTasks.Create("probe-2", &cfg2, 5*time.Minute)
	res2 := &entity.NmapResult{Targets: []string{"2.2.2.2"}, Hosts: []entity.NmapHost{{Address: "2.2.2.2"}}}
	if _, err := nmapTasks.Complete(t2.ID, "probe-2", res2); err != nil {
		t.Fatal(err)
	}

	g := &nmapGroup{ID: "nmap-group-test", Targets: []string{"1.1.1.1", "2.2.2.2"},
		Monitors: []string{"probe-1", "probe-2"}, TaskIDs: []string{t1.ID, t2.ID},
		Created: time.Now().UnixMilli(), ExpireAt: time.Now().Add(time.Hour).UnixMilli()}
	saveNmapGroup(g)

	out, ok := nmapOutByID(g.ID)
	if !ok || out.Status != nmaptask.StatusDone {
		t.Fatalf("分组状态异常: %+v", out)
	}
	if len(out.Result.Hosts) != 2 {
		t.Fatalf("合并主机数异常: %+v", out.Result.Hosts)
	}
	if len(out.Nodes) != 2 || out.Nodes[0] != "probe-1" || out.Nodes[1] != "probe-2" {
		t.Fatalf("节点标注异常: %+v", out.Nodes)
	}
	if out.Result.Hosts[0].Node != "probe-1" || out.Result.Hosts[1].Node != "probe-2" {
		t.Fatalf("主机来源节点异常: %+v", out.Result.Hosts)
	}
	if len(out.Result.Warnings) != 1 || !strings.Contains(out.Result.Warnings[0], "warning-1") {
		t.Fatalf("警告合并异常: %+v", out.Result.Warnings)
	}
}
