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

	"website-monitor/monitor/icmpscan"
	"website-monitor/monitor/wwwscan"
)

// 同一任务可能因 UDP 通知重试被重复投递；10 分钟内只执行一次。
var (
	icmpTaskSeenMu sync.Mutex
	icmpTaskSeen   = map[string]time.Time{}
	wwwTaskSeenMu  sync.Mutex
	wwwTaskSeen    = map[string]time.Time{}
)

// FetchIcmpTask 从 master 拉取 ICMP 扫描任务配置。
func FetchIcmpTask(taskID string) (*icmpscan.Config, error) {
	if strings.TrimSpace(taskID) == "" || len(taskID) > 80 {
		return nil, fmt.Errorf("任务 id 非法")
	}
	ctx, err := masterGet(MasterHTTP + "/data/icmp/task/" + taskID)
	if err != nil {
		return nil, err
	}
	cfg := &icmpscan.Config{}
	if err := AnalysisData(ctx.Json, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// RunIcmpScanTask 在探针本地执行一次 ICMP 扫描并回传结果。
func RunIcmpScanTask(taskID string) {
	if !claimTask(icmpTaskSeen, &icmpTaskSeenMu, taskID) {
		log.Info("ICMP 扫描任务重复投递，忽略: ", taskID)
		return
	}

	cfg, err := FetchIcmpTask(taskID)
	if err != nil {
		log.Error("拉取 ICMP 扫描任务失败: ", err)
		postScanResult("/data/icmp/result", taskID, &icmpscan.Result{Error: "探针拉取任务失败: " + err.Error()})
		return
	}

	hosts := icmpscan.FormatTargets(cfg.Target)
	log.InfoF("探针执行 ICMP 扫描: %s 目标数=%s 次数=%d", cfg.Target, hosts, cfg.Count)
	postScanResult("/data/icmp/result", taskID, icmpscan.Scan(cfg))
}

// FetchWwwTask 从 master 拉取 WWW 服务扫描任务配置。
func FetchWwwTask(taskID string) (*wwwscan.Config, error) {
	if strings.TrimSpace(taskID) == "" || len(taskID) > 80 {
		return nil, fmt.Errorf("任务 id 非法")
	}
	ctx, err := masterGet(MasterHTTP + "/data/wwwscan/task/" + taskID)
	if err != nil {
		return nil, err
	}
	cfg := &wwwscan.Config{}
	if err := AnalysisData(ctx.Json, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// RunWwwScanTask 在探针本地执行一次 WWW 服务扫描并回传结果。
func RunWwwScanTask(taskID string) {
	if !claimTask(wwwTaskSeen, &wwwTaskSeenMu, taskID) {
		log.Info("WWW 服务扫描任务重复投递，忽略: ", taskID)
		return
	}

	cfg, err := FetchWwwTask(taskID)
	if err != nil {
		log.Error("拉取 WWW 服务扫描任务失败: ", err)
		postScanResult("/data/wwwscan/result", taskID, &wwwscan.Result{Error: "探针拉取任务失败: " + err.Error()})
		return
	}

	log.InfoF("探针执行 WWW 服务扫描: %s 端口数=%d", cfg.Host, len(cfg.Ports))
	postScanResult("/data/wwwscan/result", taskID, wwwscan.Scan(cfg))
}

// claimTask 返回 true 表示本次可以执行；顺带清理 10 分钟前的记录。
func claimTask(seen map[string]time.Time, mu *sync.Mutex, taskID string) bool {
	if taskID == "" {
		return false
	}
	now := time.Now()
	mu.Lock()
	defer mu.Unlock()
	for id, at := range seen {
		if now.Sub(at) > 10*time.Minute {
			delete(seen, id)
		}
	}
	if _, ok := seen[taskID]; ok {
		return false
	}
	seen[taskID] = now
	return true
}

// scanResultPayload 探针回传结果的请求体（两种扫描共用结构）。
type scanResultPayload struct {
	TaskID  string `json:"taskId"`
	Monitor string `json:"monitor"`
	Result  any    `json:"result"`
}

// postScanResult 把结果 POST 回 master。失败重试 2 次，重复结果由 master 幂等处理。
func postScanResult(path, taskID string, result any) error {
	payload := scanResultPayload{TaskID: taskID, Monitor: GlobalName, Result: result}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := strings.TrimRight(MasterHTTP, "/") + path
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
	if lastErr != nil {
		log.Error("回传扫描结果失败: ", lastErr)
	}
	return lastErr
}
