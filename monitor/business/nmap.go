package business

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/monitor/nmapscan"
)

var (
	nmapSeenMu sync.Mutex
	nmapSeen   = map[string]time.Time{}
)

// InitNmapScan 从 app.yaml 注入 nmap 配置（binary / allowScripts / maxConcurrency）。
func InitNmapScan(binary string, allowScripts bool, maxConcurrency int) {
	if strings.TrimSpace(binary) != "" {
		nmapscan.Binary = strings.TrimSpace(binary)
	}
	nmapscan.AllowScripts = allowScripts
	if maxConcurrency > 0 {
		nmapscan.MaxConcurrency = maxConcurrency
	}
}

// FetchNmapTask 从 master 拉取深度扫描配置。
func FetchNmapTask(taskID string) (*nmapscan.Config, error) {
	if strings.TrimSpace(taskID) == "" || len(taskID) > 80 {
		return nil, fmt.Errorf("任务 id 非法")
	}
	resp, err := masterGet(MasterHTTP + "/data/nmap/task/" + taskID)
	if err != nil {
		return nil, err
	}
	cfg := &nmapscan.Config{}
	if err := AnalysisData(resp.Json, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// RunNmapTask 在探针本地执行一次深度扫描并回传结果。
func RunNmapTask(taskID string) {
	if !claimNmapTask(taskID) {
		log.Info("Nmap 任务重复投递，忽略: ", taskID)
		return
	}

	cfg, err := FetchNmapTask(taskID)
	if err != nil {
		log.Error("拉取 Nmap 任务失败: ", err)
		postNmapResult(taskID, &nmapscan.Result{Error: "探针拉取任务失败: " + err.Error()})
		return
	}

	log.InfoF("探针执行 Nmap 深度扫描: %v 档位=%s 技术=%s", cfg.Targets, cfg.Profile, cfg.Technique)
	timeout := time.Duration(cfg.TimeoutMs)*time.Millisecond + 30*time.Second
	if timeout < time.Minute {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	res := nmapscan.ScanMany(ctx, cfg)
	if err := postNmapResult(taskID, res); err != nil {
		log.Error("回传 Nmap 结果失败: ", err)
	}
}

func claimNmapTask(taskID string) bool {
	nmapSeenMu.Lock()
	defer nmapSeenMu.Unlock()
	now := time.Now()
	// 10 分钟内同一任务只执行一次，防治 UDP 重发造成重复扫描。
	for id, at := range nmapSeen {
		if now.Sub(at) > 10*time.Minute {
			delete(nmapSeen, id)
		}
	}
	if _, ok := nmapSeen[taskID]; ok {
		return false
	}
	nmapSeen[taskID] = now
	return true
}

func postNmapResult(taskID string, res *nmapscan.Result) error {
	payload := &struct {
		TaskID  string           `json:"taskId"`
		Monitor string           `json:"monitor"`
		Result  *nmapscan.Result `json:"result"`
	}{TaskID: taskID, Monitor: GlobalName, Result: res}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := strings.TrimRight(MasterHTTP, "/") + "/data/nmap/result"
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		req, reqErr := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		if reqErr != nil {
			return reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		if DataToken != "" {
			req.Header.Set("X-Monitor-Token", DataToken)
		}
		resp, doErr := (&http.Client{Timeout: 30 * time.Second}).Do(req)
		if doErr != nil {
			lastErr = doErr
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			reply := &ginHelper.ResponseJson{}
			if json.Unmarshal(raw, reply) == nil && reply.Code == 0 {
				return nil
			}
			lastErr = fmt.Errorf("master 返回业务错误: %s", string(raw))
			continue
		}
		lastErr = fmt.Errorf("status=%d body=%s", resp.StatusCode, string(raw))
	}
	return lastErr
}
