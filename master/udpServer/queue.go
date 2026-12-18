package udpServer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mangenotwork/common/log"
	udp "github.com/mangenotwork/udp_comm"
)

// 上报优先级：Alert/Error 最高，Info 次之，System/脏数据最低。
const (
	reportPriorityLow = iota
	reportPriorityNormal
	reportPriorityHigh
)

// 分级队列容量：高优先级队列小但保证及时处理，普通队列大，低优先级最小。
const (
	highQueueSize   = 1024
	normalQueueSize = 4096
	lowQueueSize    = 512
)

// spool 限额：单文件 8MB、最多 64 个文件、总量 128MB；超限删最旧文件。
const (
	spoolMaxFileBytes = 8 << 20
	spoolMaxFiles     = 64
	spoolMaxTotal     = 128 << 20
)

// queueConfig 队列与 spool 配置；测试可调小。
type queueConfig struct {
	workers      int
	highSize     int
	normalSize   int
	lowSize      int
	spoolDir     string
	spoolMaxFile int64
	spoolMaxN    int
	spoolMaxAll  int64
}

func defaultQueueConfig(dir string) queueConfig {
	if strings.TrimSpace(dir) == "" {
		// 默认放在 data 目录下：Docker 的 master-data 卷覆盖 /app/data，
		// 重启容器后 spool 不会丢。
		dir = "./data/spool/udp/"
	}
	return queueConfig{
		workers:      6,
		highSize:     highQueueSize,
		normalSize:   normalQueueSize,
		lowSize:      lowQueueSize,
		spoolDir:     dir,
		spoolMaxFile: spoolMaxFileBytes,
		spoolMaxN:    spoolMaxFiles,
		spoolMaxAll:  spoolMaxTotal,
	}
}

// 统计计数器。
type reportCounters struct {
	received    uint64
	high        uint64
	normal      uint64
	low         uint64
	droppedHigh uint64
	droppedNorm uint64
	droppedLow  uint64
	spooled     uint64
	spoolDrop   uint64
	replayed    uint64
	writeErr    uint64
}

// ReportStats 供日志/接口查看的队列与 spool 状态。
type ReportStats struct {
	Received      uint64 `json:"received"`
	High          uint64 `json:"high"`
	Normal        uint64 `json:"normal"`
	Low           uint64 `json:"low"`
	DroppedHigh   uint64 `json:"droppedHigh"`
	DroppedNormal uint64 `json:"droppedNormal"`
	DroppedLow    uint64 `json:"droppedLow"`
	Spooled       uint64 `json:"spooled"`
	SpoolDropped  uint64 `json:"spoolDropped"`
	Replayed      uint64 `json:"replayed"`
	WriteErrors   uint64 `json:"writeErrors"`
	QueueHigh     int    `json:"queueHigh"`
	QueueNormal   int    `json:"queueNormal"`
	QueueLow      int    `json:"queueLow"`
	SpoolFiles    int    `json:"spoolFiles"`
	SpoolBytes    int64  `json:"spoolBytes"`
	SpoolPending  int    `json:"spoolPending"`
	Accepting     bool   `json:"accepting"`
}

// spoolItem 一条待落盘的上报。
type spoolItem struct {
	IP   string `json:"ip,omitempty"`
	Addr string `json:"addr,omitempty"`
	Name string `json:"name,omitempty"`
	Body string `json:"body"` // base64
	Prio int    `json:"prio"`
	At   int64  `json:"at"`
}

// reportQueue 分级内存队列 + 磁盘 spool。
//
// 设计目标：
//   - Alert/Error 优先处理，队列满时落盘而不是丢弃；
//   - 普通上报队列满时也落盘；
//   - 低优先级（System/脏数据）在内存满时直接丢弃，保护高优先级路径；
//   - spool 超限时删最旧文件，保证磁盘不被写满；
//   - 后台 drain 在队列压力下降后把 spool 重新送回内存队列。
type reportQueue struct {
	cfg     queueConfig
	process func(monitorJob)

	high   chan monitorJob
	normal chan monitorJob
	low    chan monitorJob

	spoolCh chan spoolItem

	accepting   atomic.Bool
	spoolClosed atomic.Bool
	stopCh      chan struct{}
	workerWG    sync.WaitGroup
	spoolWG     sync.WaitGroup
	drainWG     sync.WaitGroup
	drainMu     sync.Mutex
	drainFlag   sync.Once

	spoolMu   sync.Mutex
	spoolFile *os.File
	spoolSize int64
	spoolPath string
	spoolSeq  int64

	counters reportCounters
}

// newReportQueue 创建并启动队列（含 spool 目录扫描与后台 drain）。
func newReportQueue(cfg queueConfig, process func(monitorJob)) *reportQueue {
	if process == nil {
		process = processMonitorJob
	}
	if cfg.workers <= 0 {
		cfg.workers = 2
	}
	if cfg.highSize <= 0 {
		cfg.highSize = 16
	}
	if cfg.normalSize <= 0 {
		cfg.normalSize = 64
	}
	if cfg.lowSize <= 0 {
		cfg.lowSize = 16
	}
	if cfg.spoolMaxFile <= 0 {
		cfg.spoolMaxFile = spoolMaxFileBytes
	}
	if cfg.spoolMaxN <= 0 {
		cfg.spoolMaxN = spoolMaxFiles
	}
	if cfg.spoolMaxAll <= 0 {
		cfg.spoolMaxAll = spoolMaxTotal
	}

	q := &reportQueue{
		cfg:     cfg,
		process: process,
		high:    make(chan monitorJob, cfg.highSize),
		normal:  make(chan monitorJob, cfg.normalSize),
		low:     make(chan monitorJob, cfg.lowSize),
		spoolCh: make(chan spoolItem, 2048),
		stopCh:  make(chan struct{}),
	}
	q.accepting.Store(true)
	_ = os.MkdirAll(q.cfg.spoolDir, 0o755)

	for i := 0; i < cfg.workers; i++ {
		q.workerWG.Add(1)
		go q.worker()
	}
	q.spoolWG.Add(1)
	go q.spoolWriter()
	q.drainWG.Add(1)
	go q.drainer()
	return q
}

// classifyPriority 按日志首字段分级。格式：LogType|Time|...
func classifyPriority(body []byte) int {
	i := bytes.IndexByte(body, '|')
	if i <= 0 {
		return reportPriorityLow
	}
	switch string(body[:i]) {
	case "Alert", "Error":
		return reportPriorityHigh
	case "Info":
		return reportPriorityNormal
	case "System":
		return reportPriorityLow
	default:
		return reportPriorityLow
	}
}

// enqueue 按优先级入队；满时按级别处理（落盘或丢弃）。
func (q *reportQueue) enqueue(job monitorJob) {
	atomic.AddUint64(&q.counters.received, 1)
	prio := classifyPriority(job.body)

	if !q.accepting.Load() {
		// 关闭中：不再进内存队列，直接落盘，重启后由 spool 恢复。
		q.spool(job, prio)
		return
	}

	switch prio {
	case reportPriorityHigh:
		select {
		case q.high <- job:
			atomic.AddUint64(&q.counters.high, 1)
		default:
			q.spool(job, prio)
		}
	case reportPriorityNormal:
		select {
		case q.normal <- job:
			atomic.AddUint64(&q.counters.normal, 1)
		default:
			q.spool(job, prio)
		}
	default:
		select {
		case q.low <- job:
			atomic.AddUint64(&q.counters.low, 1)
		default:
			atomic.AddUint64(&q.counters.droppedLow, 1)
		}
	}
}

// spool 把上报写入磁盘；高优先级最多等 2 秒，普通/低优先级写不进去就丢弃。
func (q *reportQueue) spool(job monitorJob, prio int) {
	item := spoolItem{
		Body: base64.StdEncoding.EncodeToString(job.body),
		Prio: prio,
		At:   time.Now().UnixMilli(),
	}
	if job.info != nil {
		item.Name = job.info.Name
		if job.info.Addr != nil {
			item.Addr = job.info.Addr.String()
			item.IP = job.info.Addr.IP.String()
		}
	}

	if prio == reportPriorityHigh {
		if q.spoolClosed.Load() {
			atomic.AddUint64(&q.counters.droppedHigh, 1)
			return
		}
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case q.spoolCh <- item:
			atomic.AddUint64(&q.counters.spooled, 1)
		case <-timer.C:
			atomic.AddUint64(&q.counters.spoolDrop, 1)
			atomic.AddUint64(&q.counters.droppedHigh, 1)
		case <-q.stopCh:
			atomic.AddUint64(&q.counters.droppedHigh, 1)
		}
		return
	}

	if q.spoolClosed.Load() {
		atomic.AddUint64(&q.counters.spoolDrop, 1)
		if prio == reportPriorityNormal {
			atomic.AddUint64(&q.counters.droppedNorm, 1)
		} else {
			atomic.AddUint64(&q.counters.droppedLow, 1)
		}
		return
	}

	select {
	case q.spoolCh <- item:
		atomic.AddUint64(&q.counters.spooled, 1)
	default:
		atomic.AddUint64(&q.counters.spoolDrop, 1)
		if prio == reportPriorityNormal {
			atomic.AddUint64(&q.counters.droppedNorm, 1)
		} else {
			atomic.AddUint64(&q.counters.droppedLow, 1)
		}
	}
}

// worker 优先消费高优先级队列；任一时刻先 drain high，再 normal/low。
func (q *reportQueue) worker() {
	defer q.workerWG.Done()
	for {
		select {
		case job := <-q.high:
			q.process(job)
			continue
		default:
		}

		select {
		case job := <-q.high:
			q.process(job)
		case job := <-q.normal:
			q.process(job)
		case job := <-q.low:
			q.process(job)
		case <-q.stopCh:
			return
		}
	}
}

// spoolWriter 串行写 spool 文件，按大小轮转并清理超限旧文件。
func (q *reportQueue) spoolWriter() {
	defer q.spoolWG.Done()
	for item := range q.spoolCh {
		if err := q.writeSpoolItem(item); err != nil {
			atomic.AddUint64(&q.counters.writeErr, 1)
			log.Error("上报 spool 写入失败: ", err)
		}
	}
	q.closeSpoolFile()
}

func (q *reportQueue) writeSpoolItem(item spoolItem) error {
	q.spoolMu.Lock()
	defer q.spoolMu.Unlock()

	if q.spoolFile == nil {
		name := fmt.Sprintf("report-%d-%d.jsonl", time.Now().UnixMilli(), atomic.AddInt64(&q.spoolSeq, 1))
		path := filepath.Join(q.cfg.spoolDir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		q.spoolFile = f
		q.spoolPath = path
		q.spoolSize = 0
	}

	data, err := json.Marshal(item)
	if err != nil {
		return err
	}
	line := append(data, '\n')
	if _, err := q.spoolFile.Write(line); err != nil {
		return err
	}
	q.spoolSize += int64(len(line))

	if q.spoolSize >= q.cfg.spoolMaxFile {
		q.closeSpoolFileLocked()
	}
	return q.rotateCleanupLocked()
}

func (q *reportQueue) closeSpoolFile() {
	q.spoolMu.Lock()
	q.closeSpoolFileLocked()
	q.spoolMu.Unlock()
}

func (q *reportQueue) closeSpoolFileLocked() {
	if q.spoolFile == nil {
		return
	}
	// 关闭前 fsync，避免重启后丢掉刚写入的告警。
	_ = q.spoolFile.Sync()
	_ = q.spoolFile.Close()
	q.spoolFile = nil
	q.spoolPath = ""
	q.spoolSize = 0
}

// rotateCleanupLocked 文件数/总量超限时删除最旧文件（当前写入文件除外）。
func (q *reportQueue) rotateCleanupLocked() error {
	files, total, err := q.scanSpool()
	if err != nil {
		return err
	}
	if len(files) <= q.cfg.spoolMaxN && total <= q.cfg.spoolMaxAll {
		return nil
	}
	n := len(files)
	for _, f := range files {
		if n <= q.cfg.spoolMaxN && total <= q.cfg.spoolMaxAll {
			break
		}
		if q.spoolPath != "" && f.path == q.spoolPath {
			continue
		}
		if err := os.Remove(f.path); err != nil {
			continue
		}
		n--
		total -= f.size
	}
	return nil
}

type spoolFileInfo struct {
	path  string
	size  int64
	mtime time.Time
}

// scanSpool 列出 spool 文件（按修改时间从旧到新）。
func (q *reportQueue) scanSpool() ([]spoolFileInfo, int64, error) {
	entries, err := os.ReadDir(q.cfg.spoolDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	out := make([]spoolFileInfo, 0, len(entries))
	var total int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, spoolFileInfo{
			path: filepath.Join(q.cfg.spoolDir, e.Name()), size: info.Size(), mtime: info.ModTime(),
		})
		total += info.Size()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mtime.Before(out[j].mtime) })
	return out, total, nil
}

// drainer 周期把 spool 重新送回队列；仅在内存队列压力较低时回放。
func (q *reportQueue) drainer() {
	defer q.drainWG.Done()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-q.stopCh:
			return
		case <-ticker.C:
			q.drainOnce(false)
		}
	}
}

// drainOnce 回放一个 spool 文件；blocking=false 时队列满就保留剩余行。
func (q *reportQueue) drainOnce(blocking bool) int {
	q.drainMu.Lock()
	defer q.drainMu.Unlock()
	if !blocking && q.pending() > 0 {
		return 0
	}
	files, _, err := q.scanSpool()
	if err != nil || len(files) == 0 {
		return 0
	}

	replayed := 0
	progress := false
	active := q.activeSpoolPath()
	for _, f := range files {
		// 跳过仍在写入的文件（活动文件被 writer 持有句柄，Windows 上无法删除）。
		if f.path == active {
			continue
		}
		if !blocking && time.Since(f.mtime) < 2*time.Second {
			continue
		}
		done, n := q.replayFile(f.path, blocking)
		replayed += n
		if done {
			if err := os.Remove(f.path); err != nil {
				log.Warn("删除 spool 文件失败，停止本轮回放: ", err)
				break
			}
			progress = true
			continue
		}
		// 只回放了一部分：剩余行已写回文件，下一轮继续。
		if n > 0 {
			progress = true
		}
		break
	}
	if !progress {
		// 没有任何文件被消费/删除，避免上层 Drain 无限循环重放同一文件。
		return 0
	}
	return replayed
}

// replayFile 逐行回放；返回是否全部消费成功，以及回放条数。
func (q *reportQueue) replayFile(path string, blocking bool) (bool, int) {
	f, err := os.Open(path)
	if err != nil {
		return false, 0
	}
	defer func() { _ = f.Close() }()

	lines := make([]string, 0, 256)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 512<<10), 1<<20)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return false, 0
	}

	replayed := 0
	for i, line := range lines {
		item, ok := decodeSpoolLine(line)
		if !ok {
			continue
		}
		job := spoolItemToJob(item)
		ok2 := q.tryEnqueueDirect(job, item.Prio, blocking)
		if !ok2 {
			// 把尚未回放的行写回文件（含当前这条），保证不丢。
			q.rewriteRemaining(path, lines[i:])
			return false, replayed
		}
		atomic.AddUint64(&q.counters.replayed, 1)
		replayed++
	}
	return true, replayed
}

func decodeSpoolLine(line string) (spoolItem, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return spoolItem{}, false
	}
	item := spoolItem{}
	if err := json.Unmarshal([]byte(line), &item); err != nil {
		return spoolItem{}, false
	}
	if item.Body == "" {
		return spoolItem{}, false
	}
	return item, true
}

func spoolItemToJob(item spoolItem) monitorJob {
	body, err := base64.StdEncoding.DecodeString(item.Body)
	if err != nil {
		return monitorJob{}
	}
	info := &udp.ClientInfo{Name: item.Name}
	if item.Addr != "" {
		if addr, err := net.ResolveUDPAddr("udp", item.Addr); err == nil {
			info.Addr = addr
		} else {
			info.Addr = &net.UDPAddr{IP: net.ParseIP(item.IP)}
		}
	}
	return monitorJob{info: info, body: body}
}

// tryEnqueueDirect 回放专用：不落盘，直接尝试入对应队列。
func (q *reportQueue) tryEnqueueDirect(job monitorJob, prio int, blocking bool) bool {
	if len(job.body) == 0 {
		return true
	}
	ch := q.normal
	switch prio {
	case reportPriorityHigh:
		ch = q.high
	case reportPriorityLow:
		ch = q.low
	}
	if blocking {
		select {
		case ch <- job:
			return true
		case <-q.stopCh:
			return false
		}
	}
	select {
	case ch <- job:
		return true
	default:
		return false
	}
}

func (q *reportQueue) rewriteRemaining(path string, lines []string) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	for _, line := range lines {
		_, _ = f.WriteString(line + "\n")
	}
	_ = f.Close()
	_ = os.Rename(tmp, path)
}

func (q *reportQueue) activeSpoolPath() string {
	q.spoolMu.Lock()
	defer q.spoolMu.Unlock()
	return q.spoolPath
}

// pending 返回内存队列中待处理条数。
func (q *reportQueue) pending() int {
	return len(q.high) + len(q.normal) + len(q.low)
}

// BeginShutdown 停止接收新的内存入队；之后的来报直接落盘。
func (q *reportQueue) BeginShutdown() {
	q.accepting.Store(false)
}

// Drain 优雅关闭：先清空内存队列，再回放 spool，最后停 worker 与 spool 写入。
// ctx 到期时把内存队列剩余项同步写入 spool，保证下次启动可恢复。
// 多次调用只执行一次，避免重复 close 通道。
func (q *reportQueue) Drain(ctx context.Context) {
	q.drainFlag.Do(func() { q.drain(ctx) })
}

func (q *reportQueue) drain(ctx context.Context) {
	// 1. 等内存队列清空（worker 仍在工作）。
	for q.pending() > 0 {
		select {
		case <-ctx.Done():
			q.flushQueuesToSpool()
			q.stop()
			return
		case <-time.After(20 * time.Millisecond):
		}
	}

	// 2. 先让 spool writer 把缓冲写完并关闭活动文件（Windows 上活动文件被占用无法删除）。
	deadline := time.Now().Add(5 * time.Second)
	for len(q.spoolCh) > 0 && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	q.spoolClosed.Store(true)
	close(q.spoolCh)
	q.spoolWG.Wait()

	// 3. 阻塞式回放 spool，直到没有可回放文件或超时（worker 仍在处理）。
	for {
		if ctx.Err() != nil {
			break
		}
		replayed := q.drainOnce(true)
		if replayed == 0 {
			break
		}
		for q.pending() > 0 {
			select {
			case <-ctx.Done():
				break
			case <-time.After(20 * time.Millisecond):
			}
			if ctx.Err() != nil {
				break
			}
		}
		if ctx.Err() != nil {
			break
		}
	}

	q.stop()
}

func (q *reportQueue) stop() {
	select {
	case <-q.stopCh:
	default:
		close(q.stopCh)
	}
	q.workerWG.Wait()
	q.drainWG.Wait()
}

// flushQueuesToSpool 超时时把剩余内存队列同步写入 spool（尽力而为）。
func (q *reportQueue) flushQueuesToSpool() {
	for {
		select {
		case job := <-q.high:
			q.writeSpoolSync(job, reportPriorityHigh)
		case job := <-q.normal:
			q.writeSpoolSync(job, reportPriorityNormal)
		case job := <-q.low:
			q.writeSpoolSync(job, reportPriorityLow)
		default:
			return
		}
	}
}

func (q *reportQueue) writeSpoolSync(job monitorJob, prio int) {
	item := spoolItem{Body: base64.StdEncoding.EncodeToString(job.body), Prio: prio, At: time.Now().UnixMilli()}
	if job.info != nil {
		item.Name = job.info.Name
		if job.info.Addr != nil {
			item.Addr = job.info.Addr.String()
			item.IP = job.info.Addr.IP.String()
		}
	}
	if err := q.writeSpoolItem(item); err != nil {
		atomic.AddUint64(&q.counters.writeErr, 1)
	}
}

// stats 返回当前统计与 spool 占用。
func (q *reportQueue) stats() ReportStats {
	s := ReportStats{
		Received:      atomic.LoadUint64(&q.counters.received),
		High:          atomic.LoadUint64(&q.counters.high),
		Normal:        atomic.LoadUint64(&q.counters.normal),
		Low:           atomic.LoadUint64(&q.counters.low),
		DroppedHigh:   atomic.LoadUint64(&q.counters.droppedHigh),
		DroppedNormal: atomic.LoadUint64(&q.counters.droppedNorm),
		DroppedLow:    atomic.LoadUint64(&q.counters.droppedLow),
		Spooled:       atomic.LoadUint64(&q.counters.spooled),
		SpoolDropped:  atomic.LoadUint64(&q.counters.spoolDrop),
		Replayed:      atomic.LoadUint64(&q.counters.replayed),
		WriteErrors:   atomic.LoadUint64(&q.counters.writeErr),
		QueueHigh:     len(q.high),
		QueueNormal:   len(q.normal),
		QueueLow:      len(q.low),
		SpoolPending:  len(q.spoolCh),
		Accepting:     q.accepting.Load(),
	}
	files, total, _ := q.scanSpool()
	s.SpoolFiles = len(files)
	s.SpoolBytes = total
	return s
}

// logStats 周期性记录丢弃/落盘情况，避免日志被刷屏。
func (q *reportQueue) logStats(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := ReportStats{}
	for {
		select {
		case <-q.stopCh:
			return
		case <-ticker.C:
			s := q.stats()
			if s.DroppedHigh+s.DroppedNormal+s.DroppedLow+s.Spooled+s.Replayed ==
				last.DroppedHigh+last.DroppedNormal+last.DroppedLow+last.Spooled+last.Replayed {
				continue
			}
			log.WarnF("UDP 上报队列: 接收 %d（高 %d / 普通 %d / 低 %d），丢弃 高%d 普通%d 低%d，spool 写入 %d 回放 %d，文件 %d 个/%d 字节，内存 %d/%d/%d",
				s.Received, s.High, s.Normal, s.Low, s.DroppedHigh, s.DroppedNormal, s.DroppedLow,
				s.Spooled, s.Replayed, s.SpoolFiles, s.SpoolBytes, s.QueueHigh, s.QueueNormal, s.QueueLow)
			last = s
		}
	}
}
