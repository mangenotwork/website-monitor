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

	"website-monitor/monitor/macscan"
)

// 同一任务可能因 UDP 通知重试被重复投递；10 分钟内只执行一次。
var (
	macScanSeenMu sync.Mutex
	macScanSeen   = map[string]time.Time{}
)

// FetchMacScanTask 从 master 拉取 MAC 扫描任务配置。
func FetchMacScanTask(taskID string) (*macscan.Config, error) {
	if strings.TrimSpace(taskID) == "" || len(taskID) > 80 {
		return nil, fmt.Errorf("任务 id 非法")
	}
	ctx, err := masterGet(MasterHTTP + "/data/macscan/task/" + taskID)
	if err != nil {
		return nil, err
	}
	cfg := &macscan.Config{}
	if err := AnalysisData(ctx.Json, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// RunMacScanTask 在探针本地执行一次 MAC 扫描并回传结果。
func RunMacScanTask(taskID string) {
	if !claimMacScanTask(taskID) {
		log.Info("MAC 扫描任务重复投递，忽略: ", taskID)
		return
	}

	cfg, err := FetchMacScanTask(taskID)
	if err != nil {
		log.Error("拉取 MAC 扫描任务失败: ", err)
		postMacScanResult(taskID, &macscan.Result{Error: "探针拉取任务失败: " + err.Error()})
		return
	}

	log.InfoF("探针执行 MAC 扫描: %s", cfg.Target)
	result := macscan.Scan(cfg)
	if err := postMacScanResult(taskID, result); err != nil {
		log.Error("回传 MAC 扫描结果失败: ", err)
	}
}

func claimMacScanTask(taskID string) bool {
	if taskID == "" {
		return false
	}
	now := time.Now()
	macScanSeenMu.Lock()
	defer macScanSeenMu.Unlock()
	for id, at := range macScanSeen {
		if now.Sub(at) > 10*time.Minute {
			delete(macScanSeen, id)
		}
	}
	if _, ok := macScanSeen[taskID]; ok {
		return false
	}
	macScanSeen[taskID] = now
	return true
}

// macScanResultPayload master /data/macscan/result 的请求体。
type macScanResultPayload struct {
	TaskID  string          `json:"taskId"`
	Monitor string          `json:"monitor"`
	Result  *macscan.Result `json:"result"`
}

// postMacScanResult 把结果 POST 回 master。失败重试 2 次，重复结果由 master 幂等处理。
func postMacScanResult(taskID string, result *macscan.Result) error {
	payload := macScanResultPayload{TaskID: taskID, Monitor: GlobalName, Result: result}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := strings.TrimRight(MasterHTTP, "/") + "/data/macscan/result"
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
