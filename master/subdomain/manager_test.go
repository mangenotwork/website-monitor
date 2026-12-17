package subdomain

import (
	"sync"
	"testing"
	"time"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

func TestManagerRunAndPersist(t *testing.T) {
	var (
		mu        sync.Mutex
		persisted *entity.SubdomainTask
	)
	done := make(chan struct{}, 1)

	m := NewManager(func(task *entity.SubdomainTask) {
		mu.Lock()
		persisted = task
		mu.Unlock()
		done <- struct{}{}
	})
	m.newRunner = func(cfg *Config) (*Runner, error) {
		r, err := NewRunner(cfg)
		if err != nil {
			return nil, err
		}
		r.dns = &fakeDNS{records: map[string]map[uint16][]dnsx.Answer{
			"api.example.com": {dnsx.TypeA: {{Name: "api.example.com", Type: dnsx.TypeA, Value: "1.2.3.4"}}},
		}}
		r.httpClient.Transport = failingTransport{}
		return r, nil
	}

	cfg := &Config{
		Root:          "example.com",
		Mode:          "quick",
		Sources:       []string{"dict"},
		Dict:          "small",
		Concurrency:   20,
		MaxCandidates: 1000,
		MaxHTTPHosts:  10,
		QueryTimeout:  100 * time.Millisecond,
		HTTPTimeout:   100 * time.Millisecond,
		Budget:        5 * time.Second,
	}
	task, err := m.Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != entity.SubdomainStatusPending {
		t.Fatalf("初始状态=%s", task.Status)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("任务未完成")
	}

	mu.Lock()
	final := persisted
	mu.Unlock()
	if final == nil || final.Status != entity.SubdomainStatusDone {
		t.Fatalf("持久化任务异常: %+v", final)
	}
	if final.Mode != "quick" {
		t.Fatalf("模式=%s want quick", final.Mode)
	}
	if final.Counts.Resolved != 1 || len(final.Hosts) != 1 {
		t.Fatalf("结果异常: %+v", final.Counts)
	}

	snap, ok := m.Get(task.ID, true)
	if !ok || snap.Status != entity.SubdomainStatusDone {
		t.Fatalf("内存任务状态异常: %+v", snap)
	}
	if err := m.Cancel(task.ID); err == nil {
		t.Fatal("已完成任务不应允许取消")
	}
}

func TestManagerRejectsTooManyRunning(t *testing.T) {
	m := NewManager(nil)
	// 直接构造“已满”状态，避免依赖 goroutine 时序。
	m.running = maxRunningTasks
	_, err := m.Start(&Config{
		Root: "example.com", Sources: []string{"dict"}, Dict: "small",
		Concurrency: 5, MaxCandidates: 100, MaxHTTPHosts: 5,
		QueryTimeout: 200 * time.Millisecond, HTTPTimeout: 200 * time.Millisecond,
		Budget: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("超过并发上限应报错")
	}
}

func TestManagerCancel(t *testing.T) {
	m := NewManager(nil)
	m.newRunner = func(cfg *Config) (*Runner, error) {
		r, err := NewRunner(cfg)
		if err != nil {
			return nil, err
		}
		// 慢 DNS 保证任务还有足够时间处于运行中。
		r.dns = &fakeDNS{delay: 20 * time.Millisecond}
		r.httpClient.Transport = failingTransport{}
		return r, nil
	}
	task, err := m.Start(&Config{
		Root: "example.com", Sources: []string{"dict"}, Dict: "medium",
		Concurrency: 2, MaxCandidates: 3000, MaxHTTPHosts: 5,
		QueryTimeout: 500 * time.Millisecond, HTTPTimeout: 500 * time.Millisecond,
		Budget: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap, ok := m.Get(task.ID, false)
		if ok && snap.Status == entity.SubdomainStatusCanceled {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("取消后状态未变为 canceled")
}
