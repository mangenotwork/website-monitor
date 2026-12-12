// Command dbrecover 从监测日志里重建站点配置。
//
// 用途：data.db 被误删/损坏、又没有备份时，日志文件（log/<hostID>_<日期>.log）
// 里仍保留着每个站点的 Host、监测 URI、对照组与 Ping 目标，可以据此把站点条目补回来。
// 阈值类配置（监测频率、慢响应阈值等）日志里没有的，用默认值兜底，恢复后可在页面上微调。
//
// 用法：
//
//	cd master
//	go run ./cmd/dbrecover -dir .                 # 只打印将恢复什么（预览）
//	go run ./cmd/dbrecover -dir . -apply          # 真正写入
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// logLine 一行监测日志的关键字段（按 "|" 分隔，顺序见 monitor/business mLogSerialize）。
type logLine struct {
	LogType     string
	Time        string
	HostID      string
	Host        string
	UriType     string
	Uri         string
	ContrastUri string
	Ping        string
	Msg         string
	MonitorName string
}

var slowThresholdRe = regexp.MustCompile(`报警时间\((\d+)ms\)`)

// recovered 一个站点从日志里恢复出来的配置。
type recovered struct {
	HostID      string
	Host        string
	ContrastURL string
	Ping        string
	SlowMs      int64
	LastSeen    string
	Lines       int
	UriTypes    map[string]bool
}

func main() {
	dir := flag.String("dir", ".", "master 工作目录（含 log/ 与 conf/）")
	dbPath := flag.String("db", "", "数据库路径，默认取工作目录下 data.db")
	logDir := flag.String("log", "", "日志目录，默认取工作目录下 log/")
	apply := flag.Bool("apply", false, "真正写入数据库（默认只打印）")
	flag.Parse()

	if err := os.Chdir(*dir); err != nil {
		fmt.Fprintln(os.Stderr, "切换工作目录失败:", err)
		os.Exit(1)
	}
	if *dbPath == "" {
		*dbPath = dao.ResolveDBPath("")
	}
	if *logDir == "" {
		*logDir = "./log"
	}

	sites, err := scanLogs(*logDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "扫描日志失败:", err)
		os.Exit(1)
	}
	if len(sites) == 0 {
		fmt.Println("没有从日志里找到任何站点记录（log/ 为空？）")
		return
	}

	fmt.Printf("从日志恢复出 %d 个站点：\n\n", len(sites))
	for _, s := range sites {
		fmt.Printf("  %-42s 日志 %d 行，最近 %s\n", s.Host, s.Lines, s.LastSeen)
		fmt.Printf("      对照组=%s  Ping=%s  慢响应阈值=%dms  监测类型=%v\n",
			s.ContrastURL, s.Ping, s.SlowMs, uriTypesOf(s))
	}

	if !*apply {
		fmt.Printf("\n（预览）数据库：%s\n确认无误后加 -apply 真正写入。\n", *dbPath)
		return
	}

	dao.DB.Path = *dbPath
	dao.DB.Init()
	defer dao.DB.Close()
	dao.BackupDBFile(*dbPath, 5)

	added, skipped := 0, 0
	for _, s := range sites {
		if exist, err := dao.NewWebsite().Select(s.HostID); err == nil && exist != nil && exist.Host != "" {
			skipped++
			continue
		}
		if err := restoreSite(s); err != nil {
			fmt.Fprintf(os.Stderr, "恢复 %s 失败: %v\n", s.Host, err)
			continue
		}
		added++
	}

	fmt.Printf("\n完成：新增 %d 个站点，跳过已存在 %d 个\n", added, skipped)
	fmt.Printf("数据库：%s（已自动备份）\n", *dbPath)
	fmt.Println("提示：监测频率、慢响应阈值等缺失项用了默认值，请到「监测设置」核对。")
}

// scanLogs 遍历日志目录，按 hostID 汇总出可恢复的站点配置。
func scanLogs(logDir string) ([]*recovered, error) {
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return nil, err
	}

	byHost := map[string]*recovered{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if err := scanOneLog(filepath.Join(logDir, e.Name()), byHost); err != nil {
			fmt.Fprintf(os.Stderr, "读取 %s 失败: %v\n", e.Name(), err)
		}
	}

	out := make([]*recovered, 0, len(byHost))
	for _, s := range byHost {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out, nil
}

// scanOneLog 读一个日志文件，把里面的站点信息合并进 byHost。
func scanOneLog(path string, byHost map[string]*recovered) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := parseLogLine(sc.Text())
		if line == nil || line.HostID == "" || line.Host == "" {
			continue
		}

		s := byHost[line.HostID]
		if s == nil {
			s = &recovered{HostID: line.HostID, UriTypes: map[string]bool{}}
			byHost[line.HostID] = s
		}
		s.Host = line.Host
		if line.ContrastUri != "" {
			s.ContrastURL = line.ContrastUri
		}
		if line.Ping != "" {
			s.Ping = line.Ping
		}
		if line.Time != "" {
			s.LastSeen = line.Time
		}
		if line.UriType != "" {
			s.UriTypes[line.UriType] = true
		}
		if m := slowThresholdRe.FindStringSubmatch(line.Msg); len(m) == 2 {
			if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && n > 0 {
				s.SlowMs = n
			}
		}
		s.Lines++
	}
	return sc.Err()
}

// parseLogLine 解析一行日志，字段不足时返回 nil。
func parseLogLine(raw string) *logLine {
	fields := strings.Split(raw, "|")
	if len(fields) < 18 {
		return nil
	}
	return &logLine{
		LogType:     unescape(fields[0]),
		Time:        unescape(fields[1]),
		HostID:      unescape(fields[2]),
		Host:        unescape(fields[3]),
		UriType:     unescape(fields[4]),
		Uri:         unescape(fields[5]),
		ContrastUri: unescape(fields[8]),
		Ping:        unescape(fields[11]),
		Msg:         unescape(fields[13]),
		MonitorName: unescape(fields[15]),
	}
}

// unescape 还原日志里的转义字符（探针写日志时会转义 | 与换行）。
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	return strings.NewReplacer(`\p`, "|", `\n`, "\n", `\r`, "\r", `\\`, `\`).Replace(s)
}

func uriTypesOf(s *recovered) []string {
	out := make([]string, 0, len(s.UriTypes))
	for k := range s.UriTypes {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// restoreSite 把恢复出来的配置写进数据库（直接写，不做可达性校验，避免离线时无法恢复）。
func restoreSite(s *recovered) error {
	slow := s.SlowMs
	if slow <= 0 {
		slow = 3000
	}

	site := &entity.Website{
		Host:         s.Host,
		HostID:       s.HostID,
		MonitorRate:  constname.DefaultMonitorRate,
		ContrastUrl:  s.ContrastURL,
		ContrastTime: constname.DefaultContrastTime,
		Ping:         s.Ping,
		PingTime:     constname.DefaultPingTime,
		Notes:        "由日志恢复，请核对配置",
		Created:      time.Now().Unix(),
	}
	rule := &entity.WebsiteAlarmRule{
		Host:                     s.Host,
		HostID:                   s.HostID,
		WebsiteSlowResponseTime:  slow,
		WebsiteSlowResponseCount: constname.DefaultWebsiteSlowResponseCount,
		SSLCertificateExpire:     constname.DefaultSSLCertificateExpire,
	}
	scan := &entity.WebsiteScanCheckUp{
		Host:        s.Host,
		HostID:      s.HostID,
		ScanDepth:   constname.DefaultUriDepth,
		ScanRate:    constname.DefaultScanRate,
		ScanBadLink: true,
		ScanTDK:     true,
	}

	if err := dao.DB.Set(dao.WebSiteTable, s.HostID, site); err != nil {
		return err
	}
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, s.HostID, rule); err != nil {
		return err
	}
	return dao.DB.Set(dao.WebsiteScanCheckUpTable, s.HostID, scan)
}
