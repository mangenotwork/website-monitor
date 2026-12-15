package dao

import (
	"bufio"
	"bytes"
	"fmt"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

// MonitorLogEr 监测日志的读写与聚合接口。
type MonitorLogEr interface {
	Write(hostId, mLog string)
	WriteAt(hostId, day, mLog string)
	ReadLog(hostId, day string) []*entity.MonitorLog
	ToMonitorLogObj(str string) *entity.MonitorLog
	DataFormat(mLog *entity.MonitorLog) string
	DeleteLog(hostId string) error
	ReadAll(hostId, day string) ([]*entity.MonitorLog, error)
	AggregateRange(hostId, start, end, uri, granularity string) (*MonitorLogRange, error)
	LogList(hostId string) ([]string, error)
	LogListDay(hostId string) ([]string, error)
	Upload(hostId, day string) (string, error)
}

// NewMonitorLogDao 返回监测日志 DAO 实例。
func NewMonitorLogDao() MonitorLogEr {
	return new(monitorLogDao)
}

type monitorLogDao struct {
}

// Write 追加一行日志到 hostId_YYYYMMDD.log。
func (m *monitorLogDao) Write(hostId, mLog string) {
	m.WriteAt(hostId, utils.NowDateLayout(constname.DayLayout), mLog)
}

// WriteAt 按指定日期文件名写日志。
// udpServer 归一化探针时间后用它按「归一化后的 master 本地日期」落盘，
// 避免探针跨时区/延迟上报时，日志行时间与文件名日期对不上。
func (m *monitorLogDao) WriteAt(hostId, day, mLog string) {
	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}
	if strings.TrimSpace(day) == "" {
		day = utils.NowDateLayout(constname.DayLayout)
	}

	fileName := logPath + hostId + "_" + day + ".log"
	var file *os.File

	if !utils.Exists(fileName) {
		_ = os.MkdirAll(logPath, 0666)
		file, _ = os.Create(fileName)
	} else {
		file, _ = os.OpenFile(fileName, os.O_APPEND|os.O_WRONLY, os.ModeAppend)
	}

	defer func() {
		_ = file.Close()
	}()

	_, err = io.WriteString(file, mLog+"\n")
	if err != nil {
		log.Error("写入日志错误：", err)
		return
	}
}

// DataFormat 把日志结构序列化成一行文本（含 metrics 占位）。
// escapeLogField 与探针侧保持一致：转义分隔符与换行。
func escapeLogField(s string) string {
	if s == "" {
		return ""
	}
	if !strings.ContainsAny(s, "\\|\n\r") {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '|':
			b.WriteString(`\p`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unescapeLogField 还原字段；未知转义保持原样，兼容历史数据里的反斜杠。
func unescapeLogField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '\\':
			b.WriteByte('\\')
			i++
		case 'p':
			b.WriteByte('|')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		default:
			// 未知转义：保留反斜杠本身
			b.WriteByte('\\')
		}
	}
	return b.String()
}

func (m *monitorLogDao) DataFormat(mLog *entity.MonitorLog) string {
	// 与探针保持一致：第 19 个位置固定是 metrics JSON。
	// 留空会让 ToMonitorLogObj 把后面的客户端地址误当成 metrics，这里缺省写 {}。
	metrics := strings.TrimSpace(mLog.Metrics)
	if metrics == "" || !strings.HasPrefix(metrics, "{") {
		metrics = "{}"
	}
	return fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d|%d|%s|%d|%d|%s|%d|%s|%s|%s|%s|%s|%s|",
		escapeLogField(mLog.LogType), escapeLogField(mLog.Time), escapeLogField(mLog.HostId), escapeLogField(mLog.Host),
		escapeLogField(mLog.UriType), escapeLogField(mLog.Uri), mLog.UriCode, mLog.UriMs,
		escapeLogField(mLog.ContrastUri), mLog.ContrastUriCode, mLog.ContrastUriMs,
		escapeLogField(mLog.Ping), mLog.PingMs, escapeLogField(mLog.Msg), escapeLogField(mLog.AlertType),
		escapeLogField(mLog.MonitorName), escapeLogField(mLog.MonitorIP), escapeLogField(mLog.MonitorAddr), metrics)
}

// ReadLog 从文件尾部倒读最近 300 行，按时间倒序返回。
func (m *monitorLogDao) ReadLog(hostId, day string) []*entity.MonitorLog {
	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}

	if day == "" {
		list, err := m.LogListDay(hostId)
		if err != nil || len(list) < 1 {
			log.Info(err)
			return make([]*entity.MonitorLog, 0)
		}
		day = list[0]
	}

	fileName := logPath + hostId + "_" + day + ".log"
	f, err := os.Open(fileName)
	if err != nil {
		log.ErrorF("open file error:%s", err.Error())
		return make([]*entity.MonitorLog, 0)
	}
	defer func() {
		_ = f.Close()
	}()

	stat, err := f.Stat()
	if err != nil || stat.Size() == 0 {
		return make([]*entity.MonitorLog, 0)
	}

	// 从文件尾部按块倒读，凑够 maxCount 行即可，避免逐字节 Seek（1MB 文件约 15 万次系统调用）
	const maxCount = 300
	const chunkSize = 32 * 1024

	pos := stat.Size()
	buf := make([]byte, 0, chunkSize)
	for pos > 0 && bytes.Count(buf, []byte{'\n'}) <= maxCount {
		n := int64(chunkSize)
		if pos < n {
			n = pos
		}
		pos -= n

		chunk := make([]byte, n)
		if _, err := f.ReadAt(chunk, pos); err != nil && err != io.EOF {
			log.Error(err)
			break
		}
		buf = append(chunk, buf...)
	}

	lines := bytes.Split(buf, []byte{'\n'})
	data := make([]*entity.MonitorLog, 0, maxCount)
	for i := len(lines) - 1; i >= 0 && len(data) < maxCount; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		if d := m.ToMonitorLogObj(string(line)); d != nil {
			data = append(data, d)
		}
	}
	return data
}

// ToMonitorLogObj 解析一行日志，字段不足时返回 nil。
func (m *monitorLogDao) ToMonitorLogObj(str string) *entity.MonitorLog {
	strList := strings.Split(str, "|")

	if len(strList) < 18 {
		return nil
	}

	clientIP := ""
	if len(strList) > 18 {
		clientIP = strList[18]
	}
	metrics := ""
	// 新格式在 MonitorAddr 与 ClientIP 之间多了一个 JSON 指标字段
	if len(strList) > 19 && strings.HasPrefix(strings.TrimSpace(strList[18]), "{") {
		metrics = strList[18]
		clientIP = strList[19]
	}

	mLog := &entity.MonitorLog{
		LogType:         unescapeLogField(strList[0]),
		Time:            unescapeLogField(strList[1]),
		HostId:          unescapeLogField(strList[2]),
		Host:            unescapeLogField(strList[3]),
		UriType:         unescapeLogField(strList[4]),
		Uri:             unescapeLogField(strList[5]),
		UriCode:         utils.AnyToInt(strList[6]),
		UriMs:           utils.AnyToInt64(strList[7]),
		ContrastUri:     unescapeLogField(strList[8]),
		ContrastUriCode: utils.AnyToInt(strList[9]),
		ContrastUriMs:   utils.AnyToInt64(strList[10]),
		Ping:            unescapeLogField(strList[11]),
		PingMs:          utils.AnyToInt64(strList[12]),
		Msg:             unescapeLogField(strList[13]),
		AlertType:       unescapeLogField(strList[14]),
		MonitorName:     unescapeLogField(strList[15]),
		MonitorIP:       unescapeLogField(strList[16]),
		MonitorAddr:     unescapeLogField(strList[17]),
		Metrics:         metrics,
		ClientIP:        unescapeLogField(clientIP),
	}

	// 带 ts 的新日志：还原规范化时间戳，供前端按浏览器时区展示。
	if meta := parseLogTimeMeta(metrics); meta != nil {
		mLog.TimeUnix = meta.Timestamp
		mLog.TZOffset = meta.TZOffset
	}
	return mLog
}

// DeleteLog 删除指定站点的全部日志文件。
func (m *monitorLogDao) DeleteLog(hostId string) error {
	var firstErr error
	for _, path := range m.logFiles(hostId) {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Error(err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// logFiles 只匹配指定站点的日志文件，避免 Walk 整个日志目录
func (m *monitorLogDao) logFiles(hostId string) []string {
	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}
	matches, _ := filepath.Glob(filepath.Join(logPath, hostId+"_*.log"))
	return matches
}

// ReadAll 读取指定站点某天的全部日志。
func (m *monitorLogDao) ReadAll(hostId, day string) ([]*entity.MonitorLog, error) {
	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}

	filePath := logPath + hostId + "_" + day + ".log"
	data := make([]*entity.MonitorLog, 0)
	log.Info("filePath = ", filePath)

	f, err := os.Open(filePath)
	if err != nil {
		return data, err
	}

	defer func() {
		_ = f.Close()
	}()

	r := bufio.NewReader(f)

	for {
		line, e := r.ReadBytes('\n')
		if len(line) > 0 {
			if d := m.ToMonitorLogObj(strings.TrimRight(string(line), "\r\n")); d != nil {
				data = append(data, d)
			}
		}
		if e != nil {
			if e != io.EOF {
				log.Error(e)
				err = e
			}
			break
		}
	}

	return data, err
}

// LogList 返回站点的日志文件名列表（升序）。
func (m *monitorLogDao) LogList(hostId string) ([]string, error) {
	list := make([]string, 0)
	for _, path := range m.logFiles(hostId) {
		list = append(list, filepath.Base(path))
	}
	sort.Strings(list)
	return list, nil
}

// LogListDay 返回站点有日志的日期列表（倒序）。
func (m *monitorLogDao) LogListDay(hostId string) ([]string, error) {
	list := make([]string, 0)
	for _, path := range m.logFiles(hostId) {
		parts := strings.SplitN(filepath.Base(path), "_", 2)
		if len(parts) < 2 {
			continue
		}
		list = append(list, strings.TrimSuffix(parts[1], ".log"))
	}
	sort.Slice(list, func(i, j int) bool { return list[i] > list[j] })
	return list, nil
}

// Upload 返回指定日志文件的路径，供下载接口使用。
func (m *monitorLogDao) Upload(hostId, day string) (string, error) {
	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}

	filePath := logPath + hostId + "_" + day + ".log"
	if utils.Exists(filePath) {
		return filePath, nil
	}

	return "", fmt.Errorf("日志不存在")
}
