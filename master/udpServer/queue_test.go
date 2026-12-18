package udpServer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	udp "github.com/mangenotwork/udp_comm"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", what)
}

// 入队前必须拷贝：udp_comm 复用接收缓冲区，且我们只保存指针。
func TestNewMonitorJobCopiesPayload(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("10.0.0.1"), Port: 5555}
	info := &udp.ClientInfo{Name: "node1", Addr: addr}
	param := []byte("payload-1")

	job := newMonitorJob(info, param)

	param[0] = 'X'
	addr.Port = 1
	info.Name = "changed"

	if string(job.body) != "payload-1" {
		t.Fatalf("body 未被拷贝: %q", job.body)
	}
	if job.info.Name != "node1" {
		t.Fatalf("ClientInfo 未被拷贝: %q", job.info.Name)
	}
	if job.info.Addr == nil || job.info.Addr.Port != 5555 {
		t.Fatalf("Addr 未被拷贝: %+v", job.info.Addr)
	}
}

func TestClassifyPriority(t *testing.T) {
	cases := []struct {
		body string
		want int
	}{
		{"Alert|2026-12-18 10:00:00|h|https://a.com|Health|...", reportPriorityHigh},
		{"Error|2026-12-18 10:00:00|h|https://a.com|Health|...", reportPriorityHigh},
		{"Info|2026-12-18 10:00:00|h|https://a.com|Health|...", reportPriorityNormal},
		{"System|2026-12-18 10:00:00|h|https://a.com|Health|...", reportPriorityLow},
		{"garbage", reportPriorityLow},
		{"", reportPriorityLow},
	}
	for _, c := range cases {
		if got := classifyPriority([]byte(c.body)); got != c.want {
			t.Fatalf("classify(%q)=%d want %d", c.body, got, c.want)
		}
	}
}

// 高优先级队列满时落盘；普通队列满时也落盘；低优先级满时直接丢弃。
func TestQueueTieredSpoolAndDrop(t *testing.T) {
	cfg := defaultQueueConfig(t.TempDir())
	cfg.workers = 1
	cfg.highSize = 1
	cfg.normalSize = 1
	cfg.lowSize = 1

	gate := make(chan struct{})
	var processed int64
	q := newReportQueue(cfg, func(monitorJob) {
		<-gate
		atomic.AddInt64(&processed, 1)
	})

	high := func(i string) monitorJob {
		return monitorJob{body: []byte("Alert|2026-12-18 10:00:00|h" + i)}
	}
	normal := func(i string) monitorJob {
		return monitorJob{body: []byte("Info|2026-12-18 10:00:00|h" + i)}
	}
	low := func(i string) monitorJob {
		return monitorJob{body: []byte("System|2026-12-18 10:00:00|h" + i)}
	}

	q.enqueue(high("1"))
	waitFor(t, "worker 取走第一条", func() bool { return len(q.high) == 0 })
	q.enqueue(high("2")) // 填满 high
	q.enqueue(high("3")) // 满 → spool
	q.enqueue(normal("1"))
	q.enqueue(normal("2")) // 满 → spool
	q.enqueue(low("1"))
	q.enqueue(low("2")) // 满 → 丢弃

	waitFor(t, "spool 文件写入", func() bool {
		files, _, _ := q.scanSpool()
		return len(files) > 0
	})

	s := q.stats()
	if s.DroppedLow != 1 {
		t.Fatalf("低优先级应丢 1 条: %+v", s)
	}
	if s.Spooled < 2 {
		t.Fatalf("高/普通队列满时应落盘: %+v", s)
	}
	if s.DroppedHigh != 0 || s.DroppedNormal != 0 {
		t.Fatalf("高/普通上报不应直接丢弃: %+v", s)
	}

	close(gate)
	waitFor(t, "队列消费完", func() bool { return atomic.LoadInt64(&processed) >= 4 })

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	q.Drain(ctx)
	cancel()
	if got := atomic.LoadInt64(&processed); got != 6 {
		t.Fatalf("关闭时应把 spool 回放完: processed=%d want 6", got)
	}
	if s := q.stats(); s.DroppedLow != 1 || s.Spooled < 2 {
		t.Fatalf("统计异常: %+v", s)
	}
}

// spool 回放：文件内每条都能重新入队处理，消费完删除文件。
func TestSpoolReplay(t *testing.T) {
	dir := t.TempDir()
	cfg := defaultQueueConfig(dir)
	cfg.workers = 2
	cfg.highSize = 16
	cfg.normalSize = 64
	cfg.lowSize = 16

	var processed int64
	q := newReportQueue(cfg, func(monitorJob) { atomic.AddInt64(&processed, 1) })

	path := filepath.Join(dir, "report-old.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		body := []byte("Info|2026-12-18 10:00:00|h|https://a.com|Health|https://a.com|200|10|||||||||||{}|1.2.3.4|")
		item := spoolItem{Body: base64.StdEncoding.EncodeToString(body), Prio: reportPriorityNormal, At: time.Now().UnixMilli()}
		line, _ := json.Marshal(item)
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	_ = f.Close()
	// 让 drain 认为这是旧文件。
	old := time.Now().Add(-5 * time.Second)
	_ = os.Chtimes(path, old, old)

	if n := q.drainOnce(true); n != 3 {
		t.Fatalf("回放条数=%d want 3", n)
	}
	waitFor(t, "回放处理", func() bool { return atomic.LoadInt64(&processed) == 3 })
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("回放完应删除 spool 文件: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	q.Drain(ctx)
	cancel()
	if s := q.stats(); s.Replayed != 3 {
		t.Fatalf("replayed 统计=%d want 3", s.Replayed)
	}
}

// 优雅关闭：内存队列 + spool 全部处理完；关闭后的来报落盘。
func TestDrainGraceful(t *testing.T) {
	cfg := defaultQueueConfig(t.TempDir())
	cfg.workers = 2
	cfg.highSize = 64
	cfg.normalSize = 256
	cfg.lowSize = 32

	var processed int64
	q := newReportQueue(cfg, func(monitorJob) { atomic.AddInt64(&processed, 1) })

	for i := 0; i < 10; i++ {
		q.enqueue(monitorJob{body: []byte("Info|2026-12-18 10:00:00|h")})
	}
	waitFor(t, "入队处理", func() bool { return atomic.LoadInt64(&processed) == 10 })

	// 关闭中：新来报直接落盘。
	q.BeginShutdown()
	q.enqueue(monitorJob{body: []byte("Alert|2026-12-18 10:00:00|shutdown")})
	waitFor(t, "落盘", func() bool {
		files, _, _ := q.scanSpool()
		return len(files) > 0
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	q.Drain(ctx)

	if got := atomic.LoadInt64(&processed); got != 11 {
		t.Fatalf("关闭时应把 spool 处理完: processed=%d want 11", got)
	}
	if s := q.stats(); s.SpoolFiles != 0 || s.QueueHigh+s.QueueNormal+s.QueueLow != 0 {
		t.Fatalf("关闭后队列/spool 应为空: %+v", s)
	}
}

// 处理单条坏数据不能 panic，也不能影响后续任务
func TestProcessMonitorJobRecoversBadInput(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("坏数据不应 panic: %v", r)
		}
	}()

	processMonitorJob(monitorJob{info: nil, body: []byte("garbage")})
	processMonitorJob(monitorJob{info: &udp.ClientInfo{}, body: nil})
	processMonitorJob(monitorJob{})
}

// MonitorRse 在 Addr 为空时也不能 panic（库或测试可能构造空 ClientInfo）
func TestMonitorRseNilAddr(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("空 Addr 不应 panic: %v", r)
		}
	}()
	MonitorRse(nil, nil, []byte("Info|2026-12-05 10:00:00|h|https://a.com|Health|https://a.com|200|10|||||||||||{}|"))
	MonitorRse(nil, &udp.ClientInfo{}, []byte("garbage"))
}
