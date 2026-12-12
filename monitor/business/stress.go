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

	"website-monitor/monitor/stress"
	"website-monitor/monitor/stressmodel"
)

var (
	stressSeenMu sync.Mutex
	stressSeen   = map[string]time.Time{}
)

// FetchStressTask 从 master 拉取压测任务配置。
func FetchStressTask(taskID string) (*stressmodel.Config, error) {
	if strings.TrimSpace(taskID) == "" || len(taskID) > 80 {
		return nil, fmt.Errorf("任务 id 非法")
	}
	ctx, err := masterGet(MasterHTTP + "/data/stress/task/" + taskID)
	if err != nil {
		return nil, err
	}
	cfg := &stressmodel.Config{}
	if err := AnalysisData(ctx.Json, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// RunStressTask 在探针本地执行一次压测并回传报告。
func RunStressTask(taskID string) {
	if !claimStressTask(taskID) {
		log.Info("压测任务重复投递，忽略: ", taskID)
		return
	}

	cfg, err := FetchStressTask(taskID)
	if err != nil {
		log.Error("拉取压测任务失败: ", err)
		postStressResult(taskID, &stressmodel.Run{
			Status:  stressmodel.StressStatusError,
			Config:  cfg,
			Metrics: &stressmodel.Metrics{},
		})
		return
	}

	log.InfoF("探针执行压测: %s %s 并发=%d 时长=%ds", cfg.Method, cfg.URL, cfg.Concurrency, cfg.DurationSec)
	run := stress.RunOnce(cfg)
	run.Node = GlobalName
	if err := postStressResult(taskID, run); err != nil {
		log.Error("回传压测结果失败: ", err)
	}
}

func claimStressTask(taskID string) bool {
	if taskID == "" {
		return false
	}
	now := time.Now()
	stressSeenMu.Lock()
	defer stressSeenMu.Unlock()
	for id, at := range stressSeen {
		if now.Sub(at) > 10*time.Minute {
			delete(stressSeen, id)
		}
	}
	if _, ok := stressSeen[taskID]; ok {
		return false
	}
	stressSeen[taskID] = now
	return true
}

type stressResultPayload struct {
	TaskID  string           `json:"taskId"`
	Monitor string           `json:"monitor"`
	Result  *stressmodel.Run `json:"result"`
}

func postStressResult(taskID string, run *stressmodel.Run) error {
	payload := stressResultPayload{TaskID: taskID, Monitor: GlobalName, Result: run}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := strings.TrimRight(MasterHTTP, "/") + "/data/stress/result"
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
		client := &http.Client{Timeout: 30 * time.Second}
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
