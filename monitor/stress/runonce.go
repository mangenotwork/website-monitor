package stress

import (
	"time"

	"website-monitor/monitor/stressmodel"
)

// RunOnce 在本地同步执行一次压测并返回最终报告，供探针执行 master 下发的任务。
// master 侧仍通过 Manager 走异步 + 影响窗口逻辑；探针不需要限流与持久化。
func RunOnce(cfg *stressmodel.Config) *stressmodel.Run {
	job, err := newJob(cfg)
	if err != nil {
		now := time.Now().UnixMilli()
		return &stressmodel.Run{
			ID:         newJobID(),
			Config:     cfg,
			Status:     stressmodel.StressStatusError,
			StartAt:    now,
			EndAt:      now,
			DurationMs: 0,
			Metrics:    &stressmodel.Metrics{},
		}
	}

	go job.run()
	<-job.Done()
	return job.Result()
}
