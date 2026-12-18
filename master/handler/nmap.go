package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
	"website-monitor/master/nmaptask"
	"website-monitor/monitor/nmapscan"
)

// nmapTasks 本进程内的深度扫描任务表；多探针时一个 group 组合多个 Task。
var nmapTasks = nmaptask.NewManager()

// nmapGroup 多探针分片扫描的父任务。
type nmapGroup struct {
	ID       string
	Targets  []string
	Monitors []string
	TaskIDs  []string // 与 Monitors 下标对齐
	Created  int64
	ExpireAt int64
}

var (
	nmapGroupMu   sync.Mutex
	nmapGroups    = map[string]*nmapGroup{}
	nmapTaskGroup = map[string]string{} // taskID -> groupID
	nmapSaved     = map[string]bool{}   // 已落库的 runID
)

const nmapGroupKeepAfterExpire = 24 * time.Hour

func saveNmapGroup(g *nmapGroup) {
	now := time.Now()
	nmapGroupMu.Lock()
	defer nmapGroupMu.Unlock()
	cleanupNmapGroupsLocked(now)
	nmapGroups[g.ID] = g
	for _, taskID := range g.TaskIDs {
		nmapTaskGroup[taskID] = g.ID
	}
}

func getNmapGroup(id string) (*nmapGroup, bool) {
	now := time.Now()
	nmapGroupMu.Lock()
	defer nmapGroupMu.Unlock()
	cleanupNmapGroupsLocked(now)
	g, ok := nmapGroups[id]
	if !ok {
		return nil, false
	}
	cp := *g
	cp.Targets = append([]string(nil), g.Targets...)
	cp.Monitors = append([]string(nil), g.Monitors...)
	cp.TaskIDs = append([]string(nil), g.TaskIDs...)
	return &cp, true
}

func cleanupNmapGroupsLocked(now time.Time) {
	cutoff := now.Add(-nmapGroupKeepAfterExpire).UnixMilli()
	for id, g := range nmapGroups {
		if g.ExpireAt < cutoff {
			for _, taskID := range g.TaskIDs {
				delete(nmapTaskGroup, taskID)
			}
			delete(nmapGroups, id)
			delete(nmapSaved, id)
		}
	}
}

func nmapGroupOfTask(taskID string) string {
	nmapGroupMu.Lock()
	defer nmapGroupMu.Unlock()
	return nmapTaskGroup[taskID]
}

// nmapScanParam 启动参数。
type nmapScanParam struct {
	Targets           string   `json:"targets"`
	Ports             string   `json:"ports"`
	Profile           string   `json:"profile"`
	Technique         string   `json:"technique"`
	Scripts           []string `json:"scripts"`
	TimeoutMs         int64    `json:"timeoutMs"`
	Monitors          []string `json:"monitors"`
	ConfirmAuthorized bool     `json:"confirmAuthorized"`
}

// nmapTaskOut 单任务/分组的状态输出。
type nmapTaskOut struct {
	TaskID     string             `json:"taskId"`
	Status     string             `json:"status"`
	Monitor    string             `json:"monitor,omitempty"`
	Monitors   []string           `json:"monitors,omitempty"`
	Nodes      []string           `json:"nodes,omitempty"`
	Config     *entity.NmapConfig `json:"config"`
	Result     *entity.NmapResult `json:"result"`
	Error      string             `json:"error,omitempty"`
	Created    int64              `json:"created"`
	DurationMs int64              `json:"durationMs"`
}

// NmapCapabilityItem 一个执行节点的 nmap 可用性。
type NmapCapabilityItem struct {
	Node       string   `json:"node"`
	Online     bool     `json:"online"`
	Local      bool     `json:"local"`
	Available  bool     `json:"available"`
	Version    string   `json:"version,omitempty"`
	Binary     string   `json:"binary,omitempty"`     // 实际使用的 nmap 路径
	Configured string   `json:"configured,omitempty"` // app.yaml 配置值
	Tried      []string `json:"tried,omitempty"`      // 已尝试过的路径
	Error      string   `json:"error,omitempty"`
	Hints      []string `json:"hints,omitempty"` // 安装说明（不可用时）
}

// NmapCapability 查询本机与在线探针的 nmap 可用性。
func NmapCapability(c *ginHelper.GinCtx) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	// 允许前端手动重新检测时清空定位缓存（改了 nmap.binary 或刚装完 nmap 的场景）。
	if v := strings.TrimSpace(c.GetQuery("refresh")); v == "1" || strings.EqualFold(v, "true") {
		nmapscan.ResetDiscovery()
	}

	items := make([]*NmapCapabilityItem, 0, 8)
	discover, version, err := nmapscan.ProbeVersion(ctx)
	local := &NmapCapabilityItem{
		Node: "master", Local: true, Online: true,
		Available: err == nil, Version: version,
		Binary: discover.Binary, Configured: discover.Configured, Tried: discover.Tried,
	}
	if err != nil {
		local.Error = err.Error()
		if !discover.Found {
			local.Error = "未找到可用的 nmap（已尝试: " + strings.Join(discover.Tried, ", ") + "）"
		}
		local.Hints = []string{nmapscan.InstallHint()}
	}
	items = append(items, local)

	monitors := nmapOnlineMonitors()
	if len(monitors) > 0 {
		cfg := &entity.NmapConfig{
			Profile: entity.NmapProfileService, Technique: entity.NmapTechniqueConnect,
			TimeoutMs: nmapscan.DefaultTimeoutMs, CapabilityOnly: true,
		}
		taskIDs := make(map[string]string, len(monitors))
		for _, m := range monitors {
			task := nmapTasks.Create(m, cfg, 90*time.Second)
			taskIDs[m] = task.ID
			if dao.Servers == nil {
				nmapTasks.Fail(task.ID, "探针通道未初始化")
				continue
			}
			if _, err := dao.Servers.Notice(m, constname.NoticeNmapLabel, []byte(task.ID),
				dao.Servers.SetNoticeRetry(2, 1000)); err != nil {
				nmapTasks.Fail(task.ID, "通知探针失败: "+err.Error())
			}
		}

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			allDone := true
			for _, id := range taskIDs {
				if t, ok := nmapTasks.Get(id); ok && t.Status == nmaptask.StatusPending {
					allDone = false
					break
				}
			}
			if allDone {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(200 * time.Millisecond):
			}
		}

		for _, m := range monitors {
			item := &NmapCapabilityItem{Node: m, Online: true}
			if t, ok := nmapTasks.Get(taskIDs[m]); ok {
				if t.Result != nil {
					item.Version = t.Result.Version
					item.Binary = t.Result.Binary
					item.Hints = t.Result.Hints
					item.Available = t.Error == "" && t.Result.Version != ""
					if !item.Available {
						item.Error = firstNonEmpty(t.Result.Error, t.Error)
					}
				} else {
					item.Error = firstNonEmpty(t.Error, "探针未返回 nmap 探测结果（可能未安装或尚未升级）")
					item.Hints = []string{nmapscan.InstallHint()}
				}
			}
			items = append(items, item)
		}
	}

	c.APIOutPut(map[string]any{
		"items":          items,
		"allowedScripts": nmapscan.AllowScripts,
		"binary":         discover.Binary,
		"configured":     discover.Configured,
		"found":          discover.Found,
		"tried":          discover.Tried,
		"installHints":   nmapInstallHints(),
	}, "")
}

// nmapInstallHints 返回三类平台的安装说明，供页面直接展示（不依赖运行平台）。
func nmapInstallHints() map[string]string {
	return map[string]string{
		"current": nmapscan.InstallHint(),
		"linux": "Debian/Ubuntu: sudo apt update && sudo apt install -y nmap\n" +
			"CentOS/RHEL: sudo yum install -y nmap 或 sudo dnf install -y nmap\n" +
			"Alpine: apk add nmap nmap-scripts\n" +
			"Arch: sudo pacman -S nmap",
		"windows": "下载 https://nmap.org/download.html 的 Windows self-installer 并安装（勾选 Npcap）\n" +
			"默认路径 C:\\Program Files (x86)\\Nmap\\nmap.exe（本系统会自动查找）\n" +
			"或 winget install Insecure.Nmap / choco install nmap\n" +
			"若装在其它位置，在 app.yaml 设置 nmap.binary 为绝对路径",
		"macos": "brew install nmap（Apple Silicon 在 /opt/homebrew/bin，Intel 在 /usr/local/bin，本系统会自动查找）\n" +
			"或下载 https://nmap.org/download.html 的 .dmg 安装\n" +
			"若不在默认路径，在 app.yaml 设置 nmap.binary 为绝对路径",
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// nmapUnavailableMsg 统一「本机没有可用 nmap」的提示：明确原因 + 三平台安装说明。
func nmapUnavailableMsg() string {
	d := nmapscan.Discover()
	msg := "本机未找到可用的 nmap"
	if d.Configured != "" {
		msg += "（配置 nmap.binary=" + d.Configured + "）"
	}
	if len(d.Tried) > 0 {
		msg += "；已尝试: " + strings.Join(d.Tried, ", ")
	}
	msg += "。\n安装方式：\n" + nmapscan.InstallHint()
	return msg
}

// nmapOnlineMonitors 返回在线探针（排除内置探针）。
func nmapOnlineMonitors() []string {
	out := make([]string, 0)
	for _, m := range dao.GetClientList() {
		if m == nil || !m.Online {
			continue
		}
		name := strings.TrimSpace(m.Name)
		if name == "" || strings.EqualFold(name, "builtin") || name == "内置探针" {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// NmapStart 启动一次深度扫描。
func NmapStart(c *ginHelper.GinCtx) {
	cfg, monitors, err := parseNmapParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	ttl := time.Duration(nmapscan.EstimateWorstMs(cfg))*time.Millisecond + 2*time.Minute

	if len(monitors) == 0 {
		checkCtx, checkCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _, availErr := nmapscan.ProbeVersion(checkCtx)
		checkCancel()
		if availErr != nil {
			c.APIOutPutError(nil, nmapUnavailableMsg())
			return
		}
		task := nmapTasks.Create("", cfg, ttl)
		ctx, cancel := context.WithTimeout(context.Background(),
			time.Duration(cfg.TimeoutMs)*time.Millisecond+time.Minute)
		nmapTasks.SetCancel(task.ID, cancel)
		go func() {
			defer cancel()
			res := nmapscan.ScanMany(ctx, cfg)
			if _, err := nmapTasks.Complete(task.ID, "master", res); err != nil {
				log.Error("保存 nmap 本机结果失败: ", err)
			}
		}()
		c.APIOutPut(map[string]any{
			"taskId": task.ID, "status": nmaptask.StatusPending, "mode": "master",
			"targets": cfg.Targets, "profile": cfg.Profile,
			"note": "已在本机执行；-sS/-O 需要 root/CAP_NET_RAW",
		}, "深度扫描已启动")
		return
	}

	if dao.Servers == nil {
		c.APIOutPutError(nil, "探针通道未初始化")
		return
	}
	for _, m := range monitors {
		if !requesterMonitorOnline(m) {
			c.APIOutPutError(nil, fmt.Sprintf("探针 %s 不在线", m))
			return
		}
	}

	shards := nmapShardTargets(cfg.Targets, len(monitors))
	taskIDs := make([]string, 0, len(monitors))
	groupID := ""
	if len(monitors) > 1 {
		groupID = nmaptask.NewID() + "-group"
	}
	now := time.Now()
	group := &nmapGroup{
		ID: groupID, Targets: append([]string(nil), cfg.Targets...),
		Monitors: append([]string(nil), monitors...), Created: now.UnixMilli(),
		ExpireAt: now.Add(ttl).UnixMilli(),
	}
	for i, m := range monitors {
		sub := *cfg
		sub.Targets = shards[i]
		task := nmapTasks.Create(m, &sub, ttl)
		taskIDs = append(taskIDs, task.ID)
		if _, err := dao.Servers.Notice(m, constname.NoticeNmapLabel, []byte(task.ID),
			dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
			nmapTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		}
	}
	group.TaskIDs = taskIDs
	if groupID != "" {
		saveNmapGroup(group)
	}

	runID := taskIDs[0]
	if groupID != "" {
		runID = groupID
	}
	c.APIOutPut(map[string]any{
		"taskId": runID, "status": nmaptask.StatusPending, "mode": "remote",
		"monitors": monitors, "tasks": taskIDs, "targets": cfg.Targets, "profile": cfg.Profile,
		"note": "已下发到探针；探针需已安装 nmap",
	}, fmt.Sprintf("深度扫描已下发到 %d 个探针", len(monitors)))
}

// parseNmapParam 解析并校验启动参数。
func parseNmapParam(c *ginHelper.GinCtx) (*entity.NmapConfig, []string, error) {
	param := &nmapScanParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, nil, err
	}
	if !param.ConfirmAuthorized {
		return nil, nil, fmt.Errorf("请先确认已获得目标授权")
	}

	targets, err := nmapParseTargets(param.Targets)
	if err != nil {
		return nil, nil, err
	}
	if len(targets) == 0 {
		return nil, nil, fmt.Errorf("目标不能为空")
	}

	profile := strings.ToLower(strings.TrimSpace(param.Profile))
	if profile == "" {
		profile = entity.NmapProfileService
	}
	switch profile {
	case entity.NmapProfileService, entity.NmapProfileOS, entity.NmapProfileScript, entity.NmapProfileFull:
	default:
		return nil, nil, fmt.Errorf("扫描档位仅支持 service/os/script/full")
	}

	technique := strings.ToLower(strings.TrimSpace(param.Technique))
	if technique == "" {
		technique = entity.NmapTechniqueConnect
	}
	switch technique {
	case entity.NmapTechniqueConnect, entity.NmapTechniqueSYN:
	default:
		return nil, nil, fmt.Errorf("扫描技术仅支持 connect/syn")
	}

	scripts := make([]string, 0, len(param.Scripts))
	for _, s := range param.Scripts {
		s = strings.TrimSpace(s)
		if s != "" {
			scripts = append(scripts, s)
		}
	}
	if len(scripts) > 32 {
		scripts = scripts[:32]
	}

	timeout := param.TimeoutMs
	if timeout == 0 {
		timeout = nmapscan.DefaultTimeoutMs
	}
	if timeout < nmapscan.MinTimeoutMs || timeout > nmapscan.MaxTimeoutMs {
		return nil, nil, fmt.Errorf("超时需在 %d-%d ms", nmapscan.MinTimeoutMs, nmapscan.MaxTimeoutMs)
	}

	cfg := &entity.NmapConfig{
		Targets: targets, Ports: strings.TrimSpace(param.Ports), Profile: profile,
		Technique: technique, Scripts: scripts, TimeoutMs: timeout,
	}
	if err := nmapscan.Validate(cfg); err != nil {
		return nil, nil, err
	}

	monitors := make([]string, 0, len(param.Monitors))
	seen := map[string]bool{}
	for _, m := range param.Monitors {
		m = strings.TrimSpace(m)
		if m == "" || strings.EqualFold(m, "master") || seen[strings.ToLower(m)] {
			continue
		}
		seen[strings.ToLower(m)] = true
		monitors = append(monitors, m)
	}
	if len(monitors) > 4 {
		return nil, nil, fmt.Errorf("单次最多选择 4 个探针")
	}
	return cfg, monitors, nil
}

// nmapParseTargets 拆分目标并做格式/内网策略校验。
func nmapParseTargets(raw string) ([]string, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		if err := nmapTargetAllowed(f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if len(out) > 64 {
		return nil, fmt.Errorf("单次最多 64 个目标，请分批扫描")
	}
	return out, nil
}

func nmapTargetAllowed(raw string) error {
	if strings.HasPrefix(raw, "-") {
		return fmt.Errorf("非法目标: %s", raw)
	}
	if ip := net.ParseIP(raw); ip != nil {
		return nmapIPAllowed(ip, raw)
	}
	if _, ipnet, err := net.ParseCIDR(raw); err == nil {
		if err := nmapIPAllowed(ipnet.IP, raw); err != nil {
			return err
		}
		if ones, _ := ipnet.Mask.Size(); ones < 16 {
			return fmt.Errorf("网段过大（最小 /16）: %s", raw)
		}
		return nil
	}
	host := raw
	if h, _, err := net.SplitHostPort(raw); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		return nmapIPAllowed(ip, raw)
	}
	if host == "" {
		return fmt.Errorf("非法目标: %s", raw)
	}
	if err := dao.CheckURLAllowed("http://" + host + "/"); err != nil {
		return fmt.Errorf("目标不可用或不允许: %s（%v）", raw, err)
	}
	return nil
}

func nmapIPAllowed(ip net.IP, raw string) error {
	if ip.Equal(net.ParseIP("169.254.169.254")) {
		return fmt.Errorf("目标不允许: 云元数据地址")
	}
	if nmapscan.AllowPrivateTargets {
		return nil
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return fmt.Errorf("目标不允许: %s 属于内网/回环地址；如需扫描请在 app.yaml 设置 nmap.allowPrivateTargets: true", raw)
	}
	return nil
}

func nmapShardTargets(targets []string, shards int) [][]string {
	if shards <= 0 {
		return nil
	}
	out := make([][]string, shards)
	for i, t := range targets {
		out[i%shards] = append(out[i%shards], t)
	}
	return out
}

// nmapOutByID 读取单任务或分组的当前状态。
func nmapOutByID(id string) (*nmapTaskOut, bool) {
	if g, ok := getNmapGroup(id); ok {
		return nmapMergeGroup(g), true
	}
	if t, ok := nmapTasks.Get(id); ok {
		return nmapOutFromTask(t), true
	}
	if run, err := dao.NewNmap().Get(id); err == nil {
		nmapGroupMu.Lock()
		nmapSaved[id] = true
		nmapGroupMu.Unlock()
		return nmapOutFromRun(run), true
	}
	return nil, false
}

func nmapOutFromTask(t *nmaptask.Task) *nmapTaskOut {
	out := &nmapTaskOut{
		TaskID: t.ID, Status: t.Status, Monitor: t.Monitor, Config: t.Config,
		Result: t.Result, Error: t.Error, Created: t.Created,
	}
	if t.Status == nmaptask.StatusDone || t.Status == nmaptask.StatusError || t.Status == nmaptask.StatusCanceled {
		if t.Updated > t.Created {
			out.DurationMs = t.Updated - t.Created
		}
	}
	if t.Monitor == "" {
		out.Nodes = []string{"master"}
	} else {
		out.Nodes = []string{t.Monitor}
	}
	// 单任务也要给每台主机标注来源节点；复制一份，避免直接改到任务里共享的结果。
	if t.Result != nil {
		cp := *t.Result
		cp.Hosts = append([]entity.NmapHost(nil), t.Result.Hosts...)
		node := "master"
		if t.Monitor != "" {
			node = t.Monitor
		}
		for i := range cp.Hosts {
			if cp.Hosts[i].Node == "" {
				cp.Hosts[i].Node = node
			}
		}
		out.Result = &cp
	}
	return out
}

func nmapOutFromRun(run *entity.NmapRun) *nmapTaskOut {
	out := &nmapTaskOut{
		TaskID: run.ID, Status: run.Status, Monitor: run.Monitor, Monitors: run.Monitors,
		Nodes: run.Nodes, Config: run.Config, Result: run.Result, Error: run.Error,
		Created: run.Created, DurationMs: run.DurationMs,
	}
	if len(out.Nodes) == 0 {
		if run.Monitor == "" {
			out.Nodes = []string{"master"}
		} else {
			out.Nodes = []string{run.Monitor}
		}
	}
	return out
}

func nmapMergeGroup(g *nmapGroup) *nmapTaskOut {
	out := &nmapTaskOut{
		TaskID: g.ID, Status: nmaptask.StatusPending, Monitors: append([]string(nil), g.Monitors...),
		Created: g.Created, Nodes: []string{}, Result: &entity.NmapResult{Targets: append([]string(nil), g.Targets...)},
	}
	pending, canceled, failed := 0, 0, 0
	var firstConfig *entity.NmapConfig
	errs := make([]string, 0)
	maxDuration := int64(0)
	minCreated := int64(0)
	for _, id := range g.TaskIDs {
		t, ok := nmapTasks.Get(id)
		if !ok {
			continue
		}
		if firstConfig == nil {
			firstConfig = t.Config
		}
		node := t.Monitor
		if node == "" {
			node = "master"
		}
		out.Nodes = append(out.Nodes, node)
		switch t.Status {
		case nmaptask.StatusPending:
			pending++
		case nmaptask.StatusCanceled:
			canceled++
		}
		if t.Error != "" {
			failed++
			errs = append(errs, node+"："+t.Error)
		}
		if t.Result != nil {
			for _, h := range t.Result.Hosts {
				h.Node = node
				out.Result.Hosts = append(out.Result.Hosts, h)
			}
			for _, w := range t.Result.Warnings {
				out.Result.Warnings = append(out.Result.Warnings, node+"："+w)
			}
			if len(t.Result.Args) > 0 && out.Result.Args == "" {
				out.Result.Args = t.Result.Args
			}
		}
		if d := t.Updated - t.Created; d > maxDuration {
			maxDuration = d
		}
		if minCreated == 0 || t.Created < minCreated {
			minCreated = t.Created
		}
	}
	out.Config = firstConfig
	if minCreated > 0 {
		out.Created = minCreated
	}
	out.DurationMs = maxDuration
	if len(out.Nodes) == 0 {
		out.Nodes = append([]string(nil), g.Monitors...)
	}
	switch {
	case pending > 0:
		out.Status = nmaptask.StatusPending
	case canceled == len(g.TaskIDs):
		out.Status = nmaptask.StatusCanceled
	case failed == len(g.TaskIDs):
		out.Status = nmaptask.StatusError
	default:
		out.Status = nmaptask.StatusDone
	}
	out.Error = strings.Join(errs, "；")
	return out
}

// NmapStatus 返回任务/分组状态与结果。
func NmapStatus(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.GetQuery("id"))
	if id == "" {
		id = strings.TrimSpace(c.Param("taskId"))
	}
	if id == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}
	out, ok := nmapOutByID(id)
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	nmapMaybeSave(out)
	c.APIOutPut(out, "")
}

// nmapMaybeSave 完成的任务只落库一次。
func nmapMaybeSave(out *nmapTaskOut) {
	if out == nil || out.Result == nil || out.Config == nil {
		return
	}
	if out.Status == nmaptask.StatusPending {
		return
	}
	if out.Config.CapabilityOnly {
		return
	}
	nmapGroupMu.Lock()
	if nmapSaved[out.TaskID] {
		nmapGroupMu.Unlock()
		return
	}
	nmapSaved[out.TaskID] = true
	nmapGroupMu.Unlock()

	finished := time.Now().UnixMilli()
	run := &entity.NmapRun{
		ID: out.TaskID, Status: out.Status, Targets: out.Config.Targets,
		Monitor: out.Monitor, Monitors: out.Monitors, Nodes: out.Nodes,
		Config: out.Config, Result: out.Result, Error: out.Error,
		Created: out.Created, FinishedAt: finished, DurationMs: out.DurationMs,
	}
	if run.Created == 0 {
		run.Created = finished
	}
	if err := dao.NewNmap().Save(run); err != nil {
		log.Error("保存 nmap 扫描报告失败: ", err)
		nmapGroupMu.Lock()
		delete(nmapSaved, out.TaskID)
		nmapGroupMu.Unlock()
	}
}

// NmapCancel 取消 pending 任务或整组。
func NmapCancel(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.GetQuery("id"))
	if id == "" {
		id = strings.TrimSpace(c.Param("taskId"))
	}
	if id == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}
	if g, ok := getNmapGroup(id); ok {
		n := 0
		for _, taskID := range g.TaskIDs {
			if nmapTasks.Cancel(taskID) {
				n++
			}
		}
		if n == 0 {
			c.APIOutPutError(nil, "任务已结束或无法取消")
			return
		}
		c.APIOutPut(map[string]any{"canceled": n}, "已取消 "+fmt.Sprint(n)+" 个分片任务")
		return
	}
	if !nmapTasks.Cancel(id) {
		c.APIOutPutError(nil, "任务不在运行中或已结束")
		return
	}
	c.APIOutPut("已取消", "已请求取消深度扫描")
}

// NmapRunList 历史报告摘要。
func NmapRunList(c *ginHelper.GinCtx) {
	limit := c.GetQueryInt("limit")
	if limit <= 0 || limit > 50 {
		limit = 30
	}
	list, err := dao.NewNmap().List(limit)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(list, "")
}

// NmapRunDelete 删除历史报告。
func NmapRunDelete(c *ginHelper.GinCtx) {
	if err := dao.NewNmap().Delete(c.Param("runId")); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut("成功", "报告已删除")
}

// NmapRunClear 清空历史报告。
func NmapRunClear(c *ginHelper.GinCtx) {
	if err := dao.NewNmap().Clear(); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut("成功", "报告已清空")
}

// NmapReport 导出报告：format=json|md。
func NmapReport(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.GetQuery("id"))
	if id == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.GetQuery("format")))
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "md" {
		c.APIOutPutError(nil, "仅支持导出 json 或 md")
		return
	}

	out, ok := nmapOutByID(id)
	if !ok {
		run, err := dao.NewNmap().Get(id)
		if err != nil {
			c.APIOutPutError(nil, "任务不存在或已过期")
			return
		}
		out = nmapOutFromRun(run)
	}

	var (
		body        []byte
		contentType string
		filename    string
	)
	if format == "md" {
		body = []byte(nmapMarkdown(out))
		contentType = "text/markdown; charset=utf-8"
		filename = nmapExportName(out) + ".md"
	} else {
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			c.APIOutPutError(err, "生成 JSON 失败")
			return
		}
		body = b
		contentType = "application/json; charset=utf-8"
		filename = nmapExportName(out) + ".json"
	}

	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, contentType, body)
}

func nmapExportName(out *nmapTaskOut) string {
	target := "nmap"
	if out != nil && out.Config != nil && len(out.Config.Targets) > 0 {
		target = out.Config.Targets[0]
	}
	target = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, target)
	id := "scan"
	if out != nil && out.TaskID != "" {
		id = out.TaskID
	}
	return fmt.Sprintf("nmap_%s_%s", target, id)
}

func nmapMarkdown(out *nmapTaskOut) string {
	var b strings.Builder
	b.WriteString("# Nmap 深度扫描报告\n\n")
	b.WriteString("| 项目 | 值 |\n|---|---|\n")
	if out.Config != nil {
		b.WriteString("| 目标 | " + strings.Join(out.Config.Targets, ", ") + " |\n")
		b.WriteString("| 档位 | " + out.Config.Profile + " |\n")
		b.WriteString("| 技术 | " + out.Config.Technique + " |\n")
		if out.Config.Ports != "" {
			b.WriteString("| 端口 | " + out.Config.Ports + " |\n")
		}
	}
	b.WriteString("| 状态 | " + out.Status + " |\n")
	if len(out.Nodes) > 0 {
		b.WriteString("| 执行节点 | " + strings.Join(out.Nodes, ", ") + " |\n")
	}
	b.WriteString("\n")
	if out.Error != "" {
		b.WriteString("> 错误： " + out.Error + "\n\n")
	}
	if out.Result == nil || len(out.Result.Hosts) == 0 {
		b.WriteString("没有返回主机结果。请确认目标可达、端口范围正确，且执行节点已安装 nmap。\n")
		return b.String()
	}
	for _, h := range out.Result.Hosts {
		b.WriteString("## " + h.Address + "\n\n")
		if h.OS != "" {
			b.WriteString("- 操作系统推测：" + h.OS + fmt.Sprintf("（准确度 %d%%）\n", h.Accuracy))
		}
		if len(h.Hostnames) > 0 {
			b.WriteString("- 主机名：" + strings.Join(h.Hostnames, ", ") + "\n")
		}
		if h.Node != "" {
			b.WriteString("- 来源节点：" + h.Node + "\n")
		}
		b.WriteString("\n| 端口 | 协议 | 状态 | 服务 | 产品/版本 | CPE |\n|---|---|---|---|---|---|\n")
		for _, p := range h.Ports {
			pv := strings.TrimSpace(p.Product + " " + p.Version)
			b.WriteString(fmt.Sprintf("| %d | %s | %s | %s | %s | %s |\n",
				p.Port, p.Proto, p.State, p.Service, pv, strings.Join(p.CPEs, "; ")))
		}
		for _, p := range h.Ports {
			for _, sc := range p.Scripts {
				b.WriteString(fmt.Sprintf("\n**脚本 %s（端口 %d）**\n\n```\n%s\n```\n", sc.ID, p.Port, sc.Output))
			}
		}
		b.WriteString("\n")
	}
	if len(out.Result.Warnings) > 0 {
		b.WriteString("## 警告\n\n")
		for _, w := range out.Result.Warnings {
			b.WriteString("- " + w + "\n")
		}
	}
	return b.String()
}

// NmapTaskData 供探针拉取任务配置（/data 接口）。
func NmapTaskData(c *ginHelper.GinCtx) {
	id := c.Param("taskId")
	task, ok := nmapTasks.Get(id)
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if task.Status != nmaptask.StatusPending {
		c.APIOutPutError(nil, "任务已结束")
		return
	}
	c.APIOutPut(task.Config, "")
}

// NmapTaskResult 探针回传扫描结果（/data 接口）。
func NmapTaskResult(c *ginHelper.GinCtx) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<20)

	payload := &struct {
		TaskID  string             `json:"taskId"`
		Monitor string             `json:"monitor"`
		Result  *entity.NmapResult `json:"result"`
	}{}
	if err := c.GetPostArgs(payload); err != nil {
		c.APIOutPutError(nil, "解析结果失败: "+err.Error())
		return
	}
	if payload.TaskID == "" || payload.Result == nil {
		c.APIOutPutError(nil, "任务 id 或结果为空")
		return
	}
	task, ok := nmapTasks.Get(payload.TaskID)
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if _, err := nmapTasks.Complete(payload.TaskID, payload.Monitor, payload.Result); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	// 单探针任务直接落库；分组任务等全部完成后再由状态接口合并落库。
	if task.Config != nil && !task.Config.CapabilityOnly && nmapGroupOfTask(payload.TaskID) == "" {
		nmapMaybeSave(nmapOutFromTask(task))
	}
	c.APIOutPut("成功", "success")
}
