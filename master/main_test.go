package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"
)

// 优雅关闭函数：HTTP 服务要停止接受新连接，并把在途请求处理完。
// UDP 队列的 drain 由 udpServer 单测覆盖；这里验证 shutdown 顺序不会阻塞。
func TestStopServersShutsDownHTTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte("ok"))
	})}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()

	// 等端口可用。
	for i := 0; i < 50; i++ {
		if conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond); err == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	start := time.Now()
	stopServers(srv)
	if elapsed := time.Since(start); elapsed > httpShutdownTimeout+reportDrainTimeout {
		t.Fatalf("优雅关闭耗时异常: %v", elapsed)
	}

	select {
	case err := <-done:
		if err != nil && err != http.ErrServerClosed {
			t.Fatalf("Serve 返回异常: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve 未退出")
	}

	// 关闭后端口不可连接。
	conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("HTTP 已关闭但端口仍可连接")
	}
}

// 关闭期间在途请求要能完成。
func TestStopServersWaitsInflight(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	started := make(chan struct{})
	finished := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		time.Sleep(150 * time.Millisecond)
		_, _ = fmt.Fprintln(w, "done")
		close(finished)
	})}
	go func() { _ = srv.Serve(ln) }()

	go func() {
		resp, err := http.Get("http://" + addr + "/")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("请求未开始")
	}
	stopServers(srv)

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("在途请求未完成")
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
}

// stopServers 传 nil server 时只 drain 队列，不应 panic。
func TestStopServersNilServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		stopServers(nil)
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("stopServers(nil) 阻塞")
	}
}
