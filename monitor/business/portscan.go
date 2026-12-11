package business

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/monitor/portscan"
)

// 同一任务可能因 UDP 通知重试被重复投递；10 分钟内只执行一次。
var (
	portScanSeenMu sync.Mutex
	portScanSeen   = map[string]time.Time{}
)

// FetchPortScanTask 从 master 拉取端口扫描任务配置。
func FetchPortScanTask(taskID string) (*portscan.Config, error) {
	if strings.TrimSpace(taskID) == "" || len(taskID) > 80 {
		return nil, fmt.Errorf("任务 id 非法")
	}
	ctx, err := masterGet(MasterHTTP + "/data/portscan/task/" + taskID)
	if err != nil {
		return nil, err
	}
	cfg := &portscan.Config{}
	if err := AnalysisData(ctx.Json, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// RunPortScanTask 在探针本地执行一次端口扫描并回传结果。
func RunPortScanTask(taskID string) {
	if !claimPortScanTask(taskID) {
		log.Info("端口扫描任务重复投递，忽略: ", taskID)
		return
	}

	cfg, err := FetchPortScanTask(taskID)
	if err != nil {
		log.Error("拉取端口扫描任务失败: ", err)
		postPortScanResult(taskID, &portscan.Result{Error: "探针拉取任务失败: " + err.Error()})
		return
	}

	log.InfoF("探针执行端口扫描: %s %s 端口数=%d", cfg.Protocol, cfg.Host, len(cfg.Ports))
	result := portscan.Scan(cfg)
	if err := postPortScanResult(taskID, result); err != nil {
		log.Error("回传端口扫描结果失败: ", err)
	}
}

// claimPortScanTask 返回 true 表示本次可以执行；顺带清理 10 分钟前的记录。
func claimPortScanTask(taskID string) bool {
	if taskID == "" {
		return false
	}
	now := time.Now()
	portScanSeenMu.Lock()
	defer portScanSeenMu.Unlock()
	for id, at := range portScanSeen {
		if now.Sub(at) > 10*time.Minute {
			delete(portScanSeen, id)
		}
	}
	if _, ok := portScanSeen[taskID]; ok {
		return false
	}
	portScanSeen[taskID] = now
	return true
}

// portScanResultPayload master /data/portscan/result 的请求体。
type portScanResultPayload struct {
	TaskID  string           `json:"taskId"`
	Monitor string           `json:"monitor"`
	Result  *portscan.Result `json:"result"`
}

// postPortScanResult 把结果 POST 回 master。失败重试 2 次，重复结果由 master 幂等处理。
func postPortScanResult(taskID string, result *portscan.Result) error {
	payload := portScanResultPayload{
		TaskID:  taskID,
		Monitor: GlobalName,
		Result:  result,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := strings.TrimRight(MasterHTTP, "/") + "/data/portscan/result"
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if DataToken != "" {
			req.Header.Set("X-Monitor-Token", DataToken)
		}
		client := &http.Client{Timeout: 20 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			reply := &ginHelper.ResponseJson{}
			if err := json.Unmarshal(respBody, reply); err == nil && reply.Code == 0 {
				return nil
			}
			lastErr = fmt.Errorf("master 返回业务错误: %s", string(respBody))
			continue
		}
		lastErr = fmt.Errorf("status=%d body=%s", resp.StatusCode, string(respBody))
	}
	return lastErr
}
