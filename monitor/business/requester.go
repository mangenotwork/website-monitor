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

	"website-monitor/monitor/requester"
)

// 同一任务可能因 UDP 通知重试被重复投递；10 分钟内只执行一次。
var (
	requesterSeenMu sync.Mutex
	requesterSeen   = map[string]time.Time{}
)

// FetchRequesterTask 从 master 拉取请求器任务配置。
func FetchRequesterTask(taskID string) (*requester.Request, error) {
	if strings.TrimSpace(taskID) == "" || len(taskID) > 80 {
		return nil, fmt.Errorf("任务 id 非法")
	}
	ctx, err := masterGet(MasterHTTP + "/data/requester/task/" + taskID)
	if err != nil {
		return nil, err
	}
	req := &requester.Request{}
	if err := AnalysisData(ctx.Json, req); err != nil {
		return nil, err
	}
	return req, nil
}

// RunRequesterTask 在探针本地执行一次请求器任务并回传结果。
func RunRequesterTask(taskID string) {
	if !claimRequesterTask(taskID) {
		log.Info("请求器任务重复投递，忽略: ", taskID)
		return
	}

	req, err := FetchRequesterTask(taskID)
	if err != nil {
		log.Error("拉取请求器任务失败: ", err)
		postRequesterResult(taskID, &requester.Result{Error: "探针拉取任务失败: " + err.Error()})
		return
	}

	log.InfoF("探针执行请求器任务: %s %s", req.Method, req.URL)
	result := requester.Execute(req, nil)
	if err := postRequesterResult(taskID, result); err != nil {
		log.Error("回传请求器结果失败: ", err)
	}
}

// claimRequesterTask 返回 true 表示本次可以执行；顺带清理 10 分钟前的记录。
func claimRequesterTask(taskID string) bool {
	if taskID == "" {
		return false
	}
	now := time.Now()
	requesterSeenMu.Lock()
	defer requesterSeenMu.Unlock()
	for id, at := range requesterSeen {
		if now.Sub(at) > 10*time.Minute {
			delete(requesterSeen, id)
		}
	}
	if _, ok := requesterSeen[taskID]; ok {
		return false
	}
	requesterSeen[taskID] = now
	return true
}

// requesterResultPayload master /data/requester/result 的请求体。
type requesterResultPayload struct {
	TaskID  string            `json:"taskId"`
	Monitor string            `json:"monitor"`
	Result  *requester.Result `json:"result"`
}

// postRequesterResult 把结果 POST 回 master。失败重试 2 次，重复结果由 master 幂等处理。
func postRequesterResult(taskID string, result *requester.Result) error {
	payload := requesterResultPayload{
		TaskID:  taskID,
		Monitor: GlobalName,
		Result:  result,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := strings.TrimRight(MasterHTTP, "/") + "/data/requester/result"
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
