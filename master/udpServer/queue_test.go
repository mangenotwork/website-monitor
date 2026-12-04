package udpServer

import (
	"net"
	"sync/atomic"
	"testing"

	udp "github.com/mangenotwork/udp_comm"
)

// 入队前必须拷贝：udp_comm 复用接收缓冲区，且我们只保存指针。
func TestEnqueueMonitorCopiesPayload(t *testing.T) {
	jobs := make(chan monitorJob, 1)
	addr := &net.UDPAddr{IP: net.ParseIP("10.0.0.1"), Port: 5555}
	info := &udp.ClientInfo{Name: "node1", Addr: addr}
	param := []byte("payload-1")

	enqueueMonitor(jobs, info, param)

	// 模拟库复用缓冲区/对象
	param[0] = 'X'
	addr.Port = 1
	info.Name = "changed"

	job := <-jobs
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

// 队列满时应丢弃而不是阻塞收包循环
func TestEnqueueMonitorDropsWhenFull(t *testing.T) {
	jobs := make(chan monitorJob, 1)
	atomic.StoreUint64(&droppedReports, 0)

	enqueueMonitor(jobs, nil, []byte("a"))
	enqueueMonitor(jobs, nil, []byte("b"))

	if got := atomic.LoadUint64(&droppedReports); got != 1 {
		t.Fatalf("丢弃计数=%d want 1", got)
	}
	if len(jobs) != 1 {
		t.Fatalf("队列长度=%d want 1", len(jobs))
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
	MonitorRse(nil, nil, []byte("Info|2026-12-05 10:00:00|h|https://a.com|Health|https://a.com|200|10|||||||||||"))
	MonitorRse(nil, &udp.ClientInfo{}, []byte("garbage"))
}
